package api_test

import (
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/frankandreas/family-inventory/backend/internal/apitest"
)

var paramRe = regexp.MustCompile(`\{[^}]+\}`)

// Every route of the API is behind the login (and a cookie login's change header) except GET /api/config, which the
// pages read before anyone is logged in. The test goes through the routes the OpenAPI document lists, so a route
// that a later task registers without the login fails here, whatever it does: nothing is listed by hand.
func TestEveryApiRouteIsBehindTheLogin(t *testing.T) {
	w := apitest.New(t)
	var doc struct {
		Paths map[string]map[string]any `json:"paths"`
	}
	w.Get("/openapi.json").Decode(&doc)

	checked := 0
	for path, operations := range doc.Paths {
		if !strings.HasPrefix(path, "/api/") {
			continue
		}
		for method := range operations {
			method = strings.ToUpper(method)
			if method == http.MethodGet && path == "/api/config" {
				continue
			}
			url := paramRe.ReplaceAllString(path, "x")
			checked++
			if r := w.Do(method, url, nil); r.Status != http.StatusUnauthorized || r.Detail() != "not_logged_in" {
				t.Errorf("%s %s without a login: %d %s, want 401 not_logged_in", method, path, r.Status, r.Body)
			}
			if method != http.MethodGet && method != http.MethodHead {
				if r := w.Do(method, url, nil, apitest.Cookie(apitest.Admin, false)); r.Status != http.StatusForbidden || r.Detail() != "csrf" {
					t.Errorf("%s %s with the cookie and no header: %d %s, want 403 csrf", method, path, r.Status, r.Body)
				}
			}
		}
	}
	// The routes there are so far: 2 of the users, 7 of the things (a walk that finds none would pass for nothing)
	if checked < 9 {
		t.Fatalf("only %d operations found in the document", checked)
	}
}
