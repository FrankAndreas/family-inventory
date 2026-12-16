// Package search finds things: the words of a search and the warranties that end soon. Plain functions over loaded
// things; the routes start from store.Visible, so nothing hidden gets here.
package search

import (
	"slices"
	"strings"

	"golang.org/x/text/unicode/norm"

	"github.com/frankandreas/family-inventory/backend/internal/db"
	"github.com/frankandreas/family-inventory/backend/internal/pytext"
	"github.com/frankandreas/family-inventory/backend/internal/store"
)

const endingSoonDays = 60

// Fold is the accent- and case-insensitive form: "KÜHLschrank" and "kuhlschrank" are the same.
func Fold(s string) string {
	decomposed := norm.NFKD.String(s)
	return pytext.Casefold(strings.Map(func(r rune) rune {
		// An accent or another combining mark, or the joiner (U+034F) Go's norm puts between more than 30 of them, which
		// is no mark of the text
		if r == '\u034f' || norm.NFKD.PropertiesString(string(r)).CCC() != 0 {
			return -1
		}
		return r
	}, decomposed))
}

// Matches: every word of the query occurs somewhere in the thing's texts (an empty query matches everything).
func Matches(t *store.Thing, query string) bool {
	text := haystack(t)
	for _, word := range pytext.Split(Fold(query)) {
		if !strings.Contains(text, word) {
			return false
		}
	}
	return true
}

func haystack(t *store.Thing) string {
	parts := []string{t.Name, t.Manufacturer.String, t.Model.String, t.Location.String, t.Notes.String}
	for _, f := range t.Fields {
		parts = append(parts, f.Value)
	}
	return Fold(strings.Join(parts, " "))
}

// EndingSoon: not disposed, the warranty ends today or within 60 days; the soonest first.
func EndingSoon(ts []*store.Thing, today db.Date) []*store.Thing {
	last := today.AddDate(0, 0, endingSoonDays)
	var soon []*store.Thing
	for _, t := range ts {
		if !t.DisposedOn.Valid && WarrantyRunning(t, today) && !t.WarrantyUntil.V.After(last) {
			soon = append(soon, t)
		}
	}
	slices.SortStableFunc(soon, func(a, b *store.Thing) int {
		return a.WarrantyUntil.V.Compare(b.WarrantyUntil.V.Time)
	})
	return soon
}

// WarrantyRunning: the warranty's last day is today or later.
func WarrantyRunning(t *store.Thing, today db.Date) bool {
	return t.WarrantyUntil.Valid && !t.WarrantyUntil.V.Before(today.Time)
}
