package kitchen

import (
	"strings"
	"unicode"
)

var foldAccents = strings.NewReplacer(
	"à", "a", "á", "a", "â", "a", "ä", "a",
	"è", "e", "é", "e", "ê", "e", "ë", "e",
	"ì", "i", "í", "i", "î", "i", "ï", "i",
	"ò", "o", "ó", "o", "ô", "o", "ö", "o",
	"ù", "u", "ú", "u", "û", "u", "ü", "u",
	"ç", "c", "ñ", "n",
	"'", "", "’", "",
)

// Key reduces an ingredient name to the form used for matching, so that
// "Tomatoes", "tomato" and " TOMATO " are all the same ingredient. Keys are
// never shown to anyone: a word that is singularized oddly is harmless, because
// both sides of every comparison go through this function.
func Key(name string) string {
	words := strings.FieldsFunc(foldAccents.Replace(strings.ToLower(name)), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	for i, w := range words {
		words[i] = singular(w)
	}
	return strings.Join(words, " ")
}

func singular(w string) string {
	switch {
	case w == "leaves":
		return "leaf"
	case w == "loaves":
		return "loaf"
	case len(w) <= 3, strings.HasSuffix(w, "ss"), strings.HasSuffix(w, "us"):
		return w
	case strings.HasSuffix(w, "ies"):
		return w[:len(w)-3] + "y"
	case strings.HasSuffix(w, "oes"), strings.HasSuffix(w, "ches"),
		strings.HasSuffix(w, "shes"), strings.HasSuffix(w, "sses"),
		strings.HasSuffix(w, "xes"):
		return w[:len(w)-2]
	default:
		return strings.TrimSuffix(w, "s")
	}
}
