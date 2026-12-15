package search_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/frankandreas/family-inventory/backend/internal/db"
	"github.com/frankandreas/family-inventory/backend/internal/db/q"
	"github.com/frankandreas/family-inventory/backend/internal/search"
	"github.com/frankandreas/family-inventory/backend/internal/store"
)

func TestEndingSoonWindow(t *testing.T) {
	today := db.Date{Time: time.Date(2026, 10, 30, 0, 0, 0, 0, time.UTC)}
	var things []*store.Thing
	for _, c := range []struct {
		name     string
		days     int
		disposed bool
	}{
		{"day0", 0, false}, {"day60", 60, false}, {"day61", 61, false},
		{"yesterday", -1, false}, {"disposed", 5, true}, {"day10", 10, false},
	} {
		things = append(things, &store.Thing{Thing: q.Thing{
			Name:          c.name,
			WarrantyUntil: db.NullDate{V: db.Date{Time: today.AddDate(0, 0, c.days)}, Valid: true},
			DisposedOn:    db.NullDate{V: today, Valid: c.disposed},
		}})
	}
	things = append(things, &store.Thing{Thing: q.Thing{Name: "none"}})
	var got []string
	for _, th := range search.EndingSoon(things, today) {
		got = append(got, th.Name)
	}
	if want := []string{"day0", "day10", "day60"}; !slices.Equal(got, want) {
		t.Errorf("ending soon: %v, want %v", got, want)
	}
}

func TestFoldAsPython(t *testing.T) {
	for in, want := range map[string]string{
		"Straße":      "strasse",
		"Äpfel":       "apfel",
		"ﬁlter":       "filter",
		"KÜHLschrank": "kuhlschrank",
		"Café ²":     "cafe 2",
		"":            "",
		// Go puts U+034F between more than 30 marks in a row
		"a" + strings.Repeat("\u0301", 31) + "b": "ab",
	} {
		if got := search.Fold(in); got != want {
			t.Errorf("Fold(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMatchesAnEmptyQuery(t *testing.T) {
	for _, query := range []string{"", " \t"} {
		if !search.Matches(&store.Thing{Thing: q.Thing{Name: "Velo"}}, query) {
			t.Errorf("%q doesn't match", query)
		}
	}
}
