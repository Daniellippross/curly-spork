package catalog

import (
	"strings"
	"testing"
)

func TestBuiltInCatalogIsValid(t *testing.T) {
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Recipes) == 0 {
		t.Error("no recipes")
	}
}

func TestValidateRejectsMistakes(t *testing.T) {
	groups := []Group{{Category: "Veg", Ingredients: []Ingredient{{Name: "onion", Aliases: []string{"red onion"}}, {Name: "leek"}}}}
	recipe := func(ingredients ...RecipeIngredient) Recipe {
		return Recipe{ID: "r", Title: "R", Minutes: 1, Servings: 1, Steps: []string{"cook"}, Ingredients: ingredients}
	}
	onion := RecipeIngredient{Name: "onion"}
	for name, tc := range map[string]struct {
		catalog Catalog
		want    string
	}{
		"ambiguous alias": {Catalog{Groups: append(groups, Group{Category: "x", Ingredients: []Ingredient{{Name: "Red Onions"}}})}, "means both"},
		"unknown":         {Catalog{groups, []Recipe{recipe(RecipeIngredient{Name: "saffron"})}}, "not a name"},
		"alias in recipe": {Catalog{groups, []Recipe{recipe(RecipeIngredient{Name: "red onion"})}}, "not a name"},
		"listed twice":    {Catalog{groups, []Recipe{recipe(onion, onion)}}, "twice"},
		"duplicate id":    {Catalog{groups, []Recipe{recipe(onion), recipe(onion)}}, "two recipes"},
		"all optional":    {Catalog{groups, []Recipe{recipe(RecipeIngredient{Name: "onion", Optional: true})}}, "no required"},
	} {
		t.Run(name, func(t *testing.T) {
			if err := tc.catalog.Validate(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Validate = %v, want an error containing %q", err, tc.want)
			}
		})
	}
}
