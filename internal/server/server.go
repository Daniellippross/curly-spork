// Package server exposes the app over HTTP: a JSON API under /api/v1, and the
// web page that uses it. Everything the page can do goes through the API, so
// other clients can do it too.
package server

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/daniellippross/curly-spork/internal/auth"
	"github.com/daniellippross/curly-spork/internal/kitchen"
	"github.com/daniellippross/curly-spork/internal/store"
)

//go:embed web
var webFiles embed.FS

type server struct {
	store *store.Store
	log   *slog.Logger
	// attempts counts logins and sign-ups, to slow down password guessing.
	attempts *limiter
	// decoy is the hash checked when there is no such account, so that the
	// response takes as long as for a wrong password.
	decoy string
}

// New returns the app's HTTP handler.
func New(st *store.Store, log *slog.Logger) http.Handler {
	s := &server{
		store: st, log: log,
		attempts: newLimiter(15 * time.Minute),
		decoy:    auth.Hash("no such account"),
	}
	mux := http.NewServeMux()

	// Routes that work without being logged in.
	public := func(pattern string, h func(http.ResponseWriter, *http.Request) error) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			if err := h(w, r); err != nil {
				s.fail(w, r, err)
			}
		})
	}
	// Routes that need a session. The handler gets the account it belongs to.
	private := func(pattern string, h func(http.ResponseWriter, *http.Request, *store.Account) error) {
		public(pattern, func(w http.ResponseWriter, r *http.Request) error {
			account, err := s.account(w, r)
			if err != nil {
				return err
			}
			return h(w, r, account)
		})
	}

	public("POST /api/v1/accounts", s.signUp)
	public("POST /api/v1/session", s.logIn)
	public("DELETE /api/v1/session", s.logOut)
	private("GET /api/v1/session", s.whoAmI)

	private("GET /api/v1/ingredients", s.listIngredients)
	private("GET /api/v1/pantry", s.listPantry)
	private("POST /api/v1/pantry", s.addToPantry)
	private("DELETE /api/v1/pantry/{id}", s.removeFromPantry)
	private("GET /api/v1/recipes", s.listRecipes(kitchen.Rank))
	private("POST /api/v1/recipes", s.createRecipe)
	private("GET /api/v1/recipes/{id}", s.getRecipe)
	private("PUT /api/v1/recipes/{id}", s.updateRecipe)
	private("DELETE /api/v1/recipes/{id}", s.deleteRecipe)
	private("GET /api/v1/suggestions", s.listRecipes(kitchen.Suggest))
	private("GET /api/v1/selection", s.listSelection)
	private("PUT /api/v1/selection/{id}", s.selectRecipe)
	private("DELETE /api/v1/selection/{id}", s.deselectRecipe)
	private("GET /api/v1/shopping-list", s.shoppingList)
	public("/api/", func(http.ResponseWriter, *http.Request) error { return store.ErrNotFound })

	web, err := fs.Sub(webFiles, "web")
	if err != nil {
		panic(err) // only possible if the embed directive above is wrong
	}
	files := http.FileServerFS(web)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'")
		files.ServeHTTP(w, r)
	})

	// Stops other websites from acting through the user's browser, where the
	// session cookie would make their requests look like the user's own.
	return http.NewCrossOriginProtection().Handler(mux)
}

func (s *server) listIngredients(w http.ResponseWriter, r *http.Request, a *store.Account) error {
	return respond(w, r, a.Ingredients)
}

func (s *server) listPantry(w http.ResponseWriter, r *http.Request, a *store.Account) error {
	return respond(w, r, a.Pantry)
}

func (s *server) addToPantry(w http.ResponseWriter, r *http.Request, a *store.Account) error {
	var body struct {
		Name string `json:"name"`
	}
	if err := readJSON(w, r, &body); err != nil {
		return err
	}
	item, err := a.AddToPantry(r.Context(), body.Name)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, item)
}

func (s *server) removeFromPantry(w http.ResponseWriter, r *http.Request, a *store.Account) error {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return store.ErrNotFound
	}
	return noContent(w, a.RemoveFromPantry(r.Context(), id))
}

func (s *server) listRecipes(rank func([]kitchen.Recipe) []kitchen.Summary) func(http.ResponseWriter, *http.Request, *store.Account) error {
	return func(w http.ResponseWriter, r *http.Request, a *store.Account) error {
		return respond(w, r, func(ctx context.Context) ([]kitchen.Summary, error) {
			recipes, err := a.Recipes(ctx)
			return rank(kitchen.Search(recipes, r.URL.Query().Get("q"))), err
		})
	}
}

func (s *server) getRecipe(w http.ResponseWriter, r *http.Request, a *store.Account) error {
	recipe, err := a.Recipe(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, recipe)
}

func (s *server) createRecipe(w http.ResponseWriter, r *http.Request, a *store.Account) error {
	var draft kitchen.Draft
	if err := readJSON(w, r, &draft); err != nil {
		return err
	}
	recipe, err := a.CreateRecipe(r.Context(), draft)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusCreated, recipe)
}

func (s *server) updateRecipe(w http.ResponseWriter, r *http.Request, a *store.Account) error {
	var draft kitchen.Draft
	if err := readJSON(w, r, &draft); err != nil {
		return err
	}
	recipe, err := a.UpdateRecipe(r.Context(), r.PathValue("id"), draft)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, recipe)
}

func (s *server) deleteRecipe(w http.ResponseWriter, r *http.Request, a *store.Account) error {
	return noContent(w, a.DeleteRecipe(r.Context(), r.PathValue("id")))
}

func (s *server) listSelection(w http.ResponseWriter, r *http.Request, a *store.Account) error {
	return respond(w, r, func(ctx context.Context) ([]kitchen.Summary, error) {
		recipes, err := a.SelectedRecipes(ctx)
		return kitchen.Rank(recipes), err
	})
}

func (s *server) selectRecipe(w http.ResponseWriter, r *http.Request, a *store.Account) error {
	return noContent(w, a.Select(r.Context(), r.PathValue("id")))
}

func (s *server) deselectRecipe(w http.ResponseWriter, r *http.Request, a *store.Account) error {
	return noContent(w, a.Deselect(r.Context(), r.PathValue("id")))
}

func (s *server) shoppingList(w http.ResponseWriter, r *http.Request, a *store.Account) error {
	return respond(w, r, func(ctx context.Context) ([]kitchen.ShoppingItem, error) {
		recipes, err := a.SelectedRecipes(ctx)
		return kitchen.ShoppingList(recipes), err
	})
}

// maxBody is ample for the longest recipe and stops anyone from filling memory.
const maxBody = 1 << 20

func readJSON(w http.ResponseWriter, r *http.Request, v any) error {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(v); err != nil {
		return kitchen.InputError("the request body is not the JSON this expects")
	}
	return nil
}

// respond writes what load returns as {"items": [...]}. The wrapper leaves room
// to add fields later without breaking clients.
func respond[T any](w http.ResponseWriter, r *http.Request, load func(context.Context) ([]T, error)) error {
	items, err := load(r.Context())
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string][]T{"items": items})
}

func noContent(w http.ResponseWriter, err error) error {
	if err == nil {
		w.WriteHeader(http.StatusNoContent)
	}
	return err
}

func writeJSON(w http.ResponseWriter, status int, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(data) // an error here means the client has gone away
	return nil
}

func (s *server) fail(w http.ResponseWriter, r *http.Request, err error) {
	status, message := http.StatusInternalServerError, "something went wrong"
	var input kitchen.InputError
	switch {
	case errors.Is(err, store.ErrNotFound):
		status, message = http.StatusNotFound, err.Error()
	case errors.As(err, &input), errors.Is(err, auth.ErrEmail), errors.Is(err, auth.ErrPassword):
		status, message = http.StatusBadRequest, err.Error()
	case errors.Is(err, errLoggedOut), errors.Is(err, errBadLogin):
		status, message = http.StatusUnauthorized, err.Error()
	case errors.Is(err, store.ErrEmailTaken):
		status, message = http.StatusConflict, err.Error()
	case errors.Is(err, errTooMany):
		status, message = http.StatusTooManyRequests, err.Error()
	case r.Context().Err() != nil:
		return // the client has gone away
	default:
		s.log.Error("request failed", "method", r.Method, "path", r.URL.Path, "error", err)
	}
	writeJSON(w, status, map[string]string{"error": message})
}
