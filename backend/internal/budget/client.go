// Package budget reads the family budget (FrankAndreas/family-budget-dashboard): a booking, an investment and a receipt
// file, with the viewer's own hub token, so the budget decides what that person may see. Home only: the budget refuses
// anything that carries Cf-Connecting-Ip, so callers never ask for a request from outside.
package budget

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/frankandreas/family-inventory/backend/internal/config"
)

const (
	answerWithin = 5 * time.Second
	fileWithin   = 60 * time.Second
	// maxAnswer is the most that is read of an answer (the budget's own limit for a file is 10 MB).
	maxAnswer = 25 * 1024 * 1024
)

// ErrUnavailable: the budget doesn't answer, or not as it should (down, too slow, 5xx, a redirect, unreadable): the
// person can try again later. Its text says only the kind of failure, never the login or what the budget answered.
var ErrUnavailable = errors.New("budget unavailable")

// Refused: the budget said no: 404 (not there, or not for this person), 403 (a child), 401 (our login wasn't accepted).
type Refused struct{ Status int }

func (r Refused) Error() string { return "the budget refused with " + strconv.Itoa(r.Status) }

// ID is an id of the budget, which may send it as text or as a number. Empty: none.
type ID string

// UnmarshalJSON implements json.Unmarshaler.
func (id *ID) UnmarshalJSON(raw []byte) error {
	var value any
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return err
	}
	switch value := value.(type) {
	case nil:
		*id = ""
	case string:
		*id = ID(value)
	case json.Number:
		*id = ID(value)
	default:
		return errors.New("not an id")
	}
	return nil
}

// Transaction is a booking.
type Transaction struct {
	ID          ID        `json:"id"`
	Date        string    `json:"date"`
	Text        string    `json:"text"`
	AmountCents *int64    `json:"amount_cents"`
	MemberHubID *int64    `json:"member_hub_id"`
	AssetID     ID        `json:"asset_id"` // the investment it bought
	Items       []Item    `json:"items"`
	Attachments []Receipt `json:"attachments"`
}

// Item is a line of a booking.
type Item struct {
	ID          ID     `json:"id"`
	Name        string `json:"name"`
	AmountCents int64  `json:"amount_cents"`
	PersonHubID *int64 `json:"person_hub_id"`
}

// Receipt is a file of a booking; Attachment reads its content.
type Receipt struct {
	ID          ID     `json:"id"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
}

// Asset is an investment.
type Asset struct {
	ID                    ID     `json:"id"`
	Name                  string `json:"name"`
	PriceCents            *int64 `json:"price_cents"`
	PurchaseDate          string `json:"purchase_date"`
	OwnerHubID            *int64 `json:"owner_hub_id"`
	Common                bool   `json:"common"` // the Household's
	PurchaseTransactionID ID     `json:"purchase_transaction_id"`
}

// Transport is how a request reaches the budget. A failure of the network is an error. Tests put fakebudget in its place.
type Transport func(ctx context.Context, url string, headers map[string]string) (
	status int, body []byte, contentType string, err error)

// Client is the budget as the inventory asks it. Settings are read when used: BUDGET_URL (how the backend reaches the
// budget) and BUDGET_PUBLIC_URL (the browser's address of it). Empty: the connection is off. The zero Client works.
//
// Its methods return Refused, ErrUnavailable, or the context's error when that has ended.
type Client struct {
	// Transport replaces the HTTP request to the budget (nil: HTTP within the two times below).
	Transport Transport
	// AnswerWithin is how long the budget may take until its answer begins (zero: 5 s), FileWithin how long the rest of it
	// may take from then on (zero: 60 s): a big receipt on a slow line is no budget that is down.
	AnswerWithin, FileWithin time.Duration
}

// Configured says whether the connection is on. It needs both addresses: without the public one a link would be relative.
func (c *Client) Configured() bool {
	return config.Env("BUDGET_URL", "") != "" && c.PublicURL() != ""
}

// PublicURL is the browser's address of the budget, without a slash at the end.
func (c *Client) PublicURL() string {
	return strings.TrimRight(config.Env("BUDGET_PUBLIC_URL", ""), "/")
}

// Transaction is the booking of the id, as the person of the token may see it.
func (c *Client) Transaction(ctx context.Context, token, id string) (Transaction, error) {
	var t Transaction
	err := c.getJSON(ctx, token, "inventory/transactions/", id, &t)
	if err == nil && t.ID == "" {
		err = unavailable("answer without an id")
	}
	return t, err
}

// Asset is the investment of the id, as the person of the token may see it.
func (c *Client) Asset(ctx context.Context, token, id string) (Asset, error) {
	var a Asset
	err := c.getJSON(ctx, token, "inventory/assets/", id, &a)
	if err == nil && a.ID == "" {
		err = unavailable("answer without an id")
	}
	return a, err
}

// Attachment is the receipt file of the id.
func (c *Client) Attachment(ctx context.Context, token, id string) (body []byte, contentType string, err error) {
	return c.get(ctx, token, "attachments/", id)
}

func (c *Client) getJSON(ctx context.Context, token, path, id string, v any) error {
	body, _, err := c.get(ctx, token, path, id)
	if err != nil {
		return err
	}
	if json.Unmarshal(body, v) != nil {
		return unavailable("answer unreadable")
	}
	return nil
}

func (c *Client) get(ctx context.Context, token, path, id string) ([]byte, string, error) {
	// An id from the page stays one segment of the path: it can't reach another of the budget's endpoints
	if id == "" || id == "." || id == ".." {
		return nil, "", Refused{http.StatusNotFound}
	}
	transport := c.Transport
	if transport == nil {
		transport = c.http
	}
	address := strings.TrimRight(config.Env("BUDGET_URL", ""), "/") + "/api/v1/" + path + url.PathEscape(id)
	status, body, contentType, err := transport(ctx, address, map[string]string{"Authorization": "Bearer " + token})
	switch {
	case err != nil && ctx.Err() != nil:
		// Whoever asked has left: no fault of the budget
		return nil, "", ctx.Err()
	case errors.Is(err, ErrUnavailable):
		return nil, "", err
	case err != nil:
		return nil, "", unavailable("no answer")
	case status >= 500, status >= 300 && status < 400:
		// 3xx: a misconfigured address, not an answer of the budget
		return nil, "", unavailable("answered " + strconv.Itoa(status))
	case status != http.StatusOK:
		return nil, "", Refused{status}
	}
	return body, contentType, nil
}

func unavailable(kind string) error { return fmt.Errorf("%w: %s", ErrUnavailable, kind) }

// direct sends the person's login to the address asked and nowhere else: it follows no redirect and uses no proxy of the
// environment.
var direct = func() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &http.Client{
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}()

// http is the Transport of the app. The error of a request isn't passed on: it names the address with the id.
func (c *Client) http(ctx context.Context, address string, headers map[string]string) (int, []byte, string, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	tooLate := time.AfterFunc(orDefault(c.AnswerWithin, answerWithin), cancel)
	defer tooLate.Stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return 0, nil, "", unavailable("bad address")
	}
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	resp, err := direct.Do(req)
	if err != nil {
		return 0, nil, "", unavailable("no answer")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, nil, "", nil
	}
	tooLate.Reset(orDefault(c.FileWithin, fileWithin))
	// One byte more than the limit tells an answer that is too big from one that just fits
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	if err != nil {
		return 0, nil, "", unavailable("answer cut off")
	}
	if len(body) > maxAnswer {
		return 0, nil, "", unavailable("answer too big")
	}
	return resp.StatusCode, body, resp.Header.Get("Content-Type"), nil
}

func orDefault(d, def time.Duration) time.Duration {
	if d == 0 {
		return def
	}
	return d
}
