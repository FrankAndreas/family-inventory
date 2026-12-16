package api_test

// From outside (through the Cloudflare tunnel) the Cloudflare Access login counts, passed on to the family hub. Invented people.

import (
	"testing"

	"github.com/frankandreas/family-inventory/backend/internal/apitest"
)

func TestCloudflareLoginFromOutside(t *testing.T) {
	w := apitest.New(t)
	found := w.Get("/api/me", apitest.Outside(admin))
	wantStatus(t, found, 200)
	if got := found.JSON()["name"]; got != admin {
		t.Fatalf("name = %v", got)
	}
}

func TestAHubLoginCountsForNothingOutside(t *testing.T) {
	// A hub token or cookie arriving through the tunnel can only be a stolen home login
	w := apitest.New(t)
	wantStatus(t, w.Get("/api/me", apitest.OutsideIP.With(bearerOf(admin))), 401)
	wantStatus(t, w.Get("/api/me", apitest.OutsideIP.With(apitest.Cookie(admin, false))), 401)
}

func TestChangesFromOutsideNeedTheHeader(t *testing.T) {
	w := apitest.New(t)
	wantError(t, w.Do("POST", apitest.ChangeRoute, nil, apitest.Outside(admin)), 403, "csrf")
	wantStatus(t, w.Do("POST", apitest.ChangeRoute, nil, apitest.Outside(admin, apitest.CSRF)), 200)
}

func TestUnknownToTheHubFromOutside(t *testing.T) {
	// Cloudflare let the address in, but the hub knows no one with it (not confirmed there)
	w := apitest.New(t)
	wantError(t, w.Get("/api/me", apitest.Outside("Nobody")), 403, "no_access")
}

func TestMeSaysOutside(t *testing.T) {
	w := apitest.New(t)
	if got := w.Get("/api/me", apitest.Outside(admin)).JSON()["outside"]; got != true {
		t.Fatalf("outside = %v", got)
	}
	if got := w.Get("/api/me", w.Login(admin)).JSON()["outside"]; got != false {
		t.Fatalf("outside = %v", got)
	}
}
