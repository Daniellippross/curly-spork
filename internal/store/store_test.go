package store

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/daniellippross/curly-spork/internal/catalog"
)

func group(ingredients ...catalog.Ingredient) []catalog.Group {
	return []catalog.Group{{Category: "Food", Ingredients: ingredients}}
}

func recipe(id string, names ...string) catalog.Recipe {
	r := catalog.Recipe{ID: id, Title: id, Minutes: 1, Servings: 1, Steps: []string{"cook"}}
	for _, name := range names {
		r.Ingredients = append(r.Ingredients, catalog.RecipeIngredient{Name: name, Quantity: 1.5, Unit: "g"})
	}
	return r
}

var testCatalog = catalog.Catalog{
	Groups:  group(catalog.Ingredient{Name: "pasta", Aliases: []string{"spaghetti"}}, catalog.Ingredient{Name: "egg"}),
	Recipes: []catalog.Recipe{recipe("carbonara", "pasta", "egg"), recipe("omelette", "egg")},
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

func add(t *testing.T, s *Store, name string) int64 {
	t.Helper()
	item, err := s.AddToPantry(t.Context(), name)
	if err != nil {
		t.Fatal(err)
	}
	return item.ID
}

func pantry(t *testing.T, s *Store) []string {
	t.Helper()
	items, err := s.Pantry(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, item := range items {
		names = append(names, item.Name)
	}
	return names
}

func expectPantry(t *testing.T, s *Store, want ...string) {
	t.Helper()
	if got := pantry(t, s); !reflect.DeepEqual(got, append([]string{}, want...)) {
		t.Errorf("pantry = %q, want %q", got, want)
	}
}

func TestAddToPantryRecognizesNames(t *testing.T) {
	s := open(t, dbPath(t), testCatalog)
	if add(t, s, "Eggs") != add(t, s, " egg ") {
		t.Error("spellings of the same ingredient were added separately")
	}
	add(t, s, "Spaghetti")
	expectPantry(t, s, "egg", "pasta")

	item, err := s.AddToPantry(t.Context(), "Dragon  Fruit")
	if err != nil {
		t.Fatal(err)
	}
	if item.Name != "dragon fruit" || item.Category != "Other" || item.RecipeCount != 0 {
		t.Errorf("custom ingredient = %+v", item)
	}

	for _, bad := range []string{"", "  ", "!?", strings.Repeat("x", 61)} {
		if _, err := s.AddToPantry(t.Context(), bad); !errors.Is(err, ErrInvalidName) {
			t.Errorf("AddToPantry(%q) = %v, want ErrInvalidName", bad, err)
		}
	}
}

func TestRemovingACustomIngredientForgetsIt(t *testing.T) {
	s := open(t, dbPath(t), testCatalog)
	for _, id := range []int64{add(t, s, "egg"), add(t, s, "eggg")} {
		if err := s.RemoveFromPantry(t.Context(), id); err != nil {
			t.Fatal(err)
		}
	}
	expectPantry(t, s)
	known, err := s.Ingredients(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(known) != 2 {
		t.Errorf("known ingredients = %+v, want only the catalog's egg and pasta", known)
	}
}

func TestRecipesReflectPantryAndSelection(t *testing.T) {
	s := open(t, dbPath(t), testCatalog)
	add(t, s, "eggs")
	if err := s.Select(t.Context(), "carbonara"); err != nil {
		t.Fatal(err)
	}
	r, err := s.Recipe(t.Context(), "carbonara")
	if err != nil {
		t.Fatal(err)
	}
	if !r.Selected || len(r.Ingredients) != 2 {
		t.Fatalf("recipe = %+v", r)
	}
	if in := r.Ingredients[0]; in.Name != "pasta" || in.InPantry || in.Quantity != 1.5 || in.Unit != "g" {
		t.Errorf("first ingredient = %+v", in)
	}
	if in := r.Ingredients[1]; in.Name != "egg" || !in.InPantry {
		t.Errorf("second ingredient = %+v", in)
	}

	if err := s.Deselect(t.Context(), "carbonara"); err != nil {
		t.Fatal(err)
	}
	if selected, err := s.SelectedRecipes(t.Context()); err != nil || len(selected) != 0 {
		t.Errorf("selected = %v, %v", selected, err)
	}
	if err := s.Select(t.Context(), "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("selecting an unknown recipe = %v, want ErrNotFound", err)
	}
}

func TestUserDataSurvivesCatalogChanges(t *testing.T) {
	path := dbPath(t)
	s := open(t, path, testCatalog)
	add(t, s, "egg")
	add(t, s, "noodles")
	add(t, s, "saffron")
	for _, id := range []string{"carbonara", "omelette"} {
		if err := s.Select(t.Context(), id); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("the database is not at the path it was given: %v", err)
	}

	// "noodles" becomes an alias of pasta, "saffron" joins the catalog, "egg"
	// leaves it, and so does one of the selected recipes.
	s = open(t, path, catalog.Catalog{
		Groups:  group(catalog.Ingredient{Name: "pasta", Aliases: []string{"noodle"}}, catalog.Ingredient{Name: "saffron"}),
		Recipes: []catalog.Recipe{recipe("carbonara", "pasta", "saffron")},
	})
	expectPantry(t, s, "pasta", "saffron", "egg") // egg is last: it is now in "Other"
	recipes, err := s.SelectedRecipes(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(recipes) != 1 || recipes[0].ID != "carbonara" || !recipes[0].Ingredients[0].InPantry {
		t.Errorf("selected = %+v, want carbonara with pasta at home", recipes)
	}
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
