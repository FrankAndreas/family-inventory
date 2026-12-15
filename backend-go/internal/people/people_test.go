package people

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/frankandreas/family-hub/go/hub"
)

// name_key is name.strip().casefold() in Python: full case folding, so "Strauß" and "STRAUSS" are one name
func TestNameKeyIsPythonsCasefold(t *testing.T) {
	for name, want := range map[string]string{
		" Lena ":   "lena",
		"Strauß":   "strauss",
		"STRAUSS":  "strauss",
		"Ångström": "ångström",
	} {
		if got := nameKey(name); got != want {
			t.Errorf("nameKey(%q) = %q, want %q", name, got, want)
		}
	}
}

// safeBuffer is a log destination one goroutine writes and another reads.
type safeBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *safeBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *safeBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// A refresh beside the request that panics must not take the whole server down (a goroutine's panic would): it is
// logged at error level, without the login, and the next refresh works.
func TestAPanicInTheBackgroundRefreshIsLoggedAndSurvived(t *testing.T) {
	var logged safeBuffer
	var panicking atomic.Bool
	panicking.Store(true)
	client := &hub.Client{Transport: func(path string, headers map[string]string) (int, []byte, error) {
		if panicking.Load() {
			panic("boom for token tok-secret")
		}
		return 200, []byte(`[]`), nil
	}}
	p := New(nil, client, slog.New(slog.NewTextHandler(&logged, nil)))
	if !p.InBackground {
		t.Fatal("the routine refresh should run in the background by default")
	}
	p.RefreshSoon(hub.Login{Token: "tok-secret"})
	p.WaitForRunning(5 * time.Second)
	// WaitForRunning returns when the refresh is released; the log line follows it at once
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(logged.String(), "level=ERROR") && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	out := logged.String()
	if !strings.Contains(out, "level=ERROR") || !strings.Contains(out, "panic") {
		t.Fatalf("no error logged for the panic: %q", out)
	}
	if strings.Contains(out, "tok-secret") {
		t.Fatalf("the login is in the log: %q", out)
	}
	// Still serving: the refresh is released and can run again
	panicking.Store(false)
	if ran, err := p.Refresh(context.Background(), hub.Login{Token: "tok-secret"}, true); !ran || err != nil {
		t.Fatalf("Refresh after the panic = %v, %v", ran, err)
	}
}
