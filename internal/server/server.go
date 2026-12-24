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

	"github.com/daniellippross/curly-spork/internal/kitchen"
	"github.com/daniellippross/curly-spork/internal/store"
)

//go:embed web
var webFiles embed.FS

type server struct {
	store *store.Store
	log   *slog.Logger
}

// New returns the app's HTTP handler.
func New(st *store.Store, log *slog.Logger) http.Handler {
	s := &server{store: st, log: log}
	mux := http.NewServeMux()

	handle := func(pattern string, h func(w http.ResponseWriter, r *http.Request) error) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if err := h(w, r); err != nil {
				s.fail(w, r, err)
			}
		})
	}
	handle("GET /api/v1/ingredients", s.listIngredients)
	handle("GET /api/v1/pantry", s.listPantry)
	handle("POST /api/v1/pantry", s.addToPantry)
	handle("DELETE /api/v1/pantry/{id}", s.removeFromPantry)
	handle("GET /api/v1/recipes", s.listRecipes(kitchen.Rank))
	handle("GET /api/v1/recipes/{id}", s.getRecipe)
	handle("GET /api/v1/suggestions", s.listRecipes(kitchen.Suggest))
	handle("GET /api/v1/selection", s.listSelection)
	handle("PUT /api/v1/selection/{id}", s.selectRecipe)
	handle("DELETE /api/v1/selection/{id}", s.deselectRecipe)
	handle("GET /api/v1/shopping-list", s.shoppingList)
	handle("/api/", func(http.ResponseWriter, *http.Request) error { return store.ErrNotFound })

	web, err := fs.Sub(webFiles, "web")
	if err != nil {
		panic(err) // only possible if the embed directive above is wrong
	}
	files := http.FileServerFS(web)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Content-Security-Policy", "default-src 'self'")
		files.ServeHTTP(w, r)
	})

	// Stops other websites from changing the pantry through the user's browser.
	return http.NewCrossOriginProtection().Handler(mux)
}

func (s *server) listIngredients(w http.ResponseWriter, r *http.Request) error {
	return respond(w, r, s.store.Ingredients)
}

func (s *server) listPantry(w http.ResponseWriter, r *http.Request) error {
	return respond(w, r, s.store.Pantry)
}

func (s *server) addToPantry(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		return errBadBody
	}
	item, err := s.store.AddToPantry(r.Context(), body.Name)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, item)
}

func (s *server) removeFromPantry(w http.ResponseWriter, r *http.Request) error {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return store.ErrNotFound
	}
	return noContent(w, s.store.RemoveFromPantry(r.Context(), id))
}

func (s *server) listRecipes(rank func([]kitchen.Recipe) []kitchen.Summary) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		return respond(w, r, func(ctx context.Context) ([]kitchen.Summary, error) {
			recipes, err := s.store.Recipes(ctx)
			return rank(kitchen.Search(recipes, r.FormValue("q"))), err
		})
	}
}

func (s *server) getRecipe(w http.ResponseWriter, r *http.Request) error {
	recipe, err := s.store.Recipe(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, recipe)
}

func (s *server) listSelection(w http.ResponseWriter, r *http.Request) error {
	return respond(w, r, func(ctx context.Context) ([]kitchen.Summary, error) {
		recipes, err := s.store.SelectedRecipes(ctx)
		return kitchen.Rank(recipes), err
	})
}

func (s *server) selectRecipe(w http.ResponseWriter, r *http.Request) error {
	return noContent(w, s.store.Select(r.Context(), r.PathValue("id")))
}

func (s *server) deselectRecipe(w http.ResponseWriter, r *http.Request) error {
	return noContent(w, s.store.Deselect(r.Context(), r.PathValue("id")))
}

func (s *server) shoppingList(w http.ResponseWriter, r *http.Request) error {
	return respond(w, r, func(ctx context.Context) ([]kitchen.ShoppingItem, error) {
		recipes, err := s.store.SelectedRecipes(ctx)
		return kitchen.ShoppingList(recipes), err
	})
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

var errBadBody = errors.New(`the request body must be JSON like {"name": "eggs"}`)

func (s *server) fail(w http.ResponseWriter, r *http.Request, err error) {
	status, message := http.StatusInternalServerError, "something went wrong"
	switch {
	case errors.Is(err, store.ErrNotFound):
		status, message = http.StatusNotFound, err.Error()
	case errors.Is(err, store.ErrInvalidName), errors.Is(err, errBadBody):
		status, message = http.StatusBadRequest, err.Error()
	case r.Context().Err() != nil:
		return // the client has gone away
	default:
		s.log.Error("request failed", "method", r.Method, "path", r.URL.Path, "error", err)
	}
	writeJSON(w, status, map[string]string{"error": message})
}
