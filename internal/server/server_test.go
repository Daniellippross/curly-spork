package server

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/daniellippross/curly-spork/internal/catalog"
	"github.com/daniellippross/curly-spork/internal/kitchen"
	"github.com/daniellippross/curly-spork/internal/store"
)

type client struct {
	t *testing.T
	h http.Handler
}

// newClient serves the real catalog from an empty database.
func newClient(t *testing.T) client {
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
	if err := st.Sync(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	return client{t, New(st, slog.New(slog.NewTextHandler(io.Discard, nil)))}
}

func (c client) do(method, path, body string, header ...string) *httptest.ResponseRecorder {
	c.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	for i := 0; i < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, req)
	return rec
}

func (c client) expect(status int, method, path, body string) []byte {
	c.t.Helper()
	rec := c.do(method, path, body)
	if rec.Code != status {
		c.t.Fatalf("%s %s = %d %s, want %d", method, path, rec.Code, rec.Body, status)
	}
	return rec.Body.Bytes()
}

func (c client) add(names ...string) {
	c.t.Helper()
	for _, name := range names {
		body, _ := json.Marshal(map[string]string{"name": name})
		c.expect(200, "POST", "/api/v1/pantry", string(body))
	}
}

func list[T any](c client, path string) []T {
	c.t.Helper()
	var out struct{ Items []T }
	body := c.expect(200, "GET", path, "")
	if err := json.Unmarshal(body, &out); err != nil {
		c.t.Fatalf("GET %s: %v in %s", path, err, body)
	}
	if out.Items == nil {
		c.t.Fatalf("GET %s: items is null", path)
	}
	return out.Items
}

func TestFromPantryToShoppingList(t *testing.T) {
	c := newClient(t)
	for _, path := range []string{"pantry", "suggestions", "selection", "shopping-list"} {
		if items := list[any](c, "/api/v1/"+path); len(items) != 0 {
			t.Errorf("%s starts with %d items, want none", path, len(items))
		}
	}

	c.add("Eggs", "butter", "cheddar cheese", "salt", "pepper")
	suggestions := list[kitchen.Summary](c, "/api/v1/suggestions")
	if len(suggestions) == 0 || suggestions[0].ID != "cheese-omelette" || len(suggestions[0].Missing) != 0 {
		t.Fatalf("first suggestion = %+v, want a cheese omelette with nothing missing", suggestions[0])
	}

	c.expect(204, "PUT", "/api/v1/selection/grilled-cheese-sandwich", "")
	c.expect(204, "PUT", "/api/v1/selection/grilled-cheese-sandwich", "")
	c.expect(204, "PUT", "/api/v1/selection/french-toast", "")
	items := list[kitchen.ShoppingItem](c, "/api/v1/shopping-list")
	var names []string
	for _, item := range items {
		names = append(names, item.Name)
		if item.Name == "bread" && (len(item.Amounts) != 1 || item.Amounts[0] != kitchen.Amount{Quantity: 6, Unit: "slice"}) {
			t.Errorf("bread = %+v, want 6 slices in total", item.Amounts)
		}
	}
	if got := strings.Join(names, ", "); got != "milk, cinnamon, bread" {
		t.Errorf("shopping list = %s", got)
	}

	c.add("bread", "milk", "cinnamon")
	if left := list[any](c, "/api/v1/shopping-list"); len(left) != 0 {
		t.Errorf("shopping list after buying everything = %v", left)
	}
	c.expect(204, "DELETE", "/api/v1/selection/french-toast", "")
	if left := list[any](c, "/api/v1/selection"); len(left) != 1 {
		t.Errorf("%d recipes selected, want 1", len(left))
	}
}

func TestSearch(t *testing.T) {
	c := newClient(t)
	found := list[kitchen.Summary](c, "/api/v1/recipes?q=risotto")
	if len(found) != 1 || found[0].ID != "mushroom-risotto" {
		t.Errorf("search = %+v", found)
	}
}

func TestErrors(t *testing.T) {
	c := newClient(t)
	for _, tc := range []struct {
		status             int
		method, path, body string
	}{
		{400, "POST", "/api/v1/pantry", `not json`},
		{400, "POST", "/api/v1/pantry", `{"name": " "}`},
		{404, "DELETE", "/api/v1/pantry/abc", ""},
		{404, "GET", "/api/v1/recipes/nope", ""},
		{404, "PUT", "/api/v1/selection/nope", ""},
		{404, "GET", "/api/v1/nope", ""},
	} {
		body := c.expect(tc.status, tc.method, tc.path, tc.body)
		var out struct{ Error string }
		if err := json.Unmarshal(body, &out); err != nil || out.Error == "" {
			t.Errorf("%s %s: body %s has no error message", tc.method, tc.path, body)
		}
	}
}

func TestOtherWebsitesCannotChangeThePantry(t *testing.T) {
	c := newClient(t)
	rec := c.do("POST", "/api/v1/pantry", `{"name": "egg"}`, "Sec-Fetch-Site", "cross-site")
	if rec.Code != http.StatusForbidden {
		t.Errorf("cross-site request = %d, want 403", rec.Code)
	}
}

func TestServesTheWebPage(t *testing.T) {
	c := newClient(t)
	for path, contentType := range map[string]string{"/": "text/html", "/app.js": "text/javascript", "/style.css": "text/css"} {
		rec := c.do("GET", path, "")
		if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), contentType) {
			t.Errorf("GET %s = %d %s", path, rec.Code, rec.Header().Get("Content-Type"))
		}
	}
}
