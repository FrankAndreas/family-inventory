package people

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/frankandreas/family-hub/go/hub"

	"github.com/frankandreas/family-inventory/backend/internal/db"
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
	p.WaitForRunning(t.Context(), 5*time.Second)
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

const lenasPeople = `[{"id": 1, "name": "Lena", "role": "CHILD"}]`

// slowHub is a hub that takes d for its answer.
func slowHub(d time.Duration, status int, body string) *hub.Client {
	return &hub.Client{Transport: func(string, map[string]string) (int, []byte, error) {
		time.Sleep(d)
		return status, []byte(body), nil
	}}
}

// The hub's answer and the work in the database have a time limit each: people who arrive late are still stored.
func TestAHubThatAnswersLateLeavesTimeForTheDatabase(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		conn, err := db.Open("sqlite:///:memory:")
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		if err := db.Setup(conn); err != nil {
			t.Fatal(err)
		}
		p := New(conn, slowHub(hub.TimeoutSeconds*time.Second, 200, lenasPeople), nil)
		if applied, err := p.RefreshNow(t.Context(), hub.Login{Token: "tok-Lena"}); !applied || err != nil {
			t.Fatalf("RefreshNow = %v, %v", applied, err)
		}
	})
}

// Waiting for another refresh ends when the request does or the time is up; the other refresh runs on.
func TestRefreshNowDoesNotWaitForEver(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		login := hub.Login{Token: "tok-Lena"}
		p := New(nil, slowHub(time.Minute, 403, ""), nil)
		p.RefreshSoon(login)

		started := time.Now()
		ctx, hangUp := context.WithTimeout(t.Context(), time.Second)
		defer hangUp()
		if _, err := p.RefreshNow(ctx, login); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("after the request's end: %v", err)
		}
		p.WaitForRunning(ctx, time.Hour)
		if took := time.Since(started); took != time.Second {
			t.Errorf("waited %v, want 1s", took)
		}
		if _, err := p.RefreshNow(t.Context(), login); !errors.Is(err, hub.ErrUnavailable) {
			t.Errorf("after the time is up: %v", err)
		}
		p.WaitForRunning(t.Context(), time.Hour)
		if took := time.Since(started); took != time.Minute {
			t.Errorf("the other refresh ended after %v, want 1m", took)
		}
	})
}
