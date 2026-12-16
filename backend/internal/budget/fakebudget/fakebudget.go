// Package fakebudget is a stand-in for the family budget in the tests: a transport for budget.Client, answering as the
// budget's inventory endpoints do. Invented bookings only: the repository is public.
package fakebudget

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
)

// Entry is a booking or an investment, as the budget's JSON has it.
type Entry = map[string]any

// File is a receipt of the budget.
type File struct {
	Data        []byte
	ContentType string
}

// Call is a request the budget got.
type Call struct {
	URL     string
	Headers map[string]string
}

// Budget holds what the budget knows, by id.
type Budget struct {
	Base         string // its BUDGET_URL
	Transactions map[string]Entry
	Assets       map[string]Entry
	Files        map[string]File
	// AllowedTokens: an id listed here is only for those tokens (403 for the others); the rest is open to every token
	AllowedTokens map[string][]string

	mu    sync.Mutex
	calls []Call
}

// New is an empty budget.
func New() *Budget {
	return &Budget{
		Base: "http://budget.test", Transactions: map[string]Entry{}, Assets: map[string]Entry{},
		Files: map[string]File{}, AllowedTokens: map[string][]string{},
	}
}

// Calls is what was asked since the start or the last ForgetCalls.
func (b *Budget) Calls() []Call {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.calls)
}

// ForgetCalls empties Calls.
func (b *Budget) ForgetCalls() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls = nil
}

// Transport is the budget's answer to a request (a budget.Transport).
func (b *Budget) Transport(_ context.Context, url string, headers map[string]string) (int, []byte, string, error) {
	b.mu.Lock()
	b.calls = append(b.calls, Call{url, headers})
	b.mu.Unlock()
	// The budget's auth refuses anything that came through the tunnel
	if _, ok := headers["Cf-Connecting-Ip"]; ok {
		return http.StatusUnauthorized, nil, "", nil
	}
	scheme, token, _ := strings.Cut(headers["Authorization"], " ")
	if scheme != "Bearer" || token == "" {
		return http.StatusUnauthorized, nil, "", nil
	}
	path := strings.TrimPrefix(url, b.Base+"/api/v1/")
	slash := strings.LastIndex(path, "/")
	kind, id := path[:max(slash, 0)], path[slash+1:]
	if allowed, ok := b.AllowedTokens[id]; ok && !slices.Contains(allowed, token) {
		return http.StatusForbidden, nil, "", nil
	}
	var entry Entry
	switch kind {
	case "inventory/transactions":
		entry = b.Transactions[id]
	case "inventory/assets":
		entry = b.Assets[id]
	case "attachments":
		if file, ok := b.Files[id]; ok {
			return http.StatusOK, file.Data, file.ContentType, nil
		}
	}
	if entry == nil {
		return http.StatusNotFound, nil, "", nil
	}
	body, err := json.Marshal(entry)
	return http.StatusOK, body, "application/json", err
}
