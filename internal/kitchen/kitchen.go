// Package kitchen holds the rules of the app: what counts as the same
// ingredient, how well a recipe fits the pantry, and what still needs buying.
// It knows nothing about HTTP or SQL.
package kitchen

import (
	"cmp"
	"slices"
	"strings"
)

// CategoryOther is the category of ingredients that are not in the catalog.
const CategoryOther = "Other"

// Ingredient is something that can be in the pantry or in a recipe.
type Ingredient struct {
	ID       int64    `json:"id"`
	Name     string   `json:"name"`
	Category string   `json:"category"`
	Aliases  []string `json:"aliases"`
}

// PantryItem is an ingredient the user has at home.
type PantryItem struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Category string `json:"category"`
	// RecipeCount is how many recipes use the ingredient. Zero usually means
	// the name was not recognized, which is worth telling the user.
	RecipeCount int `json:"recipeCount"`
}

// RecipeIngredient is one line of a recipe's ingredient list. A zero Quantity
// means "to taste".
type RecipeIngredient struct {
	IngredientID int64   `json:"ingredientId"`
	Name         string  `json:"name"`
	Category     string  `json:"category"`
	Quantity     float64 `json:"quantity,omitempty"`
	Unit         string  `json:"unit,omitempty"`
	Note         string  `json:"note,omitempty"`
	Optional     bool    `json:"optional"`
	InPantry     bool    `json:"inPantry"`
}

// Recipe is a full recipe, with each ingredient checked against the pantry.
type Recipe struct {
	ID          string             `json:"id"`
	Title       string             `json:"title"`
	Description string             `json:"description"`
	Minutes     int                `json:"minutes"`
	Servings    int                `json:"servings"`
	Selected    bool               `json:"selected"`
	Ingredients []RecipeIngredient `json:"ingredients"`
	Steps       []string           `json:"steps"`
}

// Summary is what a list of recipes shows. Have and Missing cover required
// ingredients only; optional ones never count against a recipe.
type Summary struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Minutes     int      `json:"minutes"`
	Servings    int      `json:"servings"`
	Selected    bool     `json:"selected"`
	Have        []string `json:"have"`
	Missing     []string `json:"missing"`
}

// Summary compares the recipe with the pantry.
func (r Recipe) Summary() Summary {
	s := Summary{
		ID: r.ID, Title: r.Title, Description: r.Description,
		Minutes: r.Minutes, Servings: r.Servings, Selected: r.Selected,
		Have: []string{}, Missing: []string{},
	}
	for _, in := range r.Ingredients {
		switch {
		case in.Optional:
		case in.InPantry:
			s.Have = append(s.Have, in.Name)
		default:
			s.Missing = append(s.Missing, in.Name)
		}
	}
	return s
}

// Rank summarizes recipes, best fit first: fewest missing ingredients, then
// most ingredients already at home, then title.
func Rank(recipes []Recipe) []Summary {
	out := make([]Summary, 0, len(recipes))
	for _, r := range recipes {
		out = append(out, r.Summary())
	}
	slices.SortStableFunc(out, func(a, b Summary) int {
		return cmp.Or(
			cmp.Compare(len(a.Missing), len(b.Missing)),
			cmp.Compare(len(b.Have), len(a.Have)),
			strings.Compare(a.Title, b.Title),
		)
	})
	return out
}

// Suggest is Rank limited to recipes that use something from the pantry.
func Suggest(recipes []Recipe) []Summary {
	return slices.DeleteFunc(Rank(recipes), func(s Summary) bool { return len(s.Have) == 0 })
}

// Search keeps the recipes whose title or ingredients contain every word of
// the query. An empty query keeps them all.
func Search(recipes []Recipe, query string) []Recipe {
	words := strings.Fields(Key(query))
	if len(words) == 0 {
		return recipes
	}
	var out []Recipe
	for _, r := range recipes {
		text := Key(r.Title)
		for _, in := range r.Ingredients {
			text += " " + Key(in.Name) + " " + Key(in.Note)
		}
		if !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(text, w) }) {
			out = append(out, r)
		}
	}
	return out
}

// Amount is a quantity in one unit. An empty unit counts whole things.
type Amount struct {
	Quantity float64 `json:"quantity"`
	Unit     string  `json:"unit,omitempty"`
}

// ShoppingItem is a missing ingredient, combined across recipes.
type ShoppingItem struct {
	IngredientID int64  `json:"ingredientId"`
	Name         string `json:"name"`
	Category     string `json:"category"`
	// Amounts has one entry per unit: amounts in different units are listed
	// side by side and never converted. It is empty if every recipe says
	// "to taste".
	Amounts []Amount `json:"amounts"`
	// Recipes are the titles of the recipes that need the ingredient.
	Recipes []string `json:"recipes"`
}

// ShoppingList collects the required ingredients that the recipes need and the
// pantry lacks, sorted by category and name.
func ShoppingList(recipes []Recipe) []ShoppingItem {
	items := map[int64]*ShoppingItem{}
	for _, r := range recipes {
		for _, in := range r.Ingredients {
			if in.InPantry || in.Optional {
				continue
			}
			item := items[in.IngredientID]
			if item == nil {
				item = &ShoppingItem{
					IngredientID: in.IngredientID, Name: in.Name, Category: in.Category,
					Amounts: []Amount{},
				}
				items[in.IngredientID] = item
			}
			item.Recipes = append(item.Recipes, r.Title)
			if in.Quantity == 0 {
				continue
			}
			i := slices.IndexFunc(item.Amounts, func(a Amount) bool { return a.Unit == in.Unit })
			if i < 0 {
				item.Amounts = append(item.Amounts, Amount{in.Quantity, in.Unit})
			} else {
				item.Amounts[i].Quantity += in.Quantity
			}
		}
	}
	out := make([]ShoppingItem, 0, len(items))
	for _, item := range items {
		out = append(out, *item)
	}
	slices.SortFunc(out, func(a, b ShoppingItem) int {
		return cmp.Or(strings.Compare(a.Category, b.Category), strings.Compare(a.Name, b.Name))
	})
	return out
}
