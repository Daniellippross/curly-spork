package server

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daniellippross/curly-spork/internal/catalog"
	"github.com/daniellippross/curly-spork/internal/kitchen"
	"github.com/daniellippross/curly-spork/internal/store"
)

// client is a browser: it keeps the session cookie between requests.
type client struct {
	t      *testing.T
	h      http.Handler
	cookie *http.Cookie
}

// newServer serves the built-in ingredients, and no recipes, from an empty
// database.
func newServer(t *testing.T) http.Handler {
	t.Helper()
	st, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	c, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	c.Recipes = nil
	if err := st.Sync(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	return New(st, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

const password = "correct horse"

func login(email, password string) string {
	return fmt.Sprintf(`{"email": %q, "password": %q}`, email, password)
}

func signUp(t *testing.T, h http.Handler, email string) *client {
	t.Helper()
	c := &client{t: t, h: h}
	c.expect(201, "POST", "/api/v1/accounts", login(email, password))
	return c
}

func (c *client) do(method, path, body string, header ...string) *httptest.ResponseRecorder {
	c.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	for i := 0; i < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	if c.cookie != nil {
		req.AddCookie(c.cookie)
	}
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, req)
	for _, cookie := range rec.Result().Cookies() {
		c.cookie = cookie
		if cookie.Expires.Before(time.Now()) {
			c.cookie = nil
		}
	}
	return rec
}

func (c *client) expect(status int, method, path, body string) []byte {
	c.t.Helper()
	rec := c.do(method, path, body)
	if rec.Code != status {
		c.t.Fatalf("%s %s = %d %s, want %d", method, path, rec.Code, rec.Body, status)
	}
	return rec.Body.Bytes()
}

func (c *client) add(names ...string) {
	c.t.Helper()
	for _, name := range names {
		c.expect(200, "POST", "/api/v1/pantry", fmt.Sprintf(`{"name": %q}`, name))
	}
}

func (c *client) create(title string, ingredients ...string) string {
	c.t.Helper()
	body, _ := json.Marshal(kitchen.Draft{Title: title, Ingredients: ingredients})
	return decode[kitchen.Recipe](c, c.expect(201, "POST", "/api/v1/recipes", string(body))).ID
}

func decode[T any](c *client, body []byte) (v T) {
	c.t.Helper()
	if err := json.Unmarshal(body, &v); err != nil {
		c.t.Fatalf("%v in %s", err, body)
	}
	return v
}

func list[T any](c *client, path string) []T {
	c.t.Helper()
	out := decode[struct{ Items []T }](c, c.expect(200, "GET", "/api/v1/"+path, ""))
	if out.Items == nil {
		c.t.Fatalf("GET %s: items is null", path)
	}
	return out.Items
}

func TestFromPantryToShoppingList(t *testing.T) {
	c := signUp(t, newServer(t), "ada@example.com")
	for _, path := range []string{"pantry", "recipes", "suggestions", "selection", "shopping-list"} {
		if items := list[any](c, path); len(items) != 0 {
			t.Errorf("%s starts with %d items, want none", path, len(items))
		}
	}

	c.add("Eggs", "butter", "cheddar cheese")
	omelette := c.create("Omelette", "3 eggs", "1 tbsp butter", "parsley (optional)")
	toastie := c.create("Toastie", "2 slices bread", "60 g cheddar")
	frenchToast := c.create("French toast", "4 slices bread", "2 eggs", "120 ml milk")
	c.create("Soup", "2 leeks")

	suggestions := list[kitchen.Summary](c, "suggestions")
	if len(suggestions) != 3 || suggestions[0].ID != omelette || len(suggestions[0].Missing) != 0 {
		t.Fatalf("suggestions = %+v, want an omelette with nothing missing first, and no soup", suggestions)
	}
	if found := list[kitchen.Summary](c, "recipes?q=leek"); len(found) != 1 || found[0].Title != "Soup" {
		t.Errorf("search = %+v, want the soup", found)
	}

	for _, id := range []string{toastie, toastie, frenchToast} {
		c.expect(204, "PUT", "/api/v1/selection/"+id, "")
	}
	items := list[kitchen.ShoppingItem](c, "shopping-list")
	if len(items) != 2 || items[0].Name != "milk" || items[1].Name != "bread" ||
		len(items[1].Amounts) != 1 || items[1].Amounts[0] != (kitchen.Amount{Quantity: 6, Unit: "slice"}) {
		t.Errorf("shopping list = %+v, want milk and 6 slices of bread", items)
	}
	c.add("bread", "milk")
	if left := list[any](c, "shopping-list"); len(left) != 0 {
		t.Errorf("shopping list after buying everything = %v", left)
	}
	c.expect(204, "DELETE", "/api/v1/selection/"+toastie, "")
	if left := list[any](c, "selection"); len(left) != 1 {
		t.Errorf("%d recipes selected, want 1", len(left))
	}
}

func TestOwnRecipes(t *testing.T) {
	h := newServer(t)
	ada, bob := signUp(t, h, "ada@example.com"), signUp(t, h, "bob@example.com")
	path := "/api/v1/recipes/" + ada.create("Soup", "2 leeks")

	r := decode[kitchen.Recipe](ada, ada.expect(200, "PUT", path, `{"title": "Leek soup", "ingredients": ["3 leeks"], "steps": ["1. Boil."]}`))
	if r.Title != "Leek soup" || r.Ingredients[0].Text != "3 leeks" || r.Steps[0] != "Boil." || !r.Own {
		t.Errorf("updated recipe = %+v", r)
	}

	body := `{"title": "Stolen", "ingredients": ["egg"]}`
	bob.expect(404, "GET", path, "")
	bob.expect(404, "PUT", path, body)
	bob.expect(404, "DELETE", path, "")
	if seen := list[any](bob, "recipes"); len(seen) != 0 {
		t.Errorf("bob sees ada's recipes: %v", seen)
	}

	ada.expect(204, "DELETE", path, "")
	ada.expect(404, "GET", path, "")
}

func TestEverythingButTheFrontDoorNeedsALogin(t *testing.T) {
	h := newServer(t)
	for _, route := range []string{
		"GET session", "GET ingredients", "GET pantry", "POST pantry", "DELETE pantry/1",
		"GET recipes", "POST recipes", "GET recipes/x", "PUT recipes/x", "DELETE recipes/x", "GET suggestions",
		"GET selection", "PUT selection/x", "DELETE selection/x", "GET shopping-list",
	} {
		method, path, _ := strings.Cut(route, " ")
		for _, cookie := range []*http.Cookie{nil, {Name: cookieName, Value: "made-up"}} {
			c := &client{t: t, h: h, cookie: cookie}
			c.expect(401, method, "/api/v1/"+path, "{}")
		}
	}
}

func TestLogInAndOut(t *testing.T) {
	h := newServer(t)
	c := signUp(t, h, "Ada@Example.com")
	if who := decode[accountInfo](c, c.expect(200, "GET", "/api/v1/session", "")); who.Email != "ada@example.com" {
		t.Errorf("logged in as %q", who.Email)
	}
	c.add("egg")
	stolen := *c

	c.expect(204, "DELETE", "/api/v1/session", "")
	if c.cookie != nil {
		t.Error("logging out left the cookie behind")
	}
	stolen.expect(401, "GET", "/api/v1/pantry", "") // the token is dead, not just forgotten
	c.expect(204, "DELETE", "/api/v1/session", "")

	wrong := c.expect(401, "POST", "/api/v1/session", login("ada@example.com", "wrong password"))
	unknown := c.expect(401, "POST", "/api/v1/session", login("eve@example.com", password))
	if string(wrong) != string(unknown) {
		t.Errorf("the response tells which accounts exist: %s, %s", wrong, unknown)
	}
	c.expect(200, "POST", "/api/v1/session", login(" ADA@example.com", password))
	if pantry := list[kitchen.PantryItem](c, "pantry"); len(pantry) != 1 || pantry[0].Name != "egg" {
		t.Errorf("pantry after logging in again = %+v, want the egg", pantry)
	}

	c.expect(409, "POST", "/api/v1/accounts", login("ada@example.com", password))
}

func TestSessionCookie(t *testing.T) {
	c := &client{t: t, h: newServer(t)}
	for i, header := range [][]string{nil, {"X-Forwarded-Proto", "https"}} {
		rec := c.do("POST", "/api/v1/accounts", login(fmt.Sprintf("a%d@example.com", i), password), header...)
		cookie := rec.Result().Cookies()[0]
		if !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode || cookie.Secure != (header != nil) {
			t.Errorf("cookie with headers %v = %+v", header, cookie)
		}
		if strings.Contains(rec.Body.String(), cookie.Value) {
			t.Error("the token is readable in the response body")
		}
	}
}

func TestPasswordGuessingIsLimited(t *testing.T) {
	h := newServer(t)
	signUp(t, h, "ada@example.com")
	bob := signUp(t, h, "bob@example.com")
	guess := &client{t: t, h: h}
	for range loginsPerAccount {
		guess.expect(401, "POST", "/api/v1/session", login("ada@example.com", "wrong password"))
	}
	guess.expect(429, "POST", "/api/v1/session", login("ada@example.com", password))
	bob.expect(200, "POST", "/api/v1/session", login("bob@example.com", password))
}

func TestLimiter(t *testing.T) {
	now := time.Now()
	l := newLimiter(time.Minute)
	l.now = func() time.Time { return now }
	if !l.take("a", 2) || !l.take("a", 2) || l.take("a", 2) || !l.take("b", 2) {
		t.Error("want two attempts per key")
	}
	l.forget("a")
	if !l.take("a", 1) || l.take("a", 1) {
		t.Error("forget did not start the count again")
	}
	now = now.Add(time.Minute)
	if !l.take("a", 1) {
		t.Error("the limit outlived its window")
	}
}

func TestClientNetwork(t *testing.T) {
	for remote, want := range map[string]string{
		"192.0.2.1:1234": "192.0.2.1", "[::ffff:192.0.2.1]:1": "192.0.2.1",
		"[2001:db8:1:2:3::4]:1": "2001:db8:1:2::/64", "[fe80::1%eth0]:1": "fe80::/64", "odd": "odd",
	} {
		if got := clientNetwork(&http.Request{RemoteAddr: remote}); got != want {
			t.Errorf("clientNetwork(%s) = %s, want %s", remote, got, want)
		}
	}
}

func TestErrorsExplainThemselves(t *testing.T) {
	c := signUp(t, newServer(t), "ada@example.com")
	for _, tc := range []struct {
		status             int
		method, path, body string
		want               string
	}{
		{400, "POST", "accounts", login("not an email", password), "email"},
		{400, "POST", "accounts", login("new@example.com", "short"), "10 to 200"},
		{400, "POST", "pantry", `not json`, "JSON"},
		{400, "POST", "pantry", `{"name": " "}`, "name"},
		{400, "POST", "recipes", `{"title": "Soup"}`, "at least one ingredient"},
		{400, "POST", "recipes", `{"title": "Soup", "ingredients": ["For the base:"]}`, "heading"},
		{400, "POST", "recipes", `{"title": "` + strings.Repeat("x", maxBody) + `"}`, "JSON"},
		{404, "DELETE", "pantry/abc", "", "not found"},
		{404, "GET", "recipes/nope", "", "not found"},
		{404, "PUT", "selection/nope", "", "not found"},
		{404, "GET", "nope", "", "not found"},
	} {
		body := c.expect(tc.status, tc.method, "/api/v1/"+tc.path, tc.body)
		if out := decode[struct{ Error string }](c, body); !strings.Contains(out.Error, tc.want) {
			t.Errorf("%s %s: error %q, want it to mention %q", tc.method, tc.path, out.Error, tc.want)
		}
	}
}

func TestOtherWebsitesCannotActForTheUser(t *testing.T) {
	c := signUp(t, newServer(t), "ada@example.com")
	rec := c.do("POST", "/api/v1/pantry", `{"name": "egg"}`, "Sec-Fetch-Site", "cross-site")
	if rec.Code != http.StatusForbidden {
		t.Errorf("cross-site request = %d, want 403", rec.Code)
	}
}

func TestServesTheWebPage(t *testing.T) {
	c := &client{t: t, h: newServer(t)}
	for path, contentType := range map[string]string{"/": "text/html", "/app.js": "text/javascript", "/style.css": "text/css"} {
		rec := c.do("GET", path, "")
		if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), contentType) {
			t.Errorf("GET %s = %d %s", path, rec.Code, rec.Header().Get("Content-Type"))
		}
	}
}
