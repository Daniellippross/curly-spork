package store

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/daniellippross/curly-spork/internal/catalog"
	"github.com/daniellippross/curly-spork/internal/kitchen"
)

func group(ingredients ...catalog.Ingredient) []catalog.Group {
	return []catalog.Group{{Category: "Food", Ingredients: ingredients}}
}

func draft(title string, ingredients ...string) kitchen.Draft {
	return kitchen.Draft{Title: title, Ingredients: ingredients, Steps: []string{"Cook."}}
}

var testCatalog = catalog.Catalog{
	Groups:  group(catalog.Ingredient{Name: "pasta", Aliases: []string{"spaghetti"}}, catalog.Ingredient{Name: "egg"}),
	Recipes: []catalog.Recipe{{ID: "carbonara", Draft: draft("Carbonara", "200 g spaghetti", "3 large eggs")}},
}

func open(t *testing.T, path string, c catalog.Catalog) *Store {
	t.Helper()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if err := s.Sync(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	return s
}

func dbPath(t *testing.T) string {
	// Characters that mean something in a URI must not confuse the driver.
	return filepath.Join(t.TempDir(), "my 100% pantry?#.db")
}

func account(t *testing.T, s *Store, email string) *Account {
	t.Helper()
	a, err := s.CreateAccount(t.Context(), email, "hash of "+email)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func add(t *testing.T, a *Account, name string) kitchen.PantryItem {
	t.Helper()
	item, err := a.AddToPantry(t.Context(), name)
	if err != nil {
		t.Fatal(err)
	}
	return item
}

func create(t *testing.T, a *Account, d kitchen.Draft) kitchen.Recipe {
	t.Helper()
	r, err := a.CreateRecipe(t.Context(), d)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func expectPantry(t *testing.T, a *Account, want ...string) {
	t.Helper()
	items, err := a.Pantry(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, item := range items {
		got = append(got, item.Name)
	}
	if !reflect.DeepEqual(got, append([]string{}, want...)) {
		t.Errorf("%s's pantry = %q, want %q", a.Email, got, want)
	}
}

func knownNames(t *testing.T, a *Account) string {
	t.Helper()
	known, err := a.Ingredients(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, in := range known {
		names = append(names, in.Name)
	}
	return strings.Join(names, ", ")
}

func TestAddToPantryRecognizesNames(t *testing.T) {
	a := account(t, open(t, dbPath(t), testCatalog), "ada@example.com")
	if add(t, a, "Large Eggs") != add(t, a, " egg ") {
		t.Error("spellings of the same ingredient were added separately")
	}
	add(t, a, "Spaghetti")
	expectPantry(t, a, "egg", "pasta")

	if item := add(t, a, "Dragon  Fruit"); item.Name != "dragon fruit" || item.Category != "Other" || !item.Custom || item.RecipeCount != 0 {
		t.Errorf("custom ingredient = %+v", item)
	}
	var input kitchen.InputError
	for _, bad := range []string{"", "  ", "!?", strings.Repeat("x", 101)} {
		if _, err := a.AddToPantry(t.Context(), bad); !errors.As(err, &input) {
			t.Errorf("AddToPantry(%q) = %v, want an InputError", bad, err)
		}
	}
}

func TestCustomIngredientsMatchAndAreForgotten(t *testing.T) {
	a := account(t, open(t, dbPath(t), testCatalog), "ada@example.com")
	r := create(t, a, draft("Tart", "4 fresh figs, halved"))
	item := add(t, a, "Figs")
	if item.Name != "figs" || item.RecipeCount != 1 {
		t.Errorf("item = %+v, want figs, used by the tart", item)
	}
	r, err := a.Recipe(t.Context(), r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if in := r.Ingredients[0]; !in.InPantry || !in.Custom || in.Name != "fresh figs" || in.Text != "4 fresh figs, halved" {
		t.Errorf("ingredient = %+v", in)
	}

	if err := a.RemoveFromPantry(t.Context(), item.ID); err != nil {
		t.Fatal(err)
	}
	if got := knownNames(t, a); got != "egg, figs, pasta" {
		t.Errorf("known = %s, want figs kept while the tart uses it", got)
	}
	if err := a.DeleteRecipe(t.Context(), r.ID); err != nil {
		t.Fatal(err)
	}
	if got := knownNames(t, a); got != "egg, pasta" {
		t.Errorf("known = %s, want figs forgotten", got)
	}
}

func TestRecipeLifecycle(t *testing.T) {
	a := account(t, open(t, dbPath(t), testCatalog), "ada@example.com")
	add(t, a, "eggs")
	d := draft("Omelette", "3 eggs", "1/2 tsp salt", "1 egg yolk (optional)")
	d.Description, d.Minutes, d.Servings = "Quick.", 10, 1
	r := create(t, a, d)
	if !r.Own || r.Title != "Omelette" || r.Description != "Quick." || r.Minutes != 10 || r.Servings != 1 || len(r.Steps) != 1 {
		t.Errorf("recipe = %+v", r)
	}
	if in := r.Ingredients; len(in) != 3 || !in[0].InPantry || in[1].InPantry || in[1].Quantity != 0.5 || in[1].Unit != "tsp" || !in[2].Optional {
		t.Errorf("ingredients = %+v", r.Ingredients)
	}

	if err := a.Select(t.Context(), r.ID); err != nil {
		t.Fatal(err)
	}
	r, err := a.UpdateRecipe(t.Context(), r.ID, draft("Plain omelette", "2 eggs"))
	if err != nil {
		t.Fatal(err)
	}
	if r.Title != "Plain omelette" || len(r.Ingredients) != 1 || !r.Selected || r.Minutes != 0 {
		t.Errorf("after the update: %+v", r)
	}
	if _, err := a.UpdateRecipe(t.Context(), r.ID, draft("", "2 eggs")); err == nil {
		t.Error("an update without a title was accepted")
	}

	if err := a.DeleteRecipe(t.Context(), r.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Recipe(t.Context(), r.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted recipe: %v, want ErrNotFound", err)
	}
	if selected, err := a.SelectedRecipes(t.Context()); err != nil || len(selected) != 0 {
		t.Errorf("selected = %v, %v, want none", selected, err)
	}
}

func TestAccountsAreSeparate(t *testing.T) {
	ctx := t.Context()
	s := open(t, dbPath(t), testCatalog)
	ada, bob := account(t, s, "ada@example.com"), account(t, s, "bob@example.com")
	if _, err := s.CreateAccount(ctx, "ada@example.com", "x"); !errors.Is(err, ErrEmailTaken) {
		t.Errorf("second account for ada = %v, want ErrEmailTaken", err)
	}

	egg := add(t, ada, "egg")
	secret := add(t, ada, "secret spice")
	pie := create(t, ada, draft("Pie", "secret spice", "egg"))
	for _, id := range []string{pie.ID, "carbonara"} {
		if err := ada.Select(ctx, id); err != nil {
			t.Fatal(err)
		}
	}

	expectPantry(t, bob)
	if got := knownNames(t, bob); got != "egg, pasta" {
		t.Errorf("bob knows %s, want only the catalog", got)
	}
	recipes, err := bob.Recipes(ctx)
	if err != nil || len(recipes) != 1 || recipes[0].ID != "carbonara" || recipes[0].Selected || recipes[0].Ingredients[1].InPantry {
		t.Errorf("bob sees %+v, %v, want only an unselected carbonara", recipes, err)
	}

	_, readErr := bob.Recipe(ctx, pie.ID)
	_, updateErr := bob.UpdateRecipe(ctx, pie.ID, draft("Mine", "egg"))
	_, catalogErr := bob.UpdateRecipe(ctx, "carbonara", draft("Mine", "egg"))
	for what, err := range map[string]error{
		"read": readErr, "update": updateErr, "delete": bob.DeleteRecipe(ctx, pie.ID), "select": bob.Select(ctx, pie.ID),
		"update a catalog recipe": catalogErr, "delete a catalog recipe": bob.DeleteRecipe(ctx, "carbonara"),
	} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("bob could %s: %v, want ErrNotFound", what, err)
		}
	}

	// The same name in bob's kitchen is a different ingredient.
	if add(t, bob, "secret spice").ID == secret.ID {
		t.Error("bob shares ada's own ingredient")
	}
	for _, id := range []int64{egg.ID, secret.ID} {
		if err := bob.RemoveFromPantry(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	if err := bob.Deselect(ctx, "carbonara"); err != nil {
		t.Fatal(err)
	}
	expectPantry(t, ada, "egg", "secret spice")
	if selected, err := ada.SelectedRecipes(ctx); err != nil || len(selected) != 2 {
		t.Errorf("ada's selection = %+v, %v, want both recipes", selected, err)
	}
}

func TestSessions(t *testing.T) {
	ctx := t.Context()
	s := open(t, dbPath(t), testCatalog)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	ada := account(t, s, "ada@example.com")

	token, expires, err := ada.StartSession(ctx)
	if err != nil || !expires.Equal(now.Add(sessionLength)) {
		t.Fatalf("expires %v, %v", expires, err)
	}
	var stored int
	if err := s.db.QueryRow("SELECT count(*) FROM sessions WHERE CAST(token_hash AS TEXT) = ?", token).Scan(&stored); err != nil || stored != 0 {
		t.Errorf("the token itself is in the database: %d, %v", stored, err)
	}
	a, renewed, err := s.Session(ctx, token)
	if err != nil || a.Email != "ada@example.com" || a.id != ada.id || !renewed.IsZero() {
		t.Errorf("session = %+v, renewed %v, %v", a, renewed, err)
	}

	now = now.Add(20 * 24 * time.Hour)
	if _, renewed, err = s.Session(ctx, token); err != nil || !renewed.Equal(now.Add(sessionLength)) {
		t.Errorf("a visit after 20 days renewed until %v, %v", renewed, err)
	}
	now = now.Add(20 * 24 * time.Hour)
	if _, _, err = s.Session(ctx, token); err != nil {
		t.Errorf("the renewed session ended early: %v", err)
	}
	now = now.Add(sessionLength)
	if _, _, err = s.Session(ctx, token); !errors.Is(err, ErrNotFound) {
		t.Errorf("expired session = %v, want ErrNotFound", err)
	}

	token, _, err = ada.StartSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EndSession(ctx, token); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{token, "", "nonsense"} {
		if _, _, err := s.Session(ctx, bad); !errors.Is(err, ErrNotFound) {
			t.Errorf("Session(%q) = %v, want ErrNotFound", bad, err)
		}
	}
}

func TestUserDataSurvivesCatalogChanges(t *testing.T) {
	ctx, path := t.Context(), dbPath(t)
	s := open(t, path, testCatalog)
	ada := account(t, s, "ada@example.com")
	for _, name := range []string{"egg", "noodles", "saffron", "pasta"} {
		add(t, ada, name)
	}
	mine := create(t, ada, draft("Mine", "fresh noodles", "egg", "saffron", "tofu"))
	for _, id := range []string{mine.ID, "carbonara"} {
		if err := ada.Select(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("the database is not at the path it was given: %v", err)
	}

	// "noodles" becomes an alias of pasta, "saffron" joins the catalog, and
	// "egg" and the only recipe leave it.
	next := catalog.Catalog{Groups: group(catalog.Ingredient{Name: "pasta", Aliases: []string{"noodle"}}, catalog.Ingredient{Name: "saffron"})}
	for range 2 { // the second time, nothing changes
		s = open(t, path, next)
		ada, _, err := s.AccountByEmail(ctx, "ada@example.com")
		if err != nil {
			t.Fatal(err)
		}
		expectPantry(t, ada, "pasta", "saffron", "egg") // egg is last: it is now in "Other"
		if got := knownNames(t, ada); got != "egg, pasta, saffron, tofu" {
			t.Errorf("known = %s", got)
		}
		selected, err := ada.SelectedRecipes(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(selected) != 1 || selected[0].ID != mine.ID {
			t.Fatalf("selected = %+v, want only the user's own recipe", selected)
		}
		var have []string
		for _, in := range selected[0].Ingredients {
			if in.InPantry {
				have = append(have, in.Text+"="+in.Ingredient)
			}
		}
		if got := strings.Join(have, ", "); got != "fresh noodles=pasta, egg=egg, saffron=saffron" {
			t.Errorf("at home: %s", got)
		}
		s.Close()
	}
}

func TestFirstAccountInheritsTheOldPantry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(migrations[0] + `
		INSERT INTO ingredients (key, name, category, custom) VALUES ('egg', 'egg', 'Food', 0), ('dragon fruit', 'dragon fruit', 'Other', 1), ('pasta', 'pasta', 'Food', 0);
		INSERT INTO recipes VALUES ('soup', 'Soup', '', 1, 1, '[]');
		INSERT INTO recipe_ingredients VALUES ('soup', 1, 0, 1, '', '', 0);
		INSERT INTO selected_recipes VALUES ('soup');
		INSERT INTO pantry VALUES (1), (2);
		PRAGMA user_version = 1`); err != nil {
		t.Fatal(err)
	}
	old.Close()

	s := open(t, path, testCatalog)
	expectPantry(t, account(t, s, "ada@example.com"), "egg", "dragon fruit")
	expectPantry(t, account(t, s, "bob@example.com"))
}

func TestOpenRefusesNewerDatabase(t *testing.T) {
	path := dbPath(t)
	s := open(t, path, testCatalog)
	if _, err := s.db.Exec("PRAGMA user_version = 999"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, err := Open(t.Context(), path); err == nil || !strings.Contains(err.Error(), "newer version") {
		t.Errorf("Open = %v, want a complaint about a newer version", err)
	}
}
