package kitchen

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestParseLine(t *testing.T) {
	for text, want := range map[string]Line{
		"200 g spaghetti":                        {Name: "spaghetti", Quantity: 200, Unit: "g"},
		"200g Spaghetti, broken in half":         {Name: "spaghetti", Quantity: 200, Unit: "g"},
		"3 eggs":                                 {Name: "eggs", Quantity: 3},
		"3 large eggs":                           {Name: "large eggs", Quantity: 3},
		"2 cloves of garlic, crushed":            {Name: "garlic", Quantity: 2, Unit: "clove"},
		"2 large cloves garlic":                  {Name: "garlic", Quantity: 2, Unit: "clove"},
		"1/2 tsp. salt":                          {Name: "salt", Quantity: 0.5, Unit: "tsp"},
		"1 1/2 cups milk":                        {Name: "milk", Quantity: 1.5, Unit: "cup"},
		"1½ cups milk":                           {Name: "milk", Quantity: 1.5, Unit: "cup"},
		"½ onion":                                {Name: "onion", Quantity: 0.5},
		"1,5 l stock":                            {Name: "stock", Quantity: 1.5, Unit: "l"},
		"1,000 ml stock":                         {Name: "stock", Quantity: 1000, Unit: "ml"},
		"2-3 Tablespoons olive oil":              {Name: "olive oil", Quantity: 3, Unit: "tbsp"},
		"2 to 3 tomatoes":                        {Name: "tomatoes", Quantity: 3},
		"1 (14 oz) can crushed tomatoes":         {Name: "crushed tomatoes", Quantity: 1, Unit: "can"},
		"1 14-oz can crushed tomatoes":           {Name: "crushed tomatoes", Quantity: 1, Unit: "can"},
		"2 x 400g tins chopped tomatoes":         {Name: "chopped tomatoes", Quantity: 2, Unit: "can"},
		"salt":                                   {Name: "salt"},
		"Salt to taste":                          {Name: "salt"},
		"a pinch of salt":                        {Name: "salt", Quantity: 1, Unit: "pinch"},
		"handful of basil":                       {Name: "basil", Quantity: 1, Unit: "handful"},
		"parsley (optional)":                     {Name: "parsley", Optional: true},
		"Optional: 1 tsp chili flakes":           {Name: "chili flakes", Optional: true, Quantity: 1, Unit: "tsp"},
		"parmesan, to serve, optional":           {Name: "parmesan", Optional: true},
		"2 bay leaves":                           {Name: "bay leaves", Quantity: 2},
		"5 cloves":                               {Name: "cloves", Quantity: 5},
		"leaf lettuce":                           {Name: "leaf lettuce"},
		"5-spice powder":                         {Name: "5-spice powder"},
		"butter - softened":                      {Name: "butter", Quantity: 0},
		"olive oil for frying":                   {Name: "olive oil"},
		"2 tbsp olive oil plus more for the pan": {Name: "olive oil", Quantity: 2, Unit: "tbsp"},
		"1/0 onion":                              {Name: "onion"},
		"1 tortilla":                             {Name: "tortilla", Quantity: 1},
		"3 tomatoes":                             {Name: "tomatoes", Quantity: 3},
	} {
		want.Text = text
		if got, err := ParseLine(text); err != nil || got != want {
			t.Errorf("ParseLine(%q) =\n  %+v, %v, want\n  %+v", text, got, err, want)
		}
	}
	if got, err := ParseLine("  -   2   eggs "); err != nil || got.Text != "2 eggs" {
		t.Errorf("bullets and spaces were kept: %+v, %v", got, err)
	}
}

func TestParseLineExplainsMistakes(t *testing.T) {
	for text, want := range map[string]string{
		"For the sauce:":         "heading",
		"200 g":                  "which ingredient",
		"2":                      "which ingredient",
		"(optional)":             "which ingredient",
		"!!":                     "which ingredient",
		strings.Repeat("x", 101): "too long",
		strings.Repeat("x", 301): "too long",
	} {
		_, err := ParseLine(text)
		var input InputError
		if !errors.As(err, &input) || !strings.Contains(err.Error(), want) {
			t.Errorf("ParseLine(%q) = %v, want an InputError containing %q", text, err, want)
		}
	}
}

func TestLookupKeys(t *testing.T) {
	for name, want := range map[string][]string{
		"Eggs":                            {"egg"},
		"large eggs":                      {"large egg", "egg"},
		"boneless skinless chicken thigh": {"boneless skinless chicken thigh", "chicken thigh"},
		"almond milk":                     {"almond milk"},
		"dried basil":                     {"dried basil"},
		"fresh":                           {"fresh"},
	} {
		if got := LookupKeys(name); !reflect.DeepEqual(got, want) {
			t.Errorf("LookupKeys(%q) = %q, want %q", name, got, want)
		}
	}
}
