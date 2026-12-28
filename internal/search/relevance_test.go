package search

import "testing"

func TestTitleMatcher(t *testing.T) {
	cases := []struct {
		query, title string
		want         bool
	}{
		{"NeoGeo", "NeoGeo - Greatest Hits [FLAC]", true},
		{"NeoGeo", "Neo-Geo Collection MP3", true},
		{"NeoGeo", "Some Random Compilation 2020 FLAC", false},
		{"radiohead ok computer", "Radiohead - OK Computer (1997) FLAC", true},
		{"radiohead ok computer", "Radiohead - Kid A FLAC", false},
		{"beyonce lemonade", "Beyoncé - Lemonade [FLAC]", true},
		{"the beatles abbey road", "Beatles - Abbey Road (2019 mix) FLAC", true},
		{"radiohe", "Radiohead - Discography", true},
		{"", "anything", true},
	}
	for _, c := range cases {
		if got := newTitleMatcher(c.query).Matches(c.title); got != c.want {
			t.Errorf("query %q title %q: got %v want %v", c.query, c.title, got, c.want)
		}
	}
}

func TestTitleMatcherTier(t *testing.T) {
	m := newTitleMatcher("radiohead ok computer")
	phrase := m.Tier("Radiohead - OK Computer (1997) FLAC")
	inOrder := m.Tier("Radiohead - Greatest Hits + OK Rarities Computer FLAC")
	anyOrder := m.Tier("Computer OK Radiohead FLAC")
	none := m.Tier("Radiohead - Kid A FLAC")
	if !(phrase > inOrder && inOrder > anyOrder && anyOrder > none && none == 0) {
		t.Fatalf("unexpected tiers phrase=%d inOrder=%d anyOrder=%d none=%d", phrase, inOrder, anyOrder, none)
	}
}
