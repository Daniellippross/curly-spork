package kitchen

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// InputError is a mistake in something the user typed. The message is written
// for them.
type InputError string

func (e InputError) Error() string { return string(e) }

const (
	// MaxNameLength is the longest ingredient name, in characters.
	MaxNameLength = 100
	maxLineLength = 300
)

// CheckName returns an InputError if the text cannot be an ingredient name.
func CheckName(name string) error {
	if Key(name) == "" {
		return InputError("an ingredient needs a name")
	}
	if utf8.RuneCountInString(name) > MaxNameLength {
		return InputError(fmt.Sprintf("“%s…” is too long for an ingredient name", string([]rune(name)[:30])))
	}
	return nil
}

// Line is one line of a recipe's ingredient list. Text is what the author
// wrote; the rest is what the app understood, used for matching and shopping.
type Line struct {
	Text     string
	Name     string
	Quantity float64 // 0 if the line does not say
	Unit     string  // one of the values in units, or empty
	Optional bool
}

var units = map[string]string{}

func init() {
	for unit, spellings := range map[string]string{
		"g": "g gram grams gr", "kg": "kg kilo kilos kilogram kilograms",
		"ml": "ml milliliter milliliters millilitre millilitres", "l": "l liter liters litre litres",
		"tsp": "tsp tsps teaspoon teaspoons", "tbsp": "tbsp tbsps tbs tablespoon tablespoons",
		"cup": "cup cups", "oz": "oz ounce ounces", "lb": "lb lbs pound pounds",
		"pint": "pint pints", "quart": "quart quarts",
		"clove": "clove cloves", "can": "can cans tin tins", "jar": "jar jars",
		"packet": "packet packets pack packs package packages pkg",
		"slice":  "slice slices", "piece": "piece pieces", "stick": "stick sticks",
		"stalk": "stalk stalks", "sprig": "sprig sprigs", "bunch": "bunch bunches",
		"leaf": "leaf leaves", "handful": "handful handfuls", "pinch": "pinch pinches",
		"dash": "dash dashes",
	} {
		for _, s := range strings.Fields(spellings) {
			units[s] = unit
		}
	}
}

const number = `(?:\d+\s+\d+/\d+|\d+/\d+|\d+(?:[.,]\d+)?)`

var (
	bullet      = regexp.MustCompile(`^(?:[-–—•*·▢□]\s*)+`)
	brackets    = regexp.MustCompile(`\([^()]*\)|\[[^\[\]]*\]`)
	optionally  = regexp.MustCompile(`(?i)\boptional(?:ly)?\b:?`)
	leading     = regexp.MustCompile(`^(` + number + `)(?:\s*(?:-|–|—|\bto\b)\s*(` + number + `))?`)
	packageSize = regexp.MustCompile(`(?i)^(?:x\s*)?\d+(?:[.,]\d+)?[\s-]*(?:g|kg|ml|l|oz|ounces?|grams?)\b\.?\s*`)
	times       = regexp.MustCompile(`(?i)^x\s+`)
	firstWord   = regexp.MustCompile(`^(\pL+)\.?(?:\s+|$)`)
	article     = regexp.MustCompile(`(?i)^an?\s+`)
	of          = regexp.MustCompile(`(?i)^of\s+`)
	afterName   = regexp.MustCompile(`(?i)(?:,|;|:|\s+[-–—]\s+|\s+(?:to taste|to serve|to garnish|as needed|for (?:\w+ing|garnish)|plus (?:more|extra|\d))\b).*$`)

	fractions = strings.NewReplacer("½", " 1/2", "⅓", " 1/3", "⅔", " 2/3", "¼", " 1/4", "¾", " 3/4", "⅛", " 1/8", "⁄", "/")
)

// ParseLine reads a line such as "2 cloves garlic, crushed" or "parsley
// (optional)". It returns an InputError if the line names no ingredient.
func ParseLine(text string) (Line, error) {
	text = bullet.ReplaceAllString(strings.Join(strings.Fields(text), " "), "")
	if utf8.RuneCountInString(text) > maxLineLength {
		return Line{}, InputError(fmt.Sprintf("an ingredient line is too long: “%s…”", string([]rune(text)[:30])))
	}
	if strings.HasSuffix(text, ":") {
		return Line{}, InputError(fmt.Sprintf("“%s” looks like a heading. List only ingredients, one per line", text))
	}
	line := Line{Text: text, Optional: optionally.MatchString(text)}

	rest := brackets.ReplaceAllString(fractions.Replace(text), " ")
	rest = strings.TrimSpace(optionally.ReplaceAllString(rest, " "))

	counted := false
	if m := leading.FindStringSubmatch(rest); m != nil && !strings.HasPrefix(rest[len(m[0]):], "-") {
		counted = true
		line.Quantity = parseNumber(m[1])
		if m[2] != "" { // of "2 to 3", plan for the larger
			line.Quantity = max(line.Quantity, parseNumber(m[2]))
		}
		rest = strings.TrimSpace(rest[len(m[0]):])
		// "2 x 400g cans" and "1 14-oz can" count cans.
		if after := packageSize.ReplaceAllString(rest, ""); after != "" {
			rest = after
		}
		rest = times.ReplaceAllString(rest, "")
	}
	line.Unit, rest = cutUnit(rest, counted)
	if line.Unit != "" && !counted { // "a pinch of salt"
		line.Quantity = 1
	}

	name := afterName.ReplaceAllString(rest, "")
	line.Name = strings.ToLower(strings.Trim(strings.Join(strings.Fields(name), " "), " .,;-"))
	if err := CheckName(line.Name); err != nil {
		if Key(line.Name) == "" {
			return Line{}, InputError(fmt.Sprintf("“%s” does not say which ingredient it is", text))
		}
		return Line{}, err
	}
	return line, nil
}

// cutUnit takes a unit off the front. Without a number in front of it, a word
// is a unit only in phrases like "a handful of" and "pinch of".
func cutUnit(s string, counted bool) (unit, rest string) {
	after := s
	if !counted {
		after = article.ReplaceAllString(s, "")
	}
	for range 2 {
		m := firstWord.FindStringSubmatch(after)
		if m == nil {
			break
		}
		word := strings.ToLower(m[1])
		after = after[len(m[0]):]
		if u, ok := units[word]; ok {
			name := of.ReplaceAllString(after, "")
			if (name == "" && u == "clove") || (!counted && name == after) {
				break // "2 cloves" and "leaf lettuce" name the ingredient itself
			}
			return u, name
		}
		if !descriptions[word] { // allow for "1 small bunch"
			break
		}
	}
	return "", s
}

func parseNumber(s string) float64 {
	total := 0.0
	for _, part := range strings.Fields(s) {
		top, bottom, isFraction := strings.Cut(part, "/")
		if !isFraction {
			total += parseDecimal(part)
		} else if d := parseDecimal(bottom); d != 0 {
			total += parseDecimal(top) / d
		}
	}
	return total
}

// parseDecimal reads "1,000" as a thousand and "1,5" as one and a half.
func parseDecimal(s string) float64 {
	if _, decimals, ok := strings.Cut(s, ","); ok && len(decimals) == 3 {
		s = strings.Replace(s, ",", "", 1)
	}
	f, err := strconv.ParseFloat(strings.Replace(s, ",", ".", 1), 64)
	if err != nil {
		return 0
	}
	return f
}

// descriptions are words that say how an ingredient is cut or chosen, not what
// it is. Words that change what you would buy, such as "dried", are left out.
var descriptions = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`
		fresh freshly large medium small big heaped heaping level ripe
		chopped finely roughly coarsely thinly thickly diced minced sliced cubed halved
		grated shredded crushed peeled pitted trimmed washed rinsed drained
		boneless skinless lean organic raw cooked uncooked
		softened melted cold warm hot boiling whole good quality`) {
		descriptions[w] = true
	}
}

// LookupKeys returns the keys to try when looking for a known ingredient, best
// first: the name itself, then the name without descriptions, so that "large
// boneless chicken thighs" is found as "chicken thighs".
func LookupKeys(name string) []string {
	key := Key(name)
	var plain []string
	for _, w := range strings.Fields(key) {
		if !descriptions[w] {
			plain = append(plain, w)
		}
	}
	if short := strings.Join(plain, " "); short != "" && short != key {
		return []string{key, short}
	}
	return []string{key}
}
