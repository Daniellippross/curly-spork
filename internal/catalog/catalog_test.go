package catalog

import (
	"strings"
	"testing"

	"github.com/daniellippross/curly-spork/internal/kitchen"
)

func TestBuiltInCatalogIsValid(t *testing.T) {
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Groups) == 0 {
		t.Error("no ingredients")
	}
}

func TestDecodeReadsRecipes(t *testing.T) {
	var got []Recipe
	err := decode([]byte(`[{"id": "soup", "title": "Soup", "servings": 2, "ingredients": ["2 leeks"], "steps": ["Boil."]}]`), &got)
	if err != nil || len(got) != 1 || got[0].ID != "soup" || got[0].Title != "Soup" || got[0].Ingredients[0] != "2 leeks" {
		t.Errorf("got %+v, %v", got, err)
	}
	if err := decode([]byte(`[{"id": "soup", "titel": "Soup"}]`), &got); err == nil {
		t.Error("a misspelled field was accepted")
	}
}

func TestValidate(t *testing.T) {
	groups := []Group{{Category: "Veg", Ingredients: []Ingredient{{Name: "onion", Aliases: []string{"red onion"}}, {Name: "leek"}}}}
	recipe := func(ingredients ...string) Recipe {
		return Recipe{ID: "r", Draft: kitchen.Draft{Title: "R", Ingredients: ingredients}}
	}
	for name, tc := range map[string]struct {
		catalog Catalog
		want    string
	}{
		"fine":            {Catalog{groups, []Recipe{recipe("2 large red onions, sliced", "leek (optional)")}}, ""},
		"ambiguous alias": {Catalog{Groups: append(groups, Group{Category: "x", Ingredients: []Ingredient{{Name: "Red Onions"}}})}, "means both"},
		"unknown":         {Catalog{groups, []Recipe{recipe("1 pinch saffron")}}, "not in ingredients.json"},
		"duplicate id":    {Catalog{groups, []Recipe{recipe("onion"), recipe("onion")}}, "two recipes"},
		"no id":           {Catalog{groups, []Recipe{{Draft: kitchen.Draft{Title: "R"}}}}, "no id"},
		"bad recipe":      {Catalog{groups, []Recipe{recipe()}}, "at least one ingredient"},
	} {
		t.Run(name, func(t *testing.T) {
			err := tc.catalog.Validate()
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Errorf("Validate = %v, want %q", err, tc.want)
			}
		})
	}
}
