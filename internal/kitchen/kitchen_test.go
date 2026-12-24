package kitchen

import (
	"reflect"
	"testing"
)

func TestKeyTreatsVariantsAsTheSame(t *testing.T) {
	for _, group := range [][]string{
		{"tomato", "Tomatoes", "  TOMATO ", "tomatoes"},
		{"berry", "berries"},
		{"peach", "peaches"},
		{"radish", "radishes"},
		{"olive", "olives"},
		{"cheese", "cheeses"},
		{"bay leaf", "bay leaves"},
		{"all-purpose flour", "All purpose flour"},
		{"jalapeño", "jalapenos"},
		{"garlic clove", "garlic cloves"},
		{"egg", "Eggs"},
	} {
		for _, name := range group {
			if got, want := Key(name), Key(group[0]); got != want {
				t.Errorf("Key(%q) = %q, want %q like %q", name, got, want, group[0])
			}
		}
	}
	if Key("bell pepper") == Key("black pepper") {
		t.Error("different ingredients share a key")
	}
	if got := Key(" -- "); got != "" {
		t.Errorf("Key of punctuation = %q, want empty", got)
	}
}

func recipe(title string, ingredients ...RecipeIngredient) Recipe {
	return Recipe{ID: title, Title: title, Ingredients: ingredients}
}

func have(id int64, name string) RecipeIngredient {
	return RecipeIngredient{IngredientID: id, Name: name, Category: "c", InPantry: true}
}

func need(id int64, name string, quantity float64, unit string) RecipeIngredient {
	return RecipeIngredient{IngredientID: id, Name: name, Category: "c", Quantity: quantity, Unit: unit}
}

func optional(in RecipeIngredient) RecipeIngredient {
	in.Optional = true
	return in
}

func titles(summaries []Summary) []string {
	var out []string
	for _, s := range summaries {
		out = append(out, s.Title)
	}
	return out
}

func TestSuggestRanksByFitAndDropsNonMatches(t *testing.T) {
	recipes := []Recipe{
		recipe("no match", need(9, "saffron", 1, "")),
		recipe("only an optional match", need(9, "saffron", 1, ""), optional(have(1, "egg"))),
		recipe("one missing, one at home", have(1, "egg"), need(9, "saffron", 1, "")),
		recipe("one missing, two at home", have(1, "egg"), have(2, "salt"), need(9, "saffron", 1, "")),
		recipe("ready", have(1, "egg"), optional(need(9, "saffron", 1, ""))),
	}
	want := []string{"ready", "one missing, two at home", "one missing, one at home"}
	if got := titles(Suggest(recipes)); !reflect.DeepEqual(got, want) {
		t.Errorf("Suggest = %q, want %q", got, want)
	}
	if got := len(Rank(recipes)); got != len(recipes) {
		t.Errorf("Rank kept %d recipes, want all %d", got, len(recipes))
	}
}

func TestSearchMatchesTitleAndIngredients(t *testing.T) {
	recipes := []Recipe{
		recipe("Tomato Soup", have(1, "onion")),
		recipe("Omelette", have(2, "egg"), have(1, "onion")),
	}
	for query, want := range map[string]int{"": 2, "tomatoes": 1, "ONION": 2, "onion egg": 1, "leek": 0} {
		if got := len(Search(recipes, query)); got != want {
			t.Errorf("Search(%q) found %d recipes, want %d", query, got, want)
		}
	}
}

func TestShoppingListCombinesRecipes(t *testing.T) {
	got := ShoppingList([]Recipe{
		recipe("A", need(1, "onion", 1, ""), need(2, "stock", 500, "ml"), need(3, "salt", 0, ""), have(4, "egg")),
		recipe("B", need(1, "onion", 2, ""), need(2, "stock", 1, "can"), optional(need(5, "basil", 1, "handful"))),
	})
	want := []ShoppingItem{
		{IngredientID: 1, Name: "onion", Category: "c", Amounts: []Amount{{3, ""}}, Recipes: []string{"A", "B"}},
		{IngredientID: 3, Name: "salt", Category: "c", Amounts: []Amount{}, Recipes: []string{"A"}},
		{IngredientID: 2, Name: "stock", Category: "c", Amounts: []Amount{{500, "ml"}, {1, "can"}}, Recipes: []string{"A", "B"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ShoppingList =\n%+v\nwant\n%+v", got, want)
	}
}
