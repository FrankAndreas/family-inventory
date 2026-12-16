package budget_test

// The client that reads the budget. Invented bookings only.

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/frankandreas/family-inventory/backend/internal/budget"
	"github.com/frankandreas/family-inventory/backend/internal/budget/fakebudget"
)

const token = "tok-Admin"

// faked is a fake budget and the client that asks it, switched on.
func faked(t *testing.T) (*fakebudget.Budget, *budget.Client) {
	t.Helper()
	fake := fakebudget.New()
	t.Setenv("BUDGET_URL", fake.Base)
	t.Setenv("BUDGET_PUBLIC_URL", "http://budget.local.test")
	return fake, &budget.Client{Transport: fake.Transport}
}

// served is a client that asks a budget of the handler over HTTP.
func served(t *testing.T, handler http.HandlerFunc) *budget.Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	t.Setenv("BUDGET_URL", server.URL+"/")
	return &budget.Client{}
}

func wantRefused(t *testing.T, err error, status int) {
	t.Helper()
	var refused budget.Refused
	if !errors.As(err, &refused) || refused.Status != status {
		t.Errorf("got %v, want refused with %d", err, status)
	}
}

func wantUnavailable(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, budget.ErrUnavailable) {
		t.Errorf("got %v, want unavailable", err)
	}
}

func TestClientMapsErrors(t *testing.T) {
	fake, client := faked(t)
	ctx := t.Context()
	fake.Transactions["t1"] = fakebudget.Entry{"id": "t1"}
	fake.Assets["a1"] = fakebudget.Entry{"id": "a1"}
	fake.Files["f1"] = fakebudget.File{Data: []byte("%PDF"), ContentType: "application/pdf"}
	if !client.Configured() || client.PublicURL() != "http://budget.local.test" {
		t.Errorf("configured %v, public URL %q", client.Configured(), client.PublicURL())
	}
	if got, err := client.Transaction(ctx, token, "t1"); err != nil || !reflect.DeepEqual(got, budget.Transaction{ID: "t1"}) {
		t.Errorf("transaction: %+v, %v", got, err)
	}
	if got, err := client.Asset(ctx, token, "a1"); err != nil || got != (budget.Asset{ID: "a1"}) {
		t.Errorf("asset: %+v, %v", got, err)
	}
	if body, contentType, err := client.Attachment(ctx, token, "f1"); err != nil || string(body) != "%PDF" ||
		contentType != "application/pdf" {
		t.Errorf("attachment: %q %q, %v", body, contentType, err)
	}
	first := fake.Calls()[0]
	if first.URL != "http://budget.test/api/v1/inventory/transactions/t1" {
		t.Errorf("asked %s", first.URL)
	}
	if first.Headers["Authorization"] != "Bearer tok-Admin" {
		t.Errorf("asked with %v", first.Headers)
	}
	if _, ok := first.Headers["Cf-Connecting-Ip"]; ok {
		t.Error("asked as if from outside")
	}

	_, err := client.Transaction(ctx, token, "missing")
	wantRefused(t, err, 404)
	fake.AllowedTokens["a1"] = []string{"tok-Parent"}
	_, err = client.Asset(ctx, token, "a1")
	wantRefused(t, err, 403)

	client.Transport = func(context.Context, string, map[string]string) (int, []byte, string, error) {
		return 0, nil, "", errors.New("refused for " + token)
	}
	_, err = client.Transaction(ctx, token, "t1")
	wantUnavailable(t, err)
	if strings.Contains(err.Error(), token) {
		t.Errorf("the error holds the login: %v", err)
	}
	client.Transport = func(context.Context, string, map[string]string) (int, []byte, string, error) {
		return http.StatusBadGateway, nil, "", nil
	}
	_, err = client.Transaction(ctx, token, "t1")
	wantUnavailable(t, err)
}

func TestClientIsOffWithoutUrl(t *testing.T) {
	_, client := faked(t)
	t.Setenv("BUDGET_URL", "")
	if client.Configured() {
		t.Error("configured")
	}
}

// Both are needed (like the budget side): a link without a base would be a relative "/?booking=".
func TestClientIsOffWithoutPublicUrl(t *testing.T) {
	_, client := faked(t)
	t.Setenv("BUDGET_PUBLIC_URL", "")
	if client.Configured() {
		t.Error("configured")
	}
}

// A 3xx is an unavailable budget, and the token is not sent on to the redirect's target.
func TestClientDoesNotFollowRedirects(t *testing.T) {
	var seen []string
	client := served(t, func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.URL.Path+" "+r.Header.Get("Authorization"))
		w.Header().Set("Location", "/elsewhere")
		w.WriteHeader(http.StatusFound)
	})
	_, err := client.Transaction(t.Context(), token, "t1")
	wantUnavailable(t, err)
	if want := []string{"/api/v1/inventory/transactions/t1 Bearer tok-Admin"}; !slices.Equal(seen, want) {
		t.Errorf("asked %v, want %v", seen, want)
	}
}

func TestIdsStayOnePathSegment(t *testing.T) {
	fake, client := faked(t)
	ctx := t.Context()
	fake.Files["f1"] = fakebudget.File{Data: []byte("%PDF"), ContentType: "application/pdf"}
	_, err := client.Transaction(ctx, token, "../../attachments/f1")
	wantRefused(t, err, 404)
	if calls := fake.Calls(); calls[len(calls)-1].URL !=
		"http://budget.test/api/v1/inventory/transactions/..%2F..%2Fattachments%2Ff1" {
		t.Errorf("asked %s", calls[len(calls)-1].URL)
	}
	fake.ForgetCalls()
	for _, id := range []string{"", ".", ".."} {
		_, err := client.Asset(ctx, token, id)
		wantRefused(t, err, 404)
		_, err = client.Transaction(ctx, token, id)
		wantRefused(t, err, 404)
		_, _, err = client.Attachment(ctx, token, id)
		wantRefused(t, err, 404)
	}
	if calls := fake.Calls(); len(calls) != 0 {
		t.Errorf("asked %v", calls)
	}
}

// Over HTTP too the id arrives as one segment, whatever is in it.
func TestAnEscapedIdArrivesAsItWas(t *testing.T) {
	var got string
	client := served(t, func(w http.ResponseWriter, r *http.Request) {
		got = strings.TrimPrefix(r.RequestURI, "/api/v1/inventory/assets/")
		w.Write([]byte(`{"id": "a1"}`))
	})
	const id = `../a b?c=d#e%2F;&+ü`
	_, err := client.Asset(t.Context(), token, id)
	if plain, unescaped := url.PathUnescape(got); err != nil || unescaped != nil || plain != id || strings.ContainsAny(got, "/?#") {
		t.Errorf("arrived as %q, %v; want %q escaped", got, err, id)
	}
}

func TestIdsAreKeptAsText(t *testing.T) {
	client := served(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"id": 12345678901234567890, "asset_id": 7, "member_hub_id": 2, "amount_cents": null, "text": null,
			"items": [{"id": 3, "name": null}, {"id": "i4"}], "attachments": [{"id": 5}]}`))
	})
	got, err := client.Transaction(t.Context(), token, "t1")
	member := int64(2)
	want := budget.Transaction{
		ID: "12345678901234567890", AssetID: "7", MemberHubID: &member,
		Items: []budget.Item{{ID: "3"}, {ID: "i4"}}, Attachments: []budget.Receipt{{ID: "5"}},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v\nwant %+v", got, err, want)
	}
}

func TestAnUnreadableAnswerIsUnavailable(t *testing.T) {
	var body string
	client := served(t, func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte(body)) })
	for _, body = range []string{
		"", "<html>geheim</html>", "null", "[]", `"geheim"`, `{"id": "t1"`, "{}", `{"id": null}`, `{"id": ["geheim"]}`,
		`{"id": "t1", "purchase_date": {"geheim": 1}, "date": {"geheim": 1}}`,
	} {
		_, transaction := client.Transaction(t.Context(), token, "t1")
		_, asset := client.Asset(t.Context(), token, "t1")
		for _, err := range []error{transaction, asset} {
			wantUnavailable(t, err)
			if err != nil && strings.Contains(err.Error(), "geheim") {
				t.Errorf("%s: the error repeats it: %v", body, err)
			}
		}
	}
}

func TestASlowFileStillArrives(t *testing.T) {
	want := bytes.Repeat([]byte("%PDF-1.4"), 1000)
	client := served(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		for part := range slices.Chunk(want, len(want)/8) {
			w.Write(part)
			w.(http.Flusher).Flush()
			time.Sleep(50 * time.Millisecond)
		}
	})
	client.AnswerWithin, client.FileWithin = 100*time.Millisecond, 2*time.Second
	started := time.Now()
	body, contentType, err := client.Attachment(t.Context(), token, "f1")
	if err != nil || !bytes.Equal(body, want) || contentType != "application/pdf" {
		t.Errorf("%d bytes of %q, %v; want %d", len(body), contentType, err, len(want))
	}
	if took := time.Since(started); took < 300*time.Millisecond {
		t.Errorf("the file came in %v: not slower than AnswerWithin", took)
	}
}

func TestABudgetThatDoesntAnswerIsUnavailable(t *testing.T) {
	client := served(t, func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(time.Second):
		case <-r.Context().Done():
		}
	})
	client.AnswerWithin, client.FileWithin = 100*time.Millisecond, 2*time.Second
	started := time.Now()
	_, _, err := client.Attachment(t.Context(), token, "f1")
	wantUnavailable(t, err)
	if took := time.Since(started); took > 500*time.Millisecond {
		t.Errorf("took %v", took)
	}
}

func TestAFileThatNeverEndsIsUnavailable(t *testing.T) {
	client := served(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("%PDF"))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	client.FileWithin = 200 * time.Millisecond
	_, _, err := client.Attachment(t.Context(), token, "f1")
	wantUnavailable(t, err)
}

func TestAnAnswerOver25MBIsUnavailable(t *testing.T) {
	const limit = 25 * 1024 * 1024
	var size int
	client := served(t, func(w http.ResponseWriter, _ *http.Request) { w.Write(make([]byte, size)) })
	size = limit
	if body, _, err := client.Attachment(t.Context(), token, "f1"); err != nil || len(body) != limit {
		t.Errorf("exactly 25 MB: %d bytes, %v", len(body), err)
	}
	size = limit + 1
	_, _, err := client.Attachment(t.Context(), token, "f1")
	wantUnavailable(t, err)
	_, err = client.Transaction(t.Context(), token, "t1")
	wantUnavailable(t, err)
}

// Whoever asked has left: the budget isn't asked any longer, and that is no fault of the budget.
func TestLeavingCancelsTheRequestToTheBudget(t *testing.T) {
	for what, start := range map[string]func(http.ResponseWriter){
		"before the answer": func(http.ResponseWriter) {},
		"within the file": func(w http.ResponseWriter) {
			w.Write([]byte("%PDF"))
			w.(http.Flusher).Flush()
		},
	} {
		t.Run(what, func(t *testing.T) {
			asked, cancelled := make(chan struct{}), make(chan struct{})
			client := served(t, func(w http.ResponseWriter, r *http.Request) {
				start(w)
				close(asked)
				<-r.Context().Done()
				close(cancelled)
			})
			ctx, leave := context.WithCancel(t.Context())
			defer leave()
			go func() {
				<-asked
				leave()
			}()
			_, _, err := client.Attachment(ctx, token, "f1")
			if !errors.Is(err, context.Canceled) || errors.Is(err, budget.ErrUnavailable) {
				t.Errorf("got %v, want the context's error", err)
			}
			select {
			case <-cancelled:
			case <-time.After(5 * time.Second):
				t.Error("the budget is still being asked")
			}
		})
	}
}
