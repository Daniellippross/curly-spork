// Package catalog holds the ingredients the app knows, and recipes that every
// account can see. To add to them, edit ingredients.json and recipes.json; the
// database picks up the changes the next time the app starts.
package catalog

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/daniellippross/curly-spork/internal/kitchen"
)

//go:embed ingredients.json
var ingredientsJSON []byte

//go:embed recipes.json
var recipesJSON []byte

// Catalog is a set of recipes and the ingredients they use.
type Catalog struct {
	Groups  []Group
	Recipes []Recipe
}

// Group is the ingredients of one category.
type Group struct {
	Category    string       `json:"category"`
	Ingredients []Ingredient `json:"ingredients"`
}

// Ingredient is a canonical ingredient. Aliases are other names for it, and
// for anything close enough to cook with in its place.
type Ingredient struct {
	Name    string   `json:"name"`
	Aliases []string `json:"aliases"`
}

// Recipe is a recipe that everyone can see. It is written the same way as the
// ones people add themselves, plus an ID that must never change.
type Recipe struct {
	ID string `json:"id"`
	kitchen.Draft
}

// Load returns the built-in catalog.
func Load() (Catalog, error) {
	var c Catalog
	if err := decode(ingredientsJSON, &c.Groups); err != nil {
		return Catalog{}, fmt.Errorf("ingredients.json: %w", err)
	}
	if err := decode(recipesJSON, &c.Recipes); err != nil {
		return Catalog{}, fmt.Errorf("recipes.json: %w", err)
	}
	return c, c.Validate()
}

func decode(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields() // catches misspelled fields
	return dec.Decode(v)
}

// Validate reports the first mistake that would make matching unreliable: a
// name with two meanings, or a recipe that uses an unknown ingredient.
func (c Catalog) Validate() error {
	owner := map[string]string{} // key -> canonical name
	for _, g := range c.Groups {
		if g.Category == "" {
			return fmt.Errorf("an ingredient group has no category")
		}
		for _, in := range g.Ingredients {
			for _, name := range append([]string{in.Name}, in.Aliases...) {
				key := kitchen.Key(name)
				if key == "" {
					return fmt.Errorf("ingredient %q has an empty name or alias", in.Name)
				}
				if other, taken := owner[key]; taken {
					return fmt.Errorf("%q means both %q and %q", name, other, in.Name)
				}
				owner[key] = in.Name
			}
		}
	}

	ids := map[string]bool{}
	for _, r := range c.Recipes {
		if r.ID == "" {
			return fmt.Errorf("recipe %q has no id", r.Title)
		}
		if ids[r.ID] {
			return fmt.Errorf("two recipes have the id %q", r.ID)
		}
		ids[r.ID] = true
		_, lines, err := r.Clean()
		if err != nil {
			return fmt.Errorf("recipe %q: %w", r.ID, err)
		}
		for _, line := range lines {
			if !slices.ContainsFunc(kitchen.LookupKeys(line.Name), func(key string) bool { return owner[key] != "" }) {
				return fmt.Errorf("recipe %q uses %q, which is not in ingredients.json", r.ID, line.Name)
			}
		}
	}
	return nil
}
