package pytext_test

import (
	"slices"
	"testing"

	"github.com/frankandreas/family-inventory/backend/internal/pytext"
)

// Python's str.split() splits at every run of whitespace, including no-break spaces and the separators
// U+001C..U+001F that Go's unicode.IsSpace does not know, and drops the empty pieces.
func TestSplitAsPython(t *testing.T) {
	for _, c := range []struct {
		in   string
		want []string
	}{
		{" a\tb\u00a0c\x1fd ", []string{"a", "b", "c", "d"}},
		{"", []string{}},
		{" \n\t ", []string{}},
		{"Kaffee  maschine", []string{"Kaffee", "maschine"}},
		{"one", []string{"one"}},
	} {
		if got := pytext.Split(c.in); !slices.Equal(got, c.want) || got == nil {
			t.Errorf("Split(%q) = %#v, want %#v", c.in, got, c.want)
		}
	}
}

func TestStripCasefoldLenCutAsPython(t *testing.T) {
	if got := pytext.Strip("\x1f\u00a0 Lena \x1c\n"); got != "Lena" {
		t.Errorf("Strip = %q", got)
	}
	if got := pytext.Casefold("Straße"); got != "strasse" {
		t.Errorf("Casefold = %q", got)
	}
	if got := pytext.Len("Grüße"); got != 5 {
		t.Errorf("Len = %d", got)
	}
	if got := pytext.Cut("Grüße", 3); got != "Grü" {
		t.Errorf("Cut = %q", got)
	}
	if got := pytext.Cut("ab", 5); got != "ab" {
		t.Errorf("Cut beyond the end = %q", got)
	}
}
