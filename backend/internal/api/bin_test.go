package api_test

// Disposal, deleting and the 30-day bin. Invented people and things only. TestPurgeRunsAtStart and
// TestAFailingPurgeNeverBreaksHomeOrStart are beside the start, in cmd/inventory.

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/frankandreas/family-inventory/backend/internal/apitest"
	"github.com/frankandreas/family-inventory/backend/internal/db"
	"github.com/frankandreas/family-inventory/backend/internal/files"
)

const day = 24 * time.Hour

type binPage struct{ Things, Attachments []fields }

func binOf(t *testing.T, w *apitest.World, headers apitest.Headers) binPage {
	t.Helper()
	r := w.Get("/api/bin", headers)
	wantStatus(t, r, http.StatusOK)
	var page binPage
	r.Decode(&page)
	return page
}

func restoreThing(w *apitest.World, headers apitest.Headers, thing fields) *apitest.Response {
	return w.Do(http.MethodPost, "/api/bin/things/"+thing["id"].(string)+"/restore", nil, headers, apitest.CSRF)
}

func restoreFile(w *apitest.World, headers apitest.Headers, attachment fields) *apitest.Response {
	return w.Do(http.MethodPost, "/api/bin/attachments/"+attachment["id"].(string)+"/restore", nil, headers, apitest.CSRF)
}

// wantListed compares the ids of a list of the bin, in their order.
func wantListed(t *testing.T, got []fields, want ...fields) {
	t.Helper()
	ids := func(list []fields) []string {
		found := []string{}
		for _, entry := range list {
			found = append(found, entry["id"].(string))
		}
		return found
	}
	if !slices.Equal(ids(got), ids(want)) {
		t.Errorf("in the bin: %v, want %v", ids(got), ids(want))
	}
}

// binnedAt sets since when the thing is in the bin.
func binnedAt(t *testing.T, w *apitest.World, thing fields, at time.Time) {
	t.Helper()
	if _, err := w.DB.Exec("UPDATE things SET deleted_at = ? WHERE id = ?", db.Time{Time: at}, thing["id"]); err != nil {
		t.Fatal(err)
	}
}

func wantRow(t *testing.T, w *apitest.World, table string, entry fields, want bool) {
	t.Helper()
	var n int
	if err := w.DB.QueryRow("SELECT count(*) FROM "+table+" WHERE id = ?", entry["id"]).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if (n == 1) != want {
		t.Errorf("%s: the row of %v is there: %v, want %v", table, entry["id"], n == 1, want)
	}
}

// wantOnDisk: the attachment's file, and its thumbnail if it has one, are there (or neither is).
func wantOnDisk(t *testing.T, attachment fields, want bool) {
	t.Helper()
	id := attachment["id"].(string)
	path, err := files.Path(id)
	if err != nil {
		t.Fatal(err)
	}
	paths := []string{path}
	if attachment["has_thumbnail"] == true {
		thumb, err := files.ThumbPath(id)
		if err != nil {
			t.Fatal(err)
		}
		paths = append(paths, thumb)
	}
	for _, path := range paths {
		if _, err := os.Stat(path); (err == nil) != want {
			t.Errorf("%s: %v, want it there: %v", path, err, want)
		}
	}
}

func wantPurged(t *testing.T, w *apitest.World, now time.Time, want int) {
	t.Helper()
	if n, err := w.Purger.Run(context.Background(), db.Time{Time: now}); err != nil || n != want {
		t.Errorf("purged %d, %v; want %d", n, err, want)
	}
}

func TestDeletedThingVanishesAndComesBackWithItsFiles(t *testing.T) {
	w := apitest.New(t)
	w.SetNow(fixedNow)
	a := w.Login(admin)
	thing := w.CreateThing(a, fields{"name": "Waschmaschine"})
	photo := w.Upload(a, thing, "PHOTO", false)
	wantStatus(t, deleteThing(w, a, thing), http.StatusNoContent)

	wantNames(t, w, a, "")
	if recent := home(t, w, a).Recent; len(recent) != 0 {
		t.Errorf("recent: %v", recent)
	}
	wantStatus(t, w.Get(thingPath(thing), a), http.StatusNotFound)
	wantStatus(t, w.Get(filePath(photo), a), http.StatusNotFound)
	wantStatus(t, w.Get(filePath(photo)+"/thumbnail", a), http.StatusNotFound)

	listed := binOf(t, w, a)
	wantListed(t, listed.Things, thing)
	wantFields(t, listed.Things[0], fields{"deleted_at": "2026-10-30T12:00:00", "purge_on": "2026-11-29T12:00:00"})
	wantListed(t, listed.Attachments) // they go with their thing

	restored := restoreThing(w, a, thing)
	wantStatus(t, restored, http.StatusOK)
	wantFields(t, restored.JSON(), fields{"id": thing["id"], "name": "Waschmaschine"})
	wantFiles(t, w, a, thing, "id", photo["id"].(string))
	wantStatus(t, w.Get(filePath(photo), a), http.StatusOK)
	wantFields(t, w.Get("/api/bin", a).JSON(), fields{"things": []any{}, "attachments": []any{}})
}

func TestDeletedAttachmentGoesToTheBinAndBack(t *testing.T) {
	w := apitest.New(t)
	w.SetNow(fixedNow)
	a := w.Login(admin)
	thing := w.CreateThing(a, fields{"name": "Mixer"})
	manual := w.Upload(a, thing, "MANUAL", true)
	wantStatus(t, deleteFile(w, a, manual), http.StatusNoContent)
	wantStatus(t, w.Get(filePath(manual), a), http.StatusNotFound)
	wantFiles(t, w, a, thing, "id")

	listed := binOf(t, w, a).Attachments
	wantListed(t, listed, manual)
	wantFields(t, listed[0], fields{
		"thing_id": thing["id"], "thing_name": "Mixer",
		"deleted_at": "2026-10-30T12:00:00", "purge_on": "2026-11-29T12:00:00",
	})

	restored := restoreFile(w, a, manual)
	wantStatus(t, restored, http.StatusOK)
	wantFields(t, restored.JSON(), manual)
	wantStatus(t, w.Get(filePath(manual), a), http.StatusOK)
}

func TestAttachmentOfADeletedThingCannotBeRestoredAlone(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	thing := w.CreateThing(a, fields{"name": "Mixer"})
	manual := w.Upload(a, thing, "MANUAL", true)
	wantStatus(t, deleteFile(w, a, manual), http.StatusNoContent)
	wantStatus(t, deleteThing(w, a, thing), http.StatusNoContent)
	wantError(t, restoreFile(w, a, manual), 409, "thing_in_bin")
	// Restoring the thing leaves the separately deleted manual in the bin
	wantStatus(t, restoreThing(w, a, thing), http.StatusOK)
	wantListed(t, binOf(t, w, a).Attachments, manual)
}

func TestDisposeWithTheFlagBinsPhotosAndManualsButKeepsReceipts(t *testing.T) {
	w := apitest.New(t)
	w.SetNow(fixedNow)
	a := w.Login(admin)
	thing := w.CreateThing(a, fields{"name": "Toaster"})
	photo := w.Upload(a, thing, "PHOTO", false)
	manual := w.Upload(a, thing, "MANUAL", true)
	receipt := w.Upload(a, thing, "RECEIPT", true)
	other := w.Upload(a, thing, "OTHER", true)
	wantStatus(t, setCover(w, a, thing, photo["id"]), http.StatusOK)

	r := dispose(w, a, thing, fields{"disposed_on": "2026-10-01", "remove_manuals_and_photos": true})
	wantStatus(t, r, http.StatusOK)
	wantFields(t, r.JSON(), fields{"disposed_on": "2026-10-01", "cover_id": nil}) // the cover went to the bin
	wantFiles(t, w, a, thing, "id", receipt["id"].(string), other["id"].(string))
	wantListed(t, binOf(t, w, a).Attachments, photo, manual)

	// Restoring the photo doesn't make it the cover again
	wantStatus(t, restoreFile(w, a, photo), http.StatusOK)
	wantFields(t, getThing(t, w, a, thing), fields{"cover_id": nil})
}

// The files go one after the other, as the bin shows them: the last one first.
func TestFilesOfADisposedThingAreBinnedInTurn(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	thing := w.CreateThing(a, fields{"name": "Toaster"})
	photo := w.Upload(a, thing, "PHOTO", false)
	manual := w.Upload(a, thing, "MANUAL", true)
	second := w.Upload(a, thing, "PHOTO", false)
	wantStatus(t, dispose(w, a, thing, fields{"disposed_on": "2026-10-01", "remove_manuals_and_photos": true}), 200)
	wantListed(t, binOf(t, w, a).Attachments, second, manual, photo)
}

func TestDisposeWithoutTheFlagKeepsTheFilesAndPatchUndoesIt(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	thing := w.CreateThing(a, fields{"name": "Toaster"})
	photo := w.Upload(a, thing, "PHOTO", false)
	wantStatus(t, dispose(w, a, thing, fields{"disposed_on": "2026-10-01", "remove_manuals_and_photos": false}),
		http.StatusOK)
	wantFields(t, getThing(t, w, a, thing), fields{"disposed_on": "2026-10-01"})
	wantFiles(t, w, a, thing, "id", photo["id"].(string))
	wantFields(t, patched(t, w, a, thing, fields{"disposed_on": nil}), fields{"disposed_on": nil})
}

func TestDeletingTheCoverPhotoClearsTheCover(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	thing := w.CreateThing(a, fields{"name": "Velo"})
	photo := w.Upload(a, thing, "PHOTO", false)
	wantStatus(t, setCover(w, a, thing, photo["id"]), http.StatusOK)
	wantStatus(t, deleteFile(w, a, photo), http.StatusNoContent)
	wantFields(t, getThing(t, w, a, thing), fields{"cover_id": nil})
	wantFields(t, w.Get("/api/things", a).List()[0], fields{"cover_id": nil})
	wantStatus(t, restoreFile(w, a, photo), http.StatusOK)
	wantFields(t, getThing(t, w, a, thing), fields{"cover_id": nil})
}

func TestChildDeletingAHouseholdThingIsRefusedHiddenOneIsNotFound(t *testing.T) {
	w := apitest.New(t)
	a, kim := w.Login(admin), w.AddPerson("Kim", "")
	household := w.CreateThing(a, fields{"name": "Waschmaschine"})
	hidden := w.CreateThing(a, fields{"name": "Tresor", "visibility": "PARENTS"})
	wantError(t, deleteThing(w, kim, household), 403, "parents_only")
	wantStatus(t, deleteThing(w, kim, hidden), http.StatusNotFound)
	wantStatus(t, deleteThing(w, kim, fields{"id": "00000000-0000-0000-0000-000000000000"}), http.StatusNotFound)
	wantStatus(t, dispose(w, kim, household, fields{"disposed_on": "2026-10-01", "remove_manuals_and_photos": false}),
		http.StatusForbidden)
	wantStatus(t, w.Get(thingPath(household), a), http.StatusOK)
}

func TestChildDeletesOwnThingAndSeesItInTheirBin(t *testing.T) {
	w := apitest.New(t)
	a, kim := w.Login(admin), w.AddPerson("Kim", "")
	mine := w.CreateThing(kim, fields{"name": "Velo", "owner_id": idOf(w, kim)})
	wantStatus(t, deleteThing(w, kim, mine), http.StatusNoContent)
	wantListed(t, binOf(t, w, kim).Things, mine)
	wantListed(t, binOf(t, w, a).Things, mine)
}

func TestTheBinListsOnlyWhatTheViewerCouldChange(t *testing.T) {
	w := apitest.New(t)
	a, kim, noa := w.Login(admin), w.AddPerson("Kim", ""), w.AddPerson("Noa", "")
	parents := w.CreateThing(a, fields{"name": "Tresor", "visibility": "PARENTS"})
	household := w.CreateThing(a, fields{"name": "Waschmaschine"})
	mine := w.CreateThing(kim, fields{"name": "Velo", "owner_id": idOf(w, kim)})
	for i, thing := range []fields{parents, household, mine} {
		w.SetNow(fixedNow.Add(time.Duration(i) * time.Minute))
		wantStatus(t, deleteThing(w, a, thing), http.StatusNoContent)
	}
	wantListed(t, binOf(t, w, a).Things, mine, household, parents) // newest first
	// Kim sees her own thing, not the household's (visible, but not hers to change) and not the parents'
	wantListed(t, binOf(t, w, kim).Things, mine)
	wantListed(t, binOf(t, w, noa).Things)
	// What is not theirs can't be restored either: not found
	wantError(t, restoreThing(w, kim, parents), 404, "thing_not_found")
	wantError(t, restoreThing(w, kim, household), 404, "thing_not_found")
	wantError(t, restoreThing(w, noa, mine), 404, "thing_not_found")
}

func TestChildDeletingAParentsReceiptIsRefusedButOwnFilesWork(t *testing.T) {
	w := apitest.New(t)
	a, kim := w.Login(admin), w.AddPerson("Kim", "")
	thing := w.CreateThing(a, fields{"name": "Velo", "owner_id": idOf(w, kim)})
	patched(t, w, a, thing, fields{"price_public": true})
	receipt := w.Upload(a, thing, "RECEIPT", true)
	wantError(t, deleteFile(w, kim, receipt), 403, "parents_only")
	wantStatus(t, deleteFile(w, kim, w.Upload(kim, thing, "RECEIPT", true)), http.StatusNoContent)
	wantStatus(t, deleteFile(w, kim, w.Upload(a, thing, "PHOTO", false)), http.StatusNoContent)
}

func TestAChildCannotDeleteFilesOfAThingTheyOnlySee(t *testing.T) {
	w := apitest.New(t)
	a, kim := w.Login(admin), w.AddPerson("Kim", "")
	thing := w.CreateThing(a, fields{"name": "Waschmaschine"})
	wantStatus(t, deleteFile(w, kim, w.Upload(a, thing, "PHOTO", false)), http.StatusForbidden)
	wantStatus(t, deleteFile(w, kim, w.Upload(a, thing, "RECEIPT", true)), http.StatusNotFound) // hidden receipt
}

func TestTheBinNeverListsReceiptsToThoseWhoCouldNotSeeThem(t *testing.T) {
	w := apitest.New(t)
	a, kim, outside := w.Login(admin), w.AddPerson("Kim", ""), apitest.Outside(admin)
	thing := w.CreateThing(a, fields{"name": "Velo", "owner_id": idOf(w, kim)}) // switch off
	receipt := w.Upload(a, thing, "RECEIPT", true)
	photo := w.Upload(a, thing, "PHOTO", false)
	w.SetNow(fixedNow)
	wantStatus(t, deleteFile(w, a, receipt), http.StatusNoContent)
	w.SetNow(fixedNow.Add(time.Minute))
	wantStatus(t, deleteFile(w, a, photo), http.StatusNoContent)
	wantListed(t, binOf(t, w, a).Attachments, photo, receipt) // newest first
	wantListed(t, binOf(t, w, kim).Attachments, photo)
	wantListed(t, binOf(t, w, outside).Attachments, photo)
	wantError(t, restoreFile(w, kim, receipt), 404, "attachment_not_found")
	wantError(t, restoreFile(w, outside, receipt), 404, "attachment_not_found")
	wantStatus(t, restoreFile(w, outside, photo), http.StatusOK)
}

func TestPurgeAtDay31RemovesRowsAndFilesAtDay29KeepsThem(t *testing.T) {
	w := apitest.New(t)
	w.SetNow(fixedNow)
	a := w.Login(admin)
	thing := w.CreateThing(a, fields{"name": "Waschmaschine", "fields": []fields{{"label": "Farbe", "value": "Rot"}}})
	photo := w.Upload(a, thing, "PHOTO", false)
	kept := w.CreateThing(a, fields{"name": "Mixer"})
	manual, keptManual := w.Upload(a, kept, "MANUAL", true), w.Upload(a, kept, "MANUAL", true)
	wantStatus(t, deleteThing(w, a, thing), http.StatusNoContent)
	wantStatus(t, deleteFile(w, a, manual), http.StatusNoContent)

	wantPurged(t, w, fixedNow.Add(29*day), 0)
	wantOnDisk(t, photo, true)
	wantOnDisk(t, manual, true)

	wantPurged(t, w, fixedNow.Add(31*day), 3) // the thing, its photo, the manual
	wantRow(t, w, "things", thing, false)
	wantRow(t, w, "attachments", photo, false)
	wantRow(t, w, "attachments", manual, false)
	wantOnDisk(t, photo, false)
	wantOnDisk(t, manual, false)
	wantRow(t, w, "things", kept, true)
	// What was never in the bin stays, and nothing of the thing is left
	wantRow(t, w, "attachments", keptManual, true)
	wantOnDisk(t, keptManual, true)
	var left int
	if err := w.DB.QueryRow("SELECT count(*) FROM thing_fields").Scan(&left); err != nil || left != 0 {
		t.Errorf("%d custom fields left, %v", left, err)
	}
}

func TestHomePurgesAtMostOnceAnHour(t *testing.T) {
	w := apitest.New(t)
	w.SetNow(fixedNow)
	a := w.Login(admin)
	old, later := w.CreateThing(a, fields{"name": "Alt"}), w.CreateThing(a, fields{"name": "Spaeter"})
	for _, thing := range []fields{old, later} {
		wantStatus(t, deleteThing(w, a, thing), http.StatusNoContent)
	}
	binnedAt(t, w, old, fixedNow.Add(-31*day))
	home(t, w, a)
	wantRow(t, w, "things", old, false)
	binnedAt(t, w, later, fixedNow.Add(-31*day))

	w.SetNow(fixedNow.Add(30 * time.Minute))
	home(t, w, a)
	wantRow(t, w, "things", later, true)
	w.SetNow(fixedNow.Add(61 * time.Minute))
	home(t, w, a)
	wantRow(t, w, "things", later, false)
}

func TestDeletingTwiceOrRestoringALiveThingIsNotFound(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	thing := w.CreateThing(a, fields{"name": "Mixer"})
	wantStatus(t, restoreThing(w, a, thing), http.StatusNotFound)
	wantStatus(t, deleteThing(w, a, thing), http.StatusNoContent)
	wantStatus(t, deleteThing(w, a, thing), http.StatusNotFound)
}

func TestOneFileThatCannotBeRemovedDoesNotStopThePurge(t *testing.T) {
	w := apitest.New(t)
	w.SetNow(fixedNow)
	a := w.Login(admin)
	var things, photos []fields
	for _, name := range []string{"Eins", "Zwei"} {
		thing := w.CreateThing(a, fields{"name": name})
		things, photos = append(things, thing), append(photos, w.Upload(a, thing, "PHOTO", false))
		wantStatus(t, deleteThing(w, a, thing), http.StatusNoContent)
	}
	w.Purger.RemoveFile = func(id string) error {
		if id == photos[0]["id"] {
			return os.ErrPermission
		}
		return files.Remove(id)
	}
	var logged bytes.Buffer
	w.Purger.Log = slog.New(slog.NewTextHandler(&logged, nil))
	wantPurged(t, w, fixedNow.Add(31*day), 4)
	wantRow(t, w, "things", things[1], false)
	wantOnDisk(t, photos[1], false)
	if got := logged.String(); strings.Count(got, "\n") != 1 || !strings.Contains(got, photos[0]["id"].(string)) {
		t.Errorf("logged %q, want one line with the attachment's id", got)
	}
}

// --- More cases -------------------------------------------------------------------------------------------------------

func TestUpdatedAtMovesWithRestoringAndALostCover(t *testing.T) {
	w := apitest.New(t)
	w.SetNow(fixedNow)
	a := w.Login(admin)
	thing := w.CreateThing(a, fields{"name": "Velo"})
	cover, other := w.Upload(a, thing, "PHOTO", false), w.Upload(a, thing, "PHOTO", false)
	wantStatus(t, setCover(w, a, thing, cover["id"]), http.StatusOK)
	for _, step := range []struct {
		what   string
		change func() *apitest.Response
		moves  bool
	}{
		{"binning another file", func() *apitest.Response { return deleteFile(w, a, other) }, false},
		{"restoring it", func() *apitest.Response { return restoreFile(w, a, other) }, false},
		{"binning the cover", func() *apitest.Response { return deleteFile(w, a, cover) }, true},
		{"restoring the thing", func() *apitest.Response {
			wantStatus(t, deleteThing(w, a, thing), http.StatusNoContent)
			w.SetNow(w.Now().Add(time.Minute))
			return restoreThing(w, a, thing)
		}, true},
	} {
		want := getThing(t, w, a, thing)["updated_at"]
		w.SetNow(w.Now().Add(time.Minute))
		if r := step.change(); r.Status >= 300 {
			t.Fatalf("%s: %d %s", step.what, r.Status, r.Body)
		}
		if step.moves {
			want = w.Now().Format("2006-01-02T15:04:05")
		}
		if got := getThing(t, w, a, thing)["updated_at"]; got != want {
			t.Errorf("%s: updated_at %v, want %v", step.what, got, want)
		}
	}
}

// Who can't see a file outside the bin gets the answer for one that isn't there, also while its thing is in the bin.
func TestAHiddenFileInTheBinAnswersLikeAnAbsentOne(t *testing.T) {
	w := apitest.New(t)
	a, kim, noa := w.Login(admin), w.AddPerson("Kim", ""), w.AddPerson("Noa", "")
	outside := apitest.Outside(admin)
	thing := w.CreateThing(a, fields{"name": "Velo", "owner_id": idOf(w, kim), "visibility": "PARENTS"})
	receipt, manual := w.Upload(a, thing, "RECEIPT", true), w.Upload(a, thing, "MANUAL", true)
	live := w.Upload(a, thing, "MANUAL", true)
	for _, attachment := range []fields{receipt, manual} {
		wantStatus(t, deleteFile(w, a, attachment), http.StatusNoContent)
	}
	check := func(thingInBin bool) {
		t.Helper()
		wantError(t, restoreFile(w, a, fields{"id": "nope"}), 404, "attachment_not_found")
		wantError(t, restoreFile(w, a, live), 404, "attachment_not_found") // not in the bin itself
		wantError(t, restoreFile(w, kim, receipt), 404, "attachment_not_found")
		wantError(t, restoreFile(w, outside, receipt), 404, "attachment_not_found")
		wantError(t, restoreFile(w, noa, manual), 404, "attachment_not_found")
		if thingInBin {
			for _, headers := range []apitest.Headers{a, kim, outside} {
				wantError(t, restoreFile(w, headers, manual), 409, "thing_in_bin")
			}
		}
	}
	check(false)
	// The switch shows receipts to the family, never outside
	patched(t, w, a, thing, fields{"price_public": true})
	wantError(t, restoreFile(w, outside, receipt), 404, "attachment_not_found")
	wantListed(t, binOf(t, w, outside).Attachments, manual)
	patched(t, w, a, thing, fields{"price_public": false})
	wantStatus(t, deleteThing(w, a, thing), http.StatusNoContent)
	check(true)
}

func TestWhatIsInTheBinForExactly30DaysStays(t *testing.T) {
	w := apitest.New(t)
	w.SetNow(fixedNow)
	a := w.Login(admin)
	thing := w.CreateThing(a, fields{"name": "Mixer"})
	manual := w.Upload(a, w.CreateThing(a, fields{"name": "Herd"}), "MANUAL", true)
	wantStatus(t, deleteThing(w, a, thing), http.StatusNoContent)
	wantStatus(t, deleteFile(w, a, manual), http.StatusNoContent)
	wantPurged(t, w, fixedNow.Add(30*day), 0)
	wantPurged(t, w, fixedNow.Add(30*day+time.Microsecond), 2)
}

func TestHomeWaitsNeitherForThePurgeNorForItsFiles(t *testing.T) {
	w := apitest.New(t)
	w.SetNow(fixedNow)
	a := w.Login(admin)
	w.CreateThing(a, fields{"name": "Velo"})
	thing := w.CreateThing(a, fields{"name": "Alt"})
	photo := w.Upload(a, thing, "PHOTO", false)
	wantStatus(t, deleteThing(w, a, thing), http.StatusNoContent)
	binnedAt(t, w, thing, fixedNow.Add(-31*day))

	removing, release, removed := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	w.Purger.InBackground = true
	w.Purger.RemoveFile = func(id string) error {
		close(removing)
		<-release
		err := files.Remove(id)
		removed <- err
		return err
	}
	answer := make(chan *apitest.Response, 1)
	go func() { answer <- w.Get("/api/home", a) }()
	select {
	case r := <-answer:
		wantStatus(t, r, http.StatusOK)
	case <-time.After(5 * time.Second):
		t.Error("the start page waits for the purge")
	}
	select {
	case <-removing:
	case <-time.After(5 * time.Second):
		t.Fatal("the purge never came to the files")
	}
	wantListedMeanwhile(t, w, a, "Velo") // the database is free while files are removed
	close(release)
	select {
	case err := <-removed:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the purge never removed the file")
	}
	wantRow(t, w, "things", thing, false)
	wantOnDisk(t, photo, false)
}

func TestRequestsAtTheSameMomentPurgeOnce(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	thing := w.CreateThing(a, fields{"name": "Alt"})
	wantStatus(t, deleteThing(w, a, thing), http.StatusNoContent)
	binnedAt(t, w, thing, fixedNow.Add(-31*day))
	// Every try fails, and is logged
	if _, err := w.DB.Exec("CREATE TRIGGER stays BEFORE DELETE ON things BEGIN SELECT RAISE(ABORT, 'boom'); END"); err != nil {
		t.Fatal(err)
	}
	var logged bytes.Buffer
	w.Purger.Log = slog.New(slog.NewTextHandler(&logged, nil))
	var all sync.WaitGroup
	for range 10 {
		all.Go(func() { w.Purger.IfDue(context.Background(), db.Time{Time: fixedNow}) })
	}
	all.Wait()
	if n := strings.Count(logged.String(), "boom"); n != 1 {
		t.Errorf("purged %d times, want once: %s", n, &logged)
	}
}

// In the background nobody else would catch it: it would end the whole app.
func TestAPanickingPurgeIsOnlyLogged(t *testing.T) {
	w := apitest.New(t)
	w.SetNow(fixedNow)
	a := w.Login(admin)
	thing := w.CreateThing(a, fields{"name": "Alt"})
	w.Upload(a, thing, "MANUAL", true)
	wantStatus(t, deleteThing(w, a, thing), http.StatusNoContent)
	w.Purger.RemoveFile = func(string) error { panic(errors.New("oops")) }
	var logged bytes.Buffer
	w.Purger.Log = slog.New(slog.NewTextHandler(&logged, nil))
	w.Purger.IfDue(context.Background(), db.Time{Time: fixedNow.Add(31 * day)})
	// Its type and where, never its value
	if got := logged.String(); !strings.Contains(got, "*errors.errorString") || strings.Contains(got, "oops") {
		t.Errorf("logged %q", got)
	}
}
