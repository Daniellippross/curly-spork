// Package kitchen holds the rules of the app: what counts as the same
// ingredient, how well a recipe fits the pantry, and what still needs buying.
// It knows nothing about HTTP or SQL.
package kitchen

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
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
	// Custom means the ingredient is not in the catalog, so it only matches
	// recipes that call it by the same name.
	Custom bool `json:"custom"`
	// RecipeCount is how many of the user's recipes use the ingredient.
	RecipeCount int `json:"recipeCount"`
}

// Draft is a recipe as someone writes it: ingredients and steps are lines of
// text. See ParseLine for what an ingredient line can say.
type Draft struct {
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Minutes     int      `json:"minutes"`  // 0 if not given
	Servings    int      `json:"servings"` // 0 if not given
	Ingredients []string `json:"ingredients"`
	Steps       []string `json:"steps"`
}

var stepNumber = regexp.MustCompile(`^(?:(?i:step)\s*\d+\s*[.:)]?|\d+[.)]|[-–•*])\s+`)

// Clean tidies the draft, reads its ingredient lines and checks that the
// result is a usable recipe. If not, it returns an InputError.
func (d Draft) Clean() (Draft, []Line, error) {
	d.Title = strings.Join(strings.Fields(d.Title), " ")
	d.Description = strings.TrimSpace(d.Description)
	fail := func(message string) (Draft, []Line, error) { return Draft{}, nil, InputError(message) }
	switch {
	case d.Title == "":
		return fail("give the recipe a title")
	case utf8.RuneCountInString(d.Title) > 120:
		return fail("the title is too long: use at most 120 characters")
	case utf8.RuneCountInString(d.Description) > 1000:
		return fail("the description is too long: use at most 1000 characters")
	case d.Minutes < 0 || d.Minutes > 10080:
		return fail("the time must be between 0 minutes and a week")
	case d.Servings < 0 || d.Servings > 1000:
		return fail("the number of servings must be between 0 and 1000")
	case len(d.Ingredients) > 200 || len(d.Steps) > 200:
		return fail("a recipe can have at most 200 ingredients and 200 steps")
	}

	var lines []Line
	required := false
	for _, text := range d.Ingredients {
		if strings.TrimSpace(text) == "" {
			continue
		}
		line, err := ParseLine(text)
		if err != nil {
			return Draft{}, nil, err
		}
		lines = append(lines, line)
		required = required || !line.Optional
	}
	if !required {
		return fail("list at least one ingredient that is not optional")
	}
	d.Ingredients = nil
	for _, line := range lines {
		d.Ingredients = append(d.Ingredients, line.Text)
	}

	steps := []string{}
	for _, step := range d.Steps {
		step = strings.TrimSpace(stepNumber.ReplaceAllString(strings.TrimSpace(step), ""))
		if utf8.RuneCountInString(step) > 3000 {
			return fail("a step is too long: use at most 3000 characters, or split it")
		}
		if step != "" {
			steps = append(steps, step)
		}
	}
	d.Steps = steps
	return d, lines, nil
}

// RecipeIngredient is one line of a recipe's ingredient list, matched to an
// ingredient.
type RecipeIngredient struct {
	// Text is the line as written, for showing and editing.
	Text string `json:"text"`
	// Name is what the line calls the ingredient ("spaghetti"). Ingredient is
	// what it counts as ("pasta").
	Name         string  `json:"name"`
	Ingredient   string  `json:"ingredient"`
	IngredientID int64   `json:"ingredientId"`
	Category     string  `json:"category"`
	Quantity     float64 `json:"quantity"` // 0 if the line does not say
	Unit         string  `json:"unit"`
	Optional     bool    `json:"optional"`
	Custom       bool    `json:"custom"` // as in PantryItem
	InPantry     bool    `json:"inPantry"`
}

// Recipe is a full recipe, with each ingredient checked against the pantry.
type Recipe struct {
	ID          string             `json:"id"`
	Title       string             `json:"title"`
	Description string             `json:"description"`
	Minutes     int                `json:"minutes"`
	Servings    int                `json:"servings"`
	Own         bool               `json:"own"` // written by the user, who can change it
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
	seen := map[int64]bool{} // a recipe can use butter twice and still need one butter
	for _, in := range r.Ingredients {
		if in.Optional || seen[in.IngredientID] {
			continue
		}
		seen[in.IngredientID] = true
		if in.InPantry {
			s.Have = append(s.Have, in.Name)
		} else {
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
			text += " " + Key(in.Text) + " " + Key(in.Ingredient)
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
	IngredientID int64 `json:"ingredientId"`
	// Name is what the recipes call the ingredient, or what it counts as if
	// they do not agree.
	Name     string `json:"name"`
	Category string `json:"category"`
	// Amounts has one entry per unit: amounts in different units are listed
	// side by side and never converted. It is empty if no recipe gives an
	// amount.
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
			if Key(item.Name) != Key(in.Name) {
				item.Name = in.Ingredient
			}
			if !slices.Contains(item.Recipes, r.Title) {
				item.Recipes = append(item.Recipes, r.Title)
			}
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
