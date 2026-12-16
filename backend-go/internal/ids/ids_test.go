package ids

import (
	"errors"
	"testing"

	"github.com/danielgtaylor/huma/v2"
)

func TestParseTakesOnlyTheSpellingHandedOut(t *testing.T) {
	id := New()
	if got, err := Parse(id); err != nil || got != id {
		t.Fatalf("Parse(%s) = %s, %v", id, got, err)
	}
	upper := "0B9C3C1E-6D1A-4C55-9A43-6F1F2A3B4C5D"
	if got, err := Parse(upper); err != nil || got != "0b9c3c1e-6d1a-4c55-9a43-6f1f2a3b4c5d" {
		t.Errorf("upper case: %s, %v", got, err)
	}
	for _, bad := range []string{
		"", "not-a-uuid", "0b9c3c1e6d1a4c559a436f1f2a3b4c5d", "{0b9c3c1e-6d1a-4c55-9a43-6f1f2a3b4c5d}",
		"urn:uuid:0b9c3c1e-6d1a-4c55-9a43-6f1f2a3b4c5d", " 0b9c3c1e-6d1a-4c55-9a43-6f1f2a3b4c5d",
		// Version 1, and the wrong variant: Python's UUID(version=4) rewrites those bits, so the spelling differs
		"0b9c3c1e-6d1a-1c55-9a43-6f1f2a3b4c5d", "0b9c3c1e-6d1a-4c55-ca43-6f1f2a3b4c5d",
	} {
		_, err := Parse(bad)
		if err == nil {
			t.Errorf("%q was taken", bad)
		}
		// A plain error: ids knows no HTTP status, the caller decides what a bad id means
		var statusErr huma.StatusError
		if errors.As(err, &statusErr) {
			t.Errorf("%q: error carries a status: %v", bad, err)
		}
	}
}
