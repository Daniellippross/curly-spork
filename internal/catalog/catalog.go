// Package catalog holds the built-in ingredients and recipes. To add to them,
// edit ingredients.json and recipes.json; the database picks up the changes the
// next time the app starts.
package catalog

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"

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

// Recipe is a recipe as written in recipes.json.
type Recipe struct {
	ID          string             `json:"id"`
	Title       string             `json:"title"`
	Description string             `json:"description"`
	Minutes     int                `json:"minutes"`
	Servings    int                `json:"servings"`
	Ingredients []RecipeIngredient `json:"ingredients"`
	Steps       []string           `json:"steps"`
}

// RecipeIngredient refers to an Ingredient by its canonical name.
type RecipeIngredient struct {
	Name     string  `json:"name"`
	Quantity float64 `json:"quantity"`
	Unit     string  `json:"unit"`
	Note     string  `json:"note"`
	Optional bool    `json:"optional"`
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
	names := map[string]bool{}
	owner := map[string]string{} // key -> canonical name
	claim := func(name, canonical string) error {
		key := kitchen.Key(name)
		if key == "" {
			return fmt.Errorf("ingredient %q has an empty name or alias", canonical)
		}
		if other, taken := owner[key]; taken {
			return fmt.Errorf("%q means both %q and %q", name, other, canonical)
		}
		owner[key] = canonical
		return nil
	}
	for _, g := range c.Groups {
		if g.Category == "" {
			return fmt.Errorf("an ingredient group has no category")
		}
		for _, in := range g.Ingredients {
			names[in.Name] = true
			for _, name := range append([]string{in.Name}, in.Aliases...) {
				if err := claim(name, in.Name); err != nil {
					return err
				}
			}
		}
	}

	ids := map[string]bool{}
	for _, r := range c.Recipes {
		if r.ID == "" || r.Title == "" || r.Minutes <= 0 || r.Servings <= 0 || len(r.Steps) == 0 {
			return fmt.Errorf("recipe %q needs an id, title, minutes, servings and steps", r.ID)
		}
		if ids[r.ID] {
			return fmt.Errorf("two recipes have the id %q", r.ID)
		}
		ids[r.ID] = true
		seen := map[string]bool{}
		required := 0
		for _, in := range r.Ingredients {
			if !names[in.Name] {
				return fmt.Errorf("recipe %q uses %q, which is not a name in ingredients.json", r.ID, in.Name)
			}
			if seen[in.Name] {
				return fmt.Errorf("recipe %q lists %q twice", r.ID, in.Name)
			}
			seen[in.Name] = true
			if in.Quantity < 0 {
				return fmt.Errorf("recipe %q has a negative amount of %q", r.ID, in.Name)
			}
			if !in.Optional {
				required++
			}
		}
		if required == 0 {
			return fmt.Errorf("recipe %q has no required ingredients", r.ID)
		}
	}
	return nil
}
