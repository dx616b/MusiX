package search

import (
	"strings"
	"unicode"
)

var foldAccents = strings.NewReplacer(
	"à", "a", "á", "a", "â", "a", "ã", "a", "ä", "a", "å", "a", "ā", "a",
	"è", "e", "é", "e", "ê", "e", "ë", "e", "ē", "e",
	"ì", "i", "í", "i", "î", "i", "ï", "i", "ī", "i",
	"ò", "o", "ó", "o", "ô", "o", "õ", "o", "ö", "o", "ø", "o", "ō", "o",
	"ù", "u", "ú", "u", "û", "u", "ü", "u", "ū", "u",
	"ñ", "n", "ń", "n", "ç", "c", "č", "c", "ć", "c", "š", "s", "ś", "s", "ž", "z", "ź", "z",
	"ý", "y", "ÿ", "y", "ł", "l", "đ", "d", "ß", "ss", "æ", "ae", "œ", "oe",
)

var stopWords = map[string]struct{}{
	"the": {}, "a": {}, "an": {}, "and": {}, "of": {}, "feat": {}, "ft": {}, "vs": {}, "with": {},
}

// tokenize lowercases, folds accents and splits on anything that is not a letter or digit.
func tokenize(s string) []string {
	s = foldAccents.Replace(strings.ToLower(s))
	return strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

func queryTokens(q string) []string {
	var out []string
	for _, t := range tokenize(q) {
		if _, stop := stopWords[t]; stop {
			continue
		}
		out = append(out, t)
	}
	if len(out) == 0 {
		return tokenize(q)
	}
	return out
}

func compact(tokens []string) string { return strings.Join(tokens, "") }

// titleMatcher reports whether a title contains every meaningful word of the query.
// A query word matches a title word it prefixes ("radiohe" -> "radiohead"), or, for words of four
// or more letters, appears inside the title with separators removed ("neogeo" -> "Neo-Geo").
type titleMatcher struct {
	tokens []string
}

func newTitleMatcher(query string) titleMatcher {
	return titleMatcher{tokens: queryTokens(query)}
}

func (m titleMatcher) Matches(title string) bool {
	if len(m.tokens) == 0 {
		return true
	}
	words := tokenize(title)
	joined := ""
	for _, qt := range m.tokens {
		if wordPrefix(words, qt) {
			continue
		}
		if len(qt) >= 4 {
			if joined == "" {
				joined = compact(words)
			}
			if strings.Contains(joined, qt) {
				continue
			}
		}
		return false
	}
	return true
}

func wordPrefix(words []string, qt string) bool {
	for _, w := range words {
		if strings.HasPrefix(w, qt) {
			return true
		}
	}
	return false
}
