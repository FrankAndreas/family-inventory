package api_test

// Logging in through the family hub, and the people the hub gives the inventory. Invented people.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/frankandreas/family-hub/go/hub"
	"github.com/frankandreas/family-hub/go/hub/fakehub"

	"github.com/frankandreas/family-inventory/backend/internal/apitest"
	"github.com/frankandreas/family-inventory/backend/internal/people"
)

const admin = apitest.Admin

func me(w *apitest.World, headers ...apitest.Headers) *apitest.Response {
	return w.Get("/api/me", headers...)
}

func names(t *testing.T, w *apitest.World, headers apitest.Headers) []string {
	t.Helper()
	var found []string
	for _, u := range w.Get("/api/users", headers).List() {
		found = append(found, u["name"].(string))
	}
	return found
}

func bearerOf(name string) apitest.Headers { return apitest.Bearer(fakehub.Token(name)) }

func wantError(t *testing.T, r *apitest.Response, status int, detail string) {
	t.Helper()
	if r.Status != status || r.Detail() != detail {
		t.Fatalf("got %d %s, want %d %q", r.Status, r.Body, status, detail)
	}
}

func wantStatus(t *testing.T, r *apitest.Response, status int) {
	t.Helper()
	if r.Status != status {
		t.Fatalf("got %d %s, want %d", r.Status, r.Body, status)
	}
}

// peopleDown is a transport whose people list fails (the session still answers); asked counts the people requests.
func peopleDown(w *apitest.World, asked *int) hub.Transport {
	return func(path string, headers map[string]string) (int, []byte, error) {
		if strings.HasSuffix(path, "/people") {
			if asked != nil {
				*asked++
			}
			return 0, nil, fmt.Errorf("%w: down", hub.ErrUnavailable)
		}
		return w.Hub.Transport(path, headers)
	}
}

// slowPeople is a transport whose people list takes a moment, as a hub short of memory does.
func slowPeople(answer hub.Transport) hub.Transport {
	return func(path string, headers map[string]string) (int, []byte, error) {
		if strings.HasSuffix(path, "/people") {
			time.Sleep(100 * time.Millisecond)
		}
		return answer(path, headers)
	}
}

// refreshHeldAfterFetching starts another request's refresh that has fetched the people and is slow to finish; what the
// hub hears from now on, it doesn't have. finish lets it end.
func refreshHeldAfterFetching(t *testing.T, w *apitest.World) (finish func()) {
	t.Helper()
	entered, release, ended := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	var once sync.Once
	w.Client.Transport = func(path string, headers map[string]string) (int, []byte, error) {
		status, body, err := w.Hub.Transport(path, headers)
		if strings.HasSuffix(path, "/people") {
			once.Do(func() { close(entered); <-release })
		}
		return status, body, err
	}
	go func() {
		_, err := w.People.Refresh(context.Background(), hub.Login{Token: fakehub.Token(admin)}, true)
		ended <- err
	}()
	<-entered
	t.Cleanup(func() {
		if err := <-ended; err != nil {
			t.Errorf("the other request's refresh: %v", err)
		}
	})
	return func() { close(release) }
}

// Logging in

func TestNoLogin401(t *testing.T) {
	w := apitest.New(t)
	r := me(w)
	wantError(t, r, 401, "not_logged_in")
	if got := r.Header.Get("WWW-Authenticate"); got != "Bearer" {
		t.Fatalf("WWW-Authenticate = %q", got)
	}
}

func TestUnknownToken401(t *testing.T) {
	w := apitest.New(t)
	wantStatus(t, me(w, apitest.Bearer("tok-nobody")), 401)
}

func TestCookieLoginNeedsTheHeaderForChanges(t *testing.T) {
	w := apitest.New(t)
	cookie := apitest.Cookie(admin, false)
	if got := me(w, cookie).JSON()["name"]; got != admin {
		t.Fatalf("name = %v", got)
	}
	// Another site could make the browser send the cookie, but not this header
	wantError(t, w.Do("POST", apitest.ChangeRoute, nil, cookie), 403, "csrf")
	wantStatus(t, w.Do("POST", apitest.ChangeRoute, nil, apitest.Cookie(admin, true)), 200)
}

func TestNoAccess403(t *testing.T) {
	w := apitest.New(t)
	w.Hub.Add("Max", "PARENT", fakehub.NoAccess())
	wantError(t, me(w, bearerOf("Max")), 403, "no_access")
}

func TestHubDown503(t *testing.T) {
	w := apitest.New(t)
	headers := w.Login(admin)
	w.Hub.Down(true)
	w.Client.Forget(nil)
	wantError(t, me(w, headers), 503, "hub_unavailable")
}

func TestNoLoginThroughTheTunnel(t *testing.T) {
	w := apitest.New(t)
	// Home only: Cloudflare sets this on everything through its tunnel
	wantStatus(t, me(w, bearerOf(admin).With(apitest.OutsideIP)), 401)
}

func TestConfig(t *testing.T) {
	w := apitest.New(t)
	t.Setenv("HUB_PUBLIC_URL", "https://home.local.example.ch")
	t.Setenv("DEFAULT_LANGUAGE", "en")
	config := w.Get("/api/config").JSON()
	want := map[string]any{
		"hub_public_url":   "https://home.local.example.ch",
		"logout_url":       "https://home.local.example.ch/logout",
		"default_language": "en",
	}
	if !reflect.DeepEqual(config, want) {
		t.Fatalf("config = %v", config)
	}
	outside := w.Get("/api/config", apitest.OutsideIP).JSON()
	if outside["logout_url"] != "/cdn-cgi/access/logout" {
		t.Fatalf("outside logout_url = %v", outside["logout_url"])
	}
}

// The people from the hub

func TestMeHasWhatThePageNeeds(t *testing.T) {
	w := apitest.New(t)
	got := me(w, w.Login(admin)).JSON()
	want := map[string]any{
		"id": 1.0, "name": admin, "role": "PARENT", "language": "de", "theme": "aurora", "outside": false,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("me = %v", got)
	}
}

func TestAChildIsAChild(t *testing.T) {
	w := apitest.New(t)
	if got := me(w, w.AddPerson("Lena", "")).JSON()["role"]; got != "CHILD" {
		t.Fatalf("role = %v", got)
	}
}

func TestNewPersonNameRoleLanguageFromTheHub(t *testing.T) {
	w := apitest.New(t)
	w.Hub.Add("Lena", "CHILD", fakehub.Language("en"))
	found := me(w, w.Login("Lena")).JSON()
	if found["name"] != "Lena" || found["role"] != "CHILD" || found["language"] != "en" {
		t.Fatalf("me = %v", found)
	}
}

func TestThemeFollowsTheHub(t *testing.T) {
	w := apitest.New(t)
	w.Hub.Add("Lena", "CHILD")
	if got := me(w, w.Login("Lena")).JSON()["theme"]; got != "aurora" {
		t.Fatalf("theme = %v", got)
	}
	// Passed on as the hub sends it: the page decides what it can show
	w.Hub.SetTheme("Lena", "daely")
	if got := me(w, w.Login("Lena")).JSON()["theme"]; got != "daely" {
		t.Fatalf("theme = %v", got)
	}
}

func TestRenameAndRoleFollowTheHub(t *testing.T) {
	w := apitest.New(t)
	lena := me(w, w.AddPerson("Lena", "")).JSON()
	w.Hub.Rename("Lena", "Lea")
	w.Hub.SetRole("Lea", "PARENT")
	found := me(w, w.Login("Lea")).JSON()
	if found["id"] != lena["id"] || found["name"] != "Lea" || found["role"] != "PARENT" {
		t.Fatalf("me = %v (was %v)", found, lena)
	}
}

func TestEveryoneLoggedInListsThePeople(t *testing.T) {
	// The owner picker: a child sees them too, without the removed ones
	w := apitest.New(t)
	w.AddPerson("Lena", "")
	found := w.Get("/api/users", w.Login("Lena")).List()
	var got []string
	for _, u := range found {
		got = append(got, u["name"].(string)+" "+u["role"].(string))
	}
	if !slices.Equal(got, []string{admin + " PARENT", "Lena CHILD"}) {
		t.Fatalf("people = %v", got)
	}
	keys := make([]string, 0, len(found[0]))
	for k := range found[0] {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if !slices.Equal(keys, []string{"id", "name", "role"}) {
		t.Fatalf("keys = %v", keys)
	}
}

func TestRemovedPersonHiddenAndBack(t *testing.T) {
	w := apitest.New(t)
	w.AddPerson("Lena", "")
	admin := w.Login(admin)
	if !slices.Contains(names(t, w, admin), "Lena") {
		t.Fatal("Lena not listed")
	}
	w.RemoveFromHub("Lena")
	if slices.Contains(names(t, w, admin), "Lena") {
		t.Fatal("Lena still listed")
	}
	var active bool
	if err := w.DB.QueryRow("SELECT is_active FROM users WHERE name = 'Lena'").Scan(&active); err != nil {
		t.Fatal(err)
	}
	if active {
		t.Fatal("Lena's row is still active")
	}
	w.Hub.GiveAccess("Lena")
	if !slices.Contains(names(t, w, admin), "Lena") {
		t.Fatal("Lena not back")
	}
}

func TestThePeopleListAsksTheHubNow(t *testing.T) {
	// Someone opening the owner picker sees the hub's current state, not the one of up to a minute ago
	w := apitest.New(t)
	admin := w.Login(admin)
	w.AddPerson("Lena", "")
	if !slices.Contains(names(t, w, admin), "Lena") {
		t.Fatal("Lena not listed")
	}
	w.Hub.DiscardAccess("Lena") // changed in the hub, without the app hearing about it
	if slices.Contains(names(t, w, admin), "Lena") {
		t.Fatal("Lena still listed")
	}
}

func TestARemovedPersonsNameCanBeTakenBySomeoneNew(t *testing.T) {
	w := apitest.New(t)
	w.AddPerson("Lena", "")
	admin := w.Login(admin)
	names(t, w, admin)
	w.RemoveFromHub("Lena")
	names(t, w, admin)
	w.Hub.Drop("Lena")
	w.Hub.Add("Lena", "PARENT")
	listed := names(t, w, admin)
	if n := len(slices.DeleteFunc(listed, func(n string) bool { return n != "Lena" })); n != 1 {
		t.Fatalf("Lena listed %d times", n)
	}
}

func TestDefaultLanguageForTheNoAccessPage(t *testing.T) {
	w := apitest.New(t)
	t.Setenv("DEFAULT_LANGUAGE", "en")
	if got := w.Get("/api/config").JSON()["default_language"]; got != "en" {
		t.Fatalf("default_language = %v", got)
	}
}

// Someone who only opens the inventory never opens the hub, which renews a login. In its last week the hub says so,
// and the page sends the browser through the hub once (frontend api.ts)
func TestALoginInItsLastWeekIsRenewedThroughTheHub(t *testing.T) {
	w := apitest.New(t)
	if _, sent := me(w, bearerOf(admin)).Header["X-Hub-Renew"]; sent {
		t.Fatal("X-Hub-Renew sent for a fresh login")
	}
	w.Hub.Renewing(admin)
	w.Client.Forget(nil)
	if got := me(w, bearerOf(admin)).Header.Get("X-Hub-Renew"); got != "1" {
		t.Fatalf("X-Hub-Renew = %q", got)
	}
}

// A hub that stops answering just as someone's role changed is a 503, not an error 500
func TestHubGoneWhileTheRoleChanges(t *testing.T) {
	w := apitest.New(t)
	me(w, w.AddPerson("Mama", "PARENT"))
	w.Hub.SetRole("Mama", "CHILD")
	if _, err := w.People.Refresh(context.Background(), hub.Login{Token: fakehub.Token(admin)}, false); err != nil {
		t.Fatal(err)
	}
	w.Client.Transport = peopleDown(w, nil)
	if _, err := w.DB.Exec("UPDATE users SET role = 'PARENT' WHERE name = 'Mama'"); err != nil {
		t.Fatal(err)
	}
	wantError(t, me(w, bearerOf("Mama")), 503, "hub_unavailable")
}

// The first requests of someone given access come together; the one that finds another refreshing waits for it
// instead of answering "no access"
func TestANewPersonsRequestsAtTheSameMoment(t *testing.T) {
	w := apitest.New(t)
	w.Hub.Add("Mia", "CHILD")
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	w.Client.Transport = func(path string, headers map[string]string) (int, []byte, error) {
		if strings.HasSuffix(path, "/people") {
			// The other request's refresh: it holds on until the moment is over
			once.Do(func() { close(entered); <-release })
		}
		return w.Hub.Transport(path, headers)
	}
	other := make(chan error)
	go func() {
		_, err := w.People.Refresh(context.Background(), hub.Login{Token: fakehub.Token("Mia")}, true)
		other <- err
	}()
	<-entered
	time.AfterFunc(200*time.Millisecond, func() { close(release) })
	r := me(w, bearerOf("Mia"))
	if err := <-other; err != nil {
		t.Fatal(err)
	}
	wantStatus(t, r, 200)
}

// Requests go on with the people kept here instead of each waiting for a hub that is down.
func TestAHubThatDoesntAnswerIsAskedAgainOnlyAfterAPause(t *testing.T) {
	w := apitest.New(t)
	asked := 0
	now := time.Unix(1000, 0)
	w.Client.Transport = peopleDown(w, &asked)
	w.People.IntervalNow = func() time.Time { return now }
	login := hub.Login{Token: fakehub.Token(admin)}
	ctx := context.Background()
	if _, err := w.People.Refresh(ctx, login, false); !errors.Is(err, hub.ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if _, err := w.People.Refresh(ctx, login, false); err != nil {
		t.Fatal(err)
	}
	if asked != 1 {
		t.Fatalf("asked %d times", asked)
	}
	now = now.Add((people.BackoffSeconds + 1) * time.Second)
	if _, err := w.People.Refresh(ctx, login, false); !errors.Is(err, hub.ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if asked != 2 {
		t.Fatalf("asked %d times", asked)
	}
}

// The person's look

func setThemeHere(t *testing.T, w *apitest.World, name, theme string) {
	t.Helper()
	if _, err := w.DB.Exec("UPDATE users SET theme = ? WHERE name = ?", theme, name); err != nil {
		t.Fatal(err)
	}
}

func theme(t *testing.T, r *apitest.Response) any {
	t.Helper()
	wantStatus(t, r, 200)
	return r.JSON()["theme"]
}

func TestThemeChangeInTheHubIsSeenAtOnce(t *testing.T) {
	// A person picks another look in the hub and comes back: the login is asked anew, but the people kept here are
	// younger than their refresh interval. Their stored theme must not win
	w := apitest.New(t)
	headers := w.Login(admin)
	if got := theme(t, me(w, headers)); got != "aurora" {
		t.Fatalf("theme = %v", got)
	}
	w.Hub.Edit(admin, func(p *hub.Person) { p.Theme = "pastel" })
	w.Client.Forget(nil)
	if got := theme(t, me(w, headers)); got != "pastel" {
		t.Fatalf("theme = %v", got)
	}
}

func TestALookThatDiffersDuringAnOutageKeepsThePersonIn(t *testing.T) {
	// The kept login (or its grace answer while the hub is down) can carry an older theme than the people kept here:
	// during an outage that must not turn into "hub can't be reached"
	w := apitest.New(t)
	headers := w.Login(admin)
	setThemeHere(t, w, admin, "pastel")
	w.Hub.Down(true)
	if got := theme(t, me(w, headers)); got != "pastel" {
		t.Fatalf("theme = %v", got)
	}
}

func TestALookTheKeptLoginLagsBehindIsRefreshedOnce(t *testing.T) {
	// The people kept here already have the new theme, the login the client keeps (up to a minute, or its grace
	// answer during an outage) still the old one: one forced refresh can't settle that, so it isn't repeated on every
	// request
	w := apitest.New(t)
	headers := w.Login(admin)
	w.Hub.Edit(admin, func(p *hub.Person) { p.Theme = "pastel" })
	setThemeHere(t, w, admin, "pastel")
	calls := 0
	w.Client.Transport = func(path string, h map[string]string) (int, []byte, error) {
		if strings.HasSuffix(path, "/people") {
			calls++
		}
		return w.Hub.Transport(path, h)
	}
	for range 3 {
		wantStatus(t, me(w, headers), 200)
	}
	if calls > 1 {
		t.Fatalf("the people were fetched %d times", calls)
	}
}

func TestALookSetBackIsSeenAtOnce(t *testing.T) {
	// A parent changes the look A to B in the hub: the login the person keeps still says A, one refresh is forced.
	// When they pick A again themselves, that must be forced anew, not mistaken for the old A
	w := apitest.New(t)
	headers := w.Login(admin)
	if got := theme(t, me(w, headers)); got != "aurora" {
		t.Fatalf("theme = %v", got)
	}
	w.Hub.Edit(admin, func(p *hub.Person) { p.Theme = "pastel" })
	setThemeHere(t, w, admin, "pastel")
	wantStatus(t, me(w, headers), 200) // kept login lags: forced once
	w.Client.Forget(nil)
	if got := theme(t, me(w, headers)); got != "pastel" { // login and people agree
		t.Fatalf("theme = %v", got)
	}
	w.Hub.Edit(admin, func(p *hub.Person) { p.Theme = "aurora" })
	w.Client.Forget(nil)
	if got := theme(t, me(w, headers)); got != "aurora" {
		t.Fatalf("theme = %v", got)
	}
}

func TestASkippedForcedRefreshIsTriedAgain(t *testing.T) {
	// Another refresh was running and may have fetched the people from before the change: the skipped, forced one
	// must not count as done. (Here another refresh really runs, with the people from before the change.)
	w := apitest.New(t)
	headers := w.Login(admin)
	if got := theme(t, me(w, headers)); got != "aurora" {
		t.Fatalf("theme = %v", got)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	asked := 0 // people requests other than the other refresh's
	w.Client.Transport = func(path string, h map[string]string) (int, []byte, error) {
		status, body, err := w.Hub.Transport(path, h)
		if strings.HasSuffix(path, "/people") {
			first := false
			once.Do(func() { first = true })
			if first {
				// The other refresh: fetched now, before the change, and slow to finish
				close(entered)
				<-release
			} else {
				asked++
			}
		}
		return status, body, err
	}
	other := make(chan error)
	go func() {
		_, err := w.People.Refresh(context.Background(), hub.Login{Token: fakehub.Token(admin)}, true)
		other <- err
	}()
	<-entered
	w.Hub.Edit(admin, func(p *hub.Person) { p.Theme = "pastel" })
	w.Client.Forget(nil)
	time.AfterFunc(200*time.Millisecond, func() { close(release) })
	wantStatus(t, me(w, headers), 200)
	if err := <-other; err != nil {
		t.Fatal(err)
	}
	if asked != 0 {
		t.Fatalf("the forced refresh wasn't skipped (%d people requests)", asked)
	}
	if got := theme(t, me(w, headers)); got != "pastel" {
		t.Fatalf("theme = %v", got)
	}
}

func TestTwoLoginsOfOnePersonDontTakeTurns(t *testing.T) {
	// Phone and tablet: the phone's login says the look the people kept here have, the tablet's kept login an older
	// one. The phone's requests must not make the tablet's force a hub call again each time, not even with the hub
	// down
	w := apitest.New(t)
	if got := theme(t, me(w, w.Login(admin))); got != "aurora" {
		t.Fatalf("theme = %v", got)
	}
	w.Hub.Edit(admin, func(p *hub.Person) { p.Theme = "pastel" })
	setThemeHere(t, w, admin, "pastel")
	w.Client.Forget(nil)
	// The tablet's login is Admin's, and its session still carries the old look
	calls := 0
	w.Client.Transport = func(path string, h map[string]string) (int, []byte, error) {
		tablet := h["Authorization"] == "Bearer tablet-tok"
		if tablet {
			h = bearerOf(admin)
			if strings.HasSuffix(path, "/people") {
				calls++
			}
		}
		status, body, err := w.Hub.Transport(path, h)
		if tablet && err == nil && strings.HasPrefix(path, "/api/session") {
			var answer map[string]any
			if err := json.Unmarshal(body, &answer); err != nil {
				return 0, nil, err
			}
			answer["person"].(map[string]any)["theme"] = "aurora"
			body, err = json.Marshal(answer)
			return status, body, err
		}
		return status, body, err
	}
	phone, tablet := bearerOf(admin), apitest.Bearer("tablet-tok")
	for range 6 {
		wantStatus(t, me(w, phone), 200)
		wantStatus(t, me(w, tablet), 200)
	}
	if calls > 1 {
		t.Fatalf("the tablet's login fetched the people %d times", calls)
	}
	w.Auth.Forget()
	calls = 0
	w.Hub.Down(true)
	for range 6 {
		wantStatus(t, me(w, phone), 200)
		wantStatus(t, me(w, tablet), 200)
	}
	if calls > 1 {
		t.Fatalf("the tablet's login asked for the people %d times with the hub down", calls)
	}
}

// The routine refresh (once a minute) runs beside the request: on a NAS short of memory a hub call can take a second
// or two, and nobody should wait for it

func TestTheRoutineRefreshDoesNotHoldUpTheRequest(t *testing.T) {
	w := apitest.New(t)
	w.People.InBackground = true
	w.Hub.Add("Mia", "CHILD")
	wantStatus(t, me(w, bearerOf("Mia")), 200)
	// That request's own refresh beside it is done before the hub changes
	w.People.WaitForRunning(t.Context(), 5*time.Second)
	w.Hub.Rename("Mia", "Mira")
	release := make(chan struct{})
	w.Client.Transport = func(path string, headers map[string]string) (int, []byte, error) {
		if strings.HasSuffix(path, "/people") {
			select {
			case <-release:
			case <-time.After(5 * time.Second):
				t.Error("the people request was never released")
			}
		}
		return w.Hub.Transport(path, headers)
	}
	started := time.Now()
	wantStatus(t, me(w, bearerOf(admin)), 200)
	if took := time.Since(started); took >= time.Second {
		t.Fatalf("the request took %v", took)
	}
	// Answered before the hub did: the people are refreshed afterwards
	close(release)
	w.People.WaitForRunning(t.Context(), 5*time.Second)
	var n int
	if err := w.DB.QueryRow("SELECT count(*) FROM users WHERE name = 'Mira'").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("%d rows named Mira", n)
	}
}

func TestAHubThatListsNoPeopleNowDoesntFailTheRequest(t *testing.T) {
	w := apitest.New(t)
	w.People.InBackground = true
	me(w, bearerOf(admin))
	w.People.WaitForRunning(t.Context(), 5*time.Second)
	w.People.Forget()
	w.Client.Transport = peopleDown(w, nil)
	wantStatus(t, me(w, bearerOf(admin)), 200)
	w.People.WaitForRunning(t.Context(), 5*time.Second)
}

// When the routine refresh is due, a change that can't wait must not be lost to it: one refresh runs at a time, and the
// forced one would be skipped for the routine one beside the request.
func TestARoleChangeCountsAtOnceWhenTheRoutineRefreshIsDue(t *testing.T) {
	w := apitest.New(t)
	headers := w.AddPerson("Mama", "PARENT")
	if got := me(w, headers).JSON()["role"]; got != "PARENT" {
		t.Fatalf("role = %v", got)
	}
	w.People.InBackground = true
	w.Hub.SetRole("Mama", "CHILD")
	w.Client.Transport = slowPeople(w.Hub.Transport)
	if got := me(w, headers).JSON()["role"]; got != "CHILD" {
		t.Fatalf("role = %v", got)
	}
}

// The same when another request's refresh is running that asked the hub before the change: its people still have the old
// role, so the request waits for it and then asks the hub itself.
func TestARoleChangeWaitsForARunningRefresh(t *testing.T) {
	w := apitest.New(t)
	headers := w.AddPerson("Mama", "PARENT")
	wantStatus(t, me(w, headers), 200)
	finish := refreshHeldAfterFetching(t, w)
	w.Hub.SetRole("Mama", "CHILD")
	time.AfterFunc(100*time.Millisecond, finish)
	if got := me(w, headers).JSON()["role"]; got != "CHILD" {
		t.Fatalf("role = %v", got)
	}
}

// And someone new, whose access the running refresh didn't see yet, isn't told "no access".
func TestANewPersonWaitsForARefreshFromBeforeTheirAccess(t *testing.T) {
	w := apitest.New(t)
	finish := refreshHeldAfterFetching(t, w)
	headers := w.AddPerson("Mia", "CHILD")
	time.AfterFunc(100*time.Millisecond, finish)
	wantStatus(t, me(w, headers), 200)
}

// Several requests at once while the hub's people can't be fetched: none of them may take another one's failed refresh
// for a good one and go on with what is kept here.
func TestRequestsAtOnceWhileTheHubFailsAreAll503(t *testing.T) {
	for _, c := range []struct {
		name, path string
		// change is what the people kept here don't have yet; it returns who asks
		change func(w *apitest.World) apitest.Headers
	}{
		{"role changed", "/api/me", func(w *apitest.World) apitest.Headers {
			headers := w.AddPerson("Mama", "PARENT")
			wantStatus(t, me(w, headers), 200)
			w.Hub.SetRole("Mama", "CHILD")
			return headers
		}},
		{"someone new", "/api/me", func(w *apitest.World) apitest.Headers { return w.AddPerson("Mia", "CHILD") }},
		{"the people list", "/api/users", func(w *apitest.World) apitest.Headers {
			w.AddPerson("Lena", "CHILD")
			return bearerOf(admin)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := apitest.New(t)
			headers := c.change(w)
			w.People.InBackground = true
			w.Client.Transport = slowPeople(peopleDown(w, nil))
			answers := make([]*apitest.Response, 5)
			var wg sync.WaitGroup
			for i := range answers {
				wg.Go(func() { answers[i] = w.Get(c.path, headers) })
			}
			wg.Wait()
			for _, r := range answers {
				if r.Status != 503 || r.Detail() != "hub_unavailable" {
					t.Errorf("got %d %s, want 503 hub_unavailable", r.Status, r.Body)
				}
			}
		})
	}
}

// The hub says another role than the row, but lists no one for this login: the row can't be settled. The request gets
// the lower of the two roles, and the row stays.
func TestTheLowerRoleCountsWhenTheHubListsNoOne(t *testing.T) {
	for _, c := range []struct{ here, hub string }{{"PARENT", "CHILD"}, {"CHILD", "PARENT"}} {
		t.Run(c.here+" here, "+c.hub+" in the hub", func(t *testing.T) {
			w := apitest.New(t)
			headers := w.AddPerson("Mama", c.here)
			wantStatus(t, me(w, headers), 200)
			w.Hub.SetRole("Mama", c.hub)
			w.Client.Transport = func(path string, h map[string]string) (int, []byte, error) {
				if strings.HasSuffix(path, "/people") {
					return 403, nil, nil
				}
				return w.Hub.Transport(path, h)
			}
			r := me(w, headers)
			wantStatus(t, r, 200)
			if got := r.JSON()["role"]; got != "CHILD" {
				t.Errorf("role = %v, want CHILD", got)
			}
			var kept string
			if err := w.DB.QueryRow("SELECT role FROM users WHERE name = 'Mama'").Scan(&kept); err != nil || kept != c.here {
				t.Errorf("the row's role = %q, %v; want %s", kept, err, c.here)
			}
		})
	}
}

// When the hub did list the people, the row counts, also where the login (kept up to a minute) says another role.
func TestTheRowCountsWhenThePeopleWereApplied(t *testing.T) {
	w := apitest.New(t)
	headers := w.AddPerson("Mama", "CHILD")
	wantStatus(t, me(w, headers), 200)
	w.Hub.Edit("Mama", func(p *hub.Person) { p.Role = "PARENT" }) // the login kept here still says CHILD
	if _, err := w.People.Refresh(context.Background(), hub.Login{Token: fakehub.Token(admin)}, true); err != nil {
		t.Fatal(err)
	}
	if got := me(w, headers).JSON()["role"]; got != "PARENT" {
		t.Fatalf("role = %v", got)
	}
}

// Someone removed from the hub a moment ago, whose kept login still has access but a lower role than the row: the refresh
// another request makes lists the others only, so the row is hidden with its old role. That role must not count any more.
func TestSomeoneJustRemovedKeepsNoOldRights(t *testing.T) {
	w := apitest.New(t)
	headers := w.AddPerson("Mama", "PARENT")
	wantStatus(t, me(w, headers), 200)
	w.Hub.SetRole("Mama", "CHILD")
	if s, err := w.Client.Session(hub.Login{Token: fakehub.Token("Mama")}); err != nil || !s.Access || s.Person.Role != "CHILD" {
		t.Fatalf("the login kept: %+v, %v", s, err)
	}
	w.Hub.DiscardAccess("Mama") // the app doesn't hear about it
	w.Client.Transport = func(path string, h map[string]string) (int, []byte, error) {
		if strings.HasSuffix(path, "/people") {
			h = bearerOf(admin) // the people as Admin's request gets them
		}
		return w.Hub.Transport(path, h)
	}
	wantError(t, me(w, headers), 403, "no_access")
	wantError(t, me(w, headers), 403, "no_access") // and so it stays
}

// A client that hangs up while its login is looked up is no fault of the app (as apierr has it), so no error is logged.
func TestAClientHangingUpDuringTheLoginIsNoErrorInTheLog(t *testing.T) {
	w := apitest.New(t)
	var logged bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })
	ctx, hangUp := context.WithCancel(context.Background())
	hangUp()
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/me", nil)
	req.Header.Set("Authorization", bearerOf(admin)["Authorization"])
	w.Handler.ServeHTTP(httptest.NewRecorder(), req)
	if out := logged.String(); !strings.Contains(out, "level=DEBUG") || strings.Contains(out, "level=ERROR") {
		t.Fatalf("logged %q, want a debug line and no error", out)
	}
}

// Someone new while the hub's people can't be fetched: "try again later", not "no access".
func TestANewPersonWhileTheHubFailsIs503(t *testing.T) {
	w := apitest.New(t)
	w.People.InBackground = true
	headers := w.AddPerson("Mia", "CHILD")
	w.Client.Transport = slowPeople(peopleDown(w, nil))
	wantError(t, me(w, headers), 503, "hub_unavailable")
}

// The people list is the hub's current state also when the request's own routine refresh is running beside it.
func TestThePeopleListIsCurrentWhenTheRoutineRefreshIsDue(t *testing.T) {
	w := apitest.New(t)
	headers := w.Login(admin)
	w.People.InBackground = true
	w.AddPerson("Lena", "")
	w.Client.Transport = slowPeople(w.Hub.Transport)
	if got := names(t, w, headers); !slices.Equal(got, []string{admin, "Lena"}) {
		t.Fatalf("names = %v", got)
	}
	w.People.Forget()
	w.Client.Transport = slowPeople(peopleDown(w, nil))
	wantError(t, w.Get("/api/users", headers), 503, "hub_unavailable")
}

// Nothing stays invisible for ever: a removed person's Only me things go to the parents, as a change of those things
// (updated_at). One-way: back in the hub, the person finds them as Parents.
func TestARemovedPersonsOnlyMeThingsGoToTheParents(t *testing.T) {
	w := apitest.New(t)
	w.Login(admin)
	w.AddPerson("Lena", "")
	w.Login("Lena")
	const added, removed = "2026-10-30 12:00:00.000000", "2026-11-02 08:30:00.000000"
	addThing := func(id, name, owner, visibility string) {
		t.Helper()
		if _, err := w.DB.Exec(`INSERT INTO things (id, name, owner_id, visibility, created_by, created_at, updated_at)
			SELECT ?, ?, id, ?, id, ?, ? FROM users WHERE name = ?`, id, name, visibility, added, added, owner); err != nil {
			t.Fatal(err)
		}
	}
	addThing("1", "Tagebuch", "Lena", "ONLY_ME")
	addThing("2", "Velo", "Lena", "ALL")
	addThing("3", "Geschenk", admin, "ONLY_ME")
	things := func() (found []string) {
		t.Helper()
		rows, err := w.DB.Query("SELECT name || ' ' || visibility || ' ' || CAST(updated_at AS TEXT) FROM things ORDER BY id")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var thing string
			if err := rows.Scan(&thing); err != nil {
				t.Fatal(err)
			}
			found = append(found, thing)
		}
		return found
	}

	w.SetNow(time.Date(2026, 11, 2, 8, 30, 0, 0, time.UTC))
	w.RemoveFromHub("Lena")
	wantStatus(t, me(w, bearerOf(admin)), 200)
	want := []string{"Tagebuch PARENTS " + removed, "Velo ALL " + added, "Geschenk ONLY_ME " + added}
	if got := things(); !slices.Equal(got, want) {
		t.Fatalf("things = %q, want %q", got, want)
	}

	w.SetNow(time.Date(2026, 11, 3, 8, 30, 0, 0, time.UTC))
	w.Hub.GiveAccess("Lena")
	wantStatus(t, me(w, bearerOf("Lena")), 200)
	if got := things(); !slices.Equal(got, want) {
		t.Fatalf("after Lena is back: things = %q, want %q", got, want)
	}
}

// FastAPI drops the headers a dependency set when the endpoint raises: the hub's renewal request goes only with an
// answer that went well.
func TestTheRenewHeaderGoesOnlyWithAnswersThatWentWell(t *testing.T) {
	w := apitest.New(t)
	w.Hub.Renewing(admin)
	w.Client.Forget(nil)
	refused := w.Do("POST", apitest.RefuseRoute, nil, bearerOf(admin))
	wantStatus(t, refused, 409)
	if got := refused.Header.Values("X-Hub-Renew"); len(got) != 0 {
		t.Fatalf("X-Hub-Renew on a 409: %v", got)
	}
	if got := me(w, bearerOf(admin)).Header.Get("X-Hub-Renew"); got != "1" {
		t.Fatalf("X-Hub-Renew on a 200 = %q, want 1", got)
	}
}

func TestCorsOnlyWhenConfigured(t *testing.T) {
	const origin = "http://localhost:5173"
	preflight := apitest.Headers{
		"Origin": origin, "Access-Control-Request-Method": "PUT",
		"Access-Control-Request-Headers": "authorization,x-requested-with",
	}

	w := apitest.New(t)
	for _, r := range []*apitest.Response{
		me(w, bearerOf(admin), apitest.Headers{"Origin": origin}),
		w.Do(http.MethodOptions, "/api/me", nil, preflight),
	} {
		for name := range r.Header {
			if strings.HasPrefix(name, "Access-Control-") {
				t.Fatalf("without CORS_ORIGINS: %s sent", name)
			}
		}
	}

	t.Setenv("CORS_ORIGINS", origin+",http://127.0.0.1:5173")
	w = apitest.New(t)
	r := me(w, bearerOf(admin), apitest.Headers{"Origin": origin})
	wantStatus(t, r, 200)
	if got := r.Header.Get("Access-Control-Allow-Origin"); got != origin {
		t.Fatalf("Allow-Origin = %q", got)
	}
	if got := r.Header.Get("Access-Control-Expose-Headers"); got != "X-Hub-Renew" {
		t.Fatalf("Expose-Headers = %q", got)
	}
	if got := r.Header.Get("Vary"); !strings.Contains(got, "Origin") {
		t.Fatalf("Vary = %q", got)
	}
	r = w.Do(http.MethodOptions, "/api/me", nil, preflight)
	wantStatus(t, r, 200)
	if got := r.Header.Get("Access-Control-Allow-Origin"); got != origin {
		t.Fatalf("preflight Allow-Origin = %q", got)
	}
	if got := r.Header.Get("Access-Control-Allow-Methods"); !strings.Contains(got, "PUT") {
		t.Fatalf("preflight Allow-Methods = %q", got)
	}
	if got := r.Header.Get("Access-Control-Allow-Headers"); got != "authorization,x-requested-with" {
		t.Fatalf("preflight Allow-Headers = %q", got)
	}
	// Another origin is not let in
	other := me(w, bearerOf(admin), apitest.Headers{"Origin": "https://elsewhere.example"})
	if got := other.Header.Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("Allow-Origin for another origin = %q", got)
	}
	r = w.Do(http.MethodOptions, "/api/me", nil, preflight.With(apitest.Headers{"Origin": "https://elsewhere.example"}))
	wantStatus(t, r, 400)
}

// A client that hangs up while the hub is slow must not abort the forced refresh (a 500, and rows half written): it
// runs on to its end, on a context the hangup doesn't cancel.
func TestARefreshSurvivesTheClientHangingUp(t *testing.T) {
	w := apitest.New(t)
	w.Hub.Add("Lena", "CHILD")
	ctx, hangUp := context.WithCancel(context.Background())
	w.Client.Transport = func(path string, headers map[string]string) (int, []byte, error) {
		if strings.HasSuffix(path, "/people") {
			hangUp() // the client is gone while the hub is still answering
		}
		return w.Hub.Transport(path, headers)
	}
	if _, err := w.People.Refresh(ctx, hub.Login{Token: fakehub.Token(admin)}, true); err != nil {
		t.Fatalf("err = %v", err)
	}
	var n int
	if err := w.DB.QueryRow("SELECT count(*) FROM users WHERE name = 'Lena' AND is_active").Scan(&n); err != nil || n != 1 {
		t.Fatalf("Lena's rows: %d, %v", n, err)
	}
}
