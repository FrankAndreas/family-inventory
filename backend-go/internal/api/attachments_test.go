package api_test

// Photos, manuals, receipts and warranties attached to things (spec: "Who sees what"). Every picture and file here is
// made up, no real photos or receipts.

import (
	"bytes"
	"context"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/frankandreas/family-hub/go/pictures"

	"github.com/frankandreas/family-inventory/backend/internal/apitest"
	"github.com/frankandreas/family-inventory/backend/internal/attachments"
	"github.com/frankandreas/family-inventory/backend/internal/files"
	"github.com/frankandreas/family-inventory/backend/internal/files/filestest"
)

func TestMain(m *testing.M) {
	if err := pictures.Start(); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

func filePath(attachment fields) string { return "/api/attachments/" + attachment["id"].(string) }

func patchKind(w *apitest.World, headers apitest.Headers, attachment fields, kind string) *apitest.Response {
	return w.Do(http.MethodPatch, filePath(attachment), fields{"kind": kind}, headers, apitest.CSRF)
}

func deleteFile(w *apitest.World, headers apitest.Headers, attachment fields) *apitest.Response {
	return w.Do(http.MethodDelete, filePath(attachment), nil, headers, apitest.CSRF)
}

func setCover(w *apitest.World, headers apitest.Headers, thing fields, coverID any) *apitest.Response {
	return patch(w, headers, thing, fields{"cover_id": coverID})
}

func pdfNamed(name string) apitest.File {
	return apitest.File{Name: name, ContentType: "application/pdf", Data: apitest.PDF}
}

// sent is the attachment of an upload that the app takes.
func sent(t *testing.T, w *apitest.World, headers apitest.Headers, thing fields, kind string, f apitest.File) fields {
	t.Helper()
	r := w.SendFile(headers, thing, kind, f)
	wantStatus(t, r, http.StatusCreated)
	return r.JSON()
}

// stored is the file of a path, which must be a JPEG without metadata.
func stored(t *testing.T, w *apitest.World, headers apitest.Headers, path string) (img image.Image, size int) {
	t.Helper()
	r := w.Get(path, headers)
	wantStatus(t, r, http.StatusOK)
	if got := r.Header.Get("Content-Type"); got != "image/jpeg" {
		t.Errorf("%s: served as %q", path, got)
	}
	if bytes.Contains(r.Body, []byte("Exif")) {
		t.Errorf("%s holds metadata", path)
	}
	img, format, err := image.Decode(bytes.NewReader(r.Body))
	if err != nil || format != "jpeg" {
		t.Fatalf("%s: %q, %v", path, format, err)
	}
	return img, len(r.Body)
}

// wantSize allows a pixel of difference: Pillow and libvips round their own way.
func wantSize(t *testing.T, img image.Image, width, height int) {
	t.Helper()
	got := img.Bounds().Size()
	if d := got.Sub(image.Pt(width, height)); d.X < -1 || d.X > 1 || d.Y < -1 || d.Y > 1 {
		t.Errorf("size %v, want %dx%d", got, width, height)
	}
}

// filesOf are the attachments the viewer gets with the thing: one key of each.
func filesOf(t *testing.T, w *apitest.World, headers apitest.Headers, thing fields, key string) []string {
	t.Helper()
	found := []string{}
	for _, a := range getThing(t, w, headers, thing)["attachments"].([]any) {
		found = append(found, a.(fields)[key].(string))
	}
	return found
}

func wantFiles(t *testing.T, w *apitest.World, headers apitest.Headers, thing fields, key string, want ...string) {
	t.Helper()
	if got := filesOf(t, w, headers, thing, key); !slices.Equal(got, want) {
		t.Errorf("attachments %v, want %v", got, want)
	}
}

// wantNothingOnDisk: no file and no thumbnail, finished or not.
func wantNothingOnDisk(t *testing.T, w *apitest.World) {
	t.Helper()
	for _, folder := range []string{"files", "thumbs"} {
		entries, err := os.ReadDir(filepath.Join(w.DataDir, folder))
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		for _, e := range entries {
			t.Errorf("left behind: %s/%s", folder, e.Name())
		}
	}
}

func testdata(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func pngFile(t *testing.T, width, height int) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := png.Encode(&out, apitest.Picture(width, height)); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// turnedPhoto is a 40x20 JPEG with a camera's metadata: turned by 90° (orientation 6), made by "Beispiel-Kamera".
func turnedPhoto() []byte {
	const camera = "Beispiel-Kamera\x00"
	exif := []byte("Exif\x00\x00MM\x00\x2a\x00\x00\x00\x08\x00\x02")
	exif = append(exif, 0x01, 0x0f, 0, 2, 0, 0, 0, byte(len(camera)), 0, 0, 0, 38) // Make: text at 38, after the entries
	exif = append(exif, 0x01, 0x12, 0, 3, 0, 0, 0, 1, 0, 6, 0, 0)                  // Orientation: 6
	exif = append(append(exif, 0, 0, 0, 0), camera...)
	plain := apitest.JPEG(40, 20)
	out := append([]byte{}, plain[:2]...)
	out = append(out, 0xff, 0xe1)
	out = binary.BigEndian.AppendUint16(out, uint16(len(exif)+2))
	return append(append(out, exif...), plain[2:]...)
}

// pngHeader is a PNG that claims to be width × height: a small file that would unpack into a giant picture.
func pngHeader(t *testing.T, width, height uint32) []byte {
	t.Helper()
	data := pngFile(t, 8, 8)
	binary.BigEndian.PutUint32(data[16:], width) // IHDR: after the signature, its length and its name
	binary.BigEndian.PutUint32(data[20:], height)
	binary.BigEndian.PutUint32(data[29:], crc32.ChecksumIEEE(data[12:29]))
	return data
}

// --- What is stored --------------------------------------------------------------------------------------------------

func TestRotatedPhonePhotoStoredUprightWithoutMetadata(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	thing := w.CreateThing(a, fields{"name": "Velo"})
	photo := turnedPhoto()
	if !bytes.Contains(photo, []byte("Beispiel-Kamera")) {
		t.Fatal("the photo has no metadata to lose")
	}
	body := sent(t, w, a, thing, "PHOTO", apitest.File{Name: "IMG_0001.jpg", ContentType: "image/jpeg", Data: photo})
	wantFields(t, body, fields{
		"kind": "PHOTO", "content_type": "image/jpeg", "has_thumbnail": true, "filename": "IMG_0001.jpg",
		"uploaded_by": idOf(w, a),
	})
	img, size := stored(t, w, a, filePath(body))
	wantSize(t, img, 20, 40)
	wantFields(t, body, fields{"size": size})
	if bytes.Contains(w.Get(filePath(body), a).Body, []byte("Beispiel-Kamera")) {
		t.Error("the camera is still in the file")
	}
}

func TestPngBecomesJpegWithThumbnail(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	thing := w.CreateThing(a, fields{"name": "Lampe"})
	body := sent(t, w, a, thing, "PHOTO", apitest.File{
		Name: "lampe.png", ContentType: "image/png", Data: pngFile(t, 3200, 1000),
	})
	wantFields(t, body, fields{"content_type": "image/jpeg", "filename": "lampe.jpg"})
	img, _ := stored(t, w, a, filePath(body))
	wantSize(t, img, 1600, 500)
	thumb, _ := stored(t, w, a, filePath(body)+"/thumbnail")
	wantSize(t, thumb, 320, 100)
	// Stored under the id only, never under the uploaded name
	for _, path := range []string{"files/" + body["id"].(string), "thumbs/" + body["id"].(string) + ".jpg"} {
		if info, err := os.Stat(filepath.Join(w.DataDir, path)); err != nil || !info.Mode().IsRegular() {
			t.Errorf("%s: %v", path, err)
		}
	}
}

func TestHeicAndWebpBecomeJpeg(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	thing := w.CreateThing(a, fields{"name": "Kamera"})
	for _, c := range []struct {
		name, sample  string
		width, height int
	}{{"bild.heic", "heic.heic", 300, 200}, {"bild.webp", "webp.webp", 64, 32}} {
		body := sent(t, w, a, thing, "PHOTO", apitest.File{
			Name: c.name, ContentType: "application/octet-stream", Data: testdata(t, c.sample),
		})
		wantFields(t, body, fields{"content_type": "image/jpeg", "has_thumbnail": true})
		img, _ := stored(t, w, a, filePath(body))
		wantSize(t, img, c.width, c.height)
	}
}

func TestPdfKeptAsItIsWithoutThumbnail(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	thing := w.CreateThing(a, fields{"name": "Waschmaschine"})
	body := w.Upload(a, thing, "MANUAL", true)
	wantFields(t, body, fields{"content_type": "application/pdf", "has_thumbnail": false, "size": len(apitest.PDF)})
	got := w.Get(filePath(body), a)
	wantStatus(t, got, http.StatusOK)
	if !bytes.Equal(got.Body, apitest.PDF) || got.Header.Get("Content-Type") != "application/pdf" {
		t.Errorf("served %d bytes as %q", len(got.Body), got.Header.Get("Content-Type"))
	}
	wantError(t, w.Get(filePath(body)+"/thumbnail", a), 404, "attachment_not_found")
}

func TestUnreadableFilesRefused(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	thing := w.CreateThing(a, fields{"name": "Drucker"})
	for _, f := range []apitest.File{
		{Name: "notiz.txt", ContentType: "text/plain", Data: []byte("nur Text")},
		// Claims to be a PDF, isn't one
		{Name: "x.pdf", ContentType: "application/pdf", Data: []byte("nur Text")},
		// A picture cut off on copying
		{Name: "kaputt.jpg", ContentType: "image/jpeg", Data: apitest.JPEG(200, 200)[:300]},
		// A picture format that isn't a photo's (GIF)
		{Name: "anim.gif", ContentType: "image/gif", Data: testdata(t, "gif_two_frames.gif")},
	} {
		wantError(t, w.SendFile(a, thing, "PHOTO", f), 400, "file_unreadable")
	}
	wantFiles(t, w, a, thing, "id")
}

func TestDecompressionBombRefused(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	thing := w.CreateThing(a, fields{"name": "Poster"})
	bomb := pngHeader(t, 20_000, 20_000)
	if len(bomb) >= 1000 {
		t.Fatalf("the bomb has %d bytes", len(bomb))
	}
	wantError(t, w.SendFile(a, thing, "PHOTO", apitest.File{Name: "bombe.png", ContentType: "image/png", Data: bomb}),
		400, "file_unreadable")
}

func TestFileOver25MbRefused(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	thing := w.CreateThing(a, fields{"name": "Fernseher"})
	for _, size := range []int{
		files.MaxBytes + 1,              // the form is still within the limit of a request
		len(apitest.PDF) + 26*1024*1024, // the request is over it too
	} {
		big := pdfNamed("gross.pdf")
		big.Data = append(slices.Clone(apitest.PDF), make([]byte, size-len(apitest.PDF))...)
		wantError(t, w.SendFile(a, thing, "MANUAL", big), 413, "file_too_large")
	}
	wantFiles(t, w, a, thing, "id")
	wantNothingOnDisk(t, w)
	most := pdfNamed("gerade_noch.pdf")
	most.Data = append(slices.Clone(apitest.PDF), make([]byte, files.MaxBytes-len(apitest.PDF))...)
	wantFields(t, sent(t, w, a, thing, "MANUAL", most), fields{"size": files.MaxBytes})
}

func TestFileHeadersAndShownName(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	thing := w.CreateThing(a, fields{"name": "Herd"})
	body := sent(t, w, a, thing, "MANUAL", pdfNamed("..\\..\\Anleitung \"Herd\"\r\n.pdf"))
	if name := body["filename"].(string); strings.ContainsAny(name, "\\/\r") || !strings.HasSuffix(name, ".pdf") {
		t.Errorf("filename %q", name)
	}
	got := w.Get(filePath(body), a)
	disposition := got.Header.Get("Content-Disposition")
	if !strings.HasPrefix(disposition, "inline;") || strings.ContainsAny(disposition, "\r\n") {
		t.Errorf("Content-Disposition %q", disposition)
	}
	wantFileHeaders(t, got)
	plain := w.Upload(a, thing, "MANUAL", true)
	if got := w.Get(filePath(plain), a).Header.Get("Content-Disposition"); got != `inline; filename="beleg.pdf"` {
		t.Errorf("Content-Disposition %q", got)
	}
}

func wantFileHeaders(t *testing.T, r *apitest.Response) {
	t.Helper()
	if got := r.Header.Get("Cache-Control"); got != "private" {
		t.Errorf("Cache-Control %q", got)
	}
	if got := r.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options %q", got)
	}
}

func TestUnknownKindAndAttachment(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	thing := w.CreateThing(a, fields{"name": "Tisch"})
	wantStatus(t, w.SendFile(a, thing, "FOTO", pdfNamed("x.pdf")), http.StatusUnprocessableEntity)
	nope := fields{"id": "nope"}
	wantError(t, w.Get(filePath(nope), a), 404, "attachment_not_found")
	wantError(t, w.Get(filePath(nope)+"/thumbnail", a), 404, "attachment_not_found")
	wantError(t, patchKind(w, a, nope, "MANUAL"), 404, "attachment_not_found")
}

// --- Who may upload --------------------------------------------------------------------------------------------------

func TestUploadNeedsTheRightToChange(t *testing.T) {
	w := apitest.New(t)
	a, c := w.Login(admin), w.AddPerson("Kim", "")
	b := w.AddPerson("Robin", "PARENT")
	kimID := idOf(w, c)
	household := w.CreateThing(a, fields{"name": "Waschmaschine", "visibility": "ALL"})
	wantError(t, w.SendFile(c, household, "MANUAL", pdfNamed("x.pdf")), 403, "parents_only")
	hidden := w.CreateThing(b, fields{"name": "Geschenk", "owner_id": idOf(w, b), "visibility": "ONLY_ME"})
	wantError(t, w.SendFile(a, hidden, "MANUAL", pdfNamed("x.pdf")), 404, "thing_not_found")
	// A child on their own thing, also one a parent added, and also a receipt
	own := w.CreateThing(a, fields{"name": "Lego", "owner_id": kimID})
	wantFields(t, w.Upload(c, own, "RECEIPT", true), fields{"uploaded_by": kimID})
}

func TestReceiptFromOutsideRefused(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	thing := w.CreateThing(a, fields{"name": "TV"})
	for _, kind := range []string{"RECEIPT", "WARRANTY"} {
		wantError(t, w.SendFile(apitest.Outside(admin), thing, kind, pdfNamed("b.pdf")), 403, "not_from_outside")
	}
	// Photos and manuals are fine from outside
	wantFields(t, w.Upload(apitest.Outside(admin), thing, "PHOTO", false), fields{"kind": "PHOTO"})
	wantFiles(t, w, a, thing, "kind", "PHOTO")
}

// --- Who sees what ---------------------------------------------------------------------------------------------------

func TestReceiptUrlFromOutsideIs404EvenWhenPublic(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	thing := w.CreateThing(a, fields{"name": "TV", "visibility": "ALL", "price_public": true})
	receipt := w.Upload(a, thing, "RECEIPT", true)
	wantStatus(t, w.Get(filePath(receipt), apitest.Outside(admin)), http.StatusNotFound)
	wantStatus(t, w.Get(filePath(receipt), a), http.StatusOK)
}

func TestOutsideThingLeavesReceiptsOut(t *testing.T) {
	w := apitest.New(t)
	a, outside := w.Login(admin), apitest.Outside(admin)
	thing := w.CreateThing(a, fields{"name": "TV", "visibility": "ALL", "price_public": true})
	receipt := w.Upload(a, thing, "RECEIPT", true)
	warranty := w.Upload(a, thing, "WARRANTY", true)
	photo := w.Upload(a, thing, "PHOTO", false)
	wantFiles(t, w, outside, thing, "id", photo["id"].(string))
	// Left out, not even counted from outside
	wantFields(t, getThing(t, w, outside, thing), fields{"receipts_hidden": 0})
	for _, hidden := range []fields{receipt, warranty} {
		wantError(t, w.Get(filePath(hidden), outside), 404, "attachment_not_found")
		wantError(t, patchKind(w, outside, hidden, "OTHER"), 404, "attachment_not_found")
	}
	wantStatus(t, w.Get(filePath(photo), outside), http.StatusOK)
	wantFiles(t, w, a, thing, "id", receipt["id"].(string), warranty["id"].(string), photo["id"].(string))
	wantFields(t, getThing(t, w, a, thing), fields{"receipts_hidden": 0})
}

func TestHiddenThingsFilesAre404(t *testing.T) {
	w := apitest.New(t)
	a, b := w.Login(admin), w.AddPerson("Robin", "PARENT")
	thing := w.CreateThing(b, fields{"name": "Geschenk", "owner_id": idOf(w, b), "visibility": "ONLY_ME"})
	photo := w.Upload(b, thing, "PHOTO", false)
	wantStatus(t, w.Get(filePath(photo)+"/thumbnail", b), http.StatusOK)
	for _, path := range []string{filePath(photo), filePath(photo) + "/thumbnail"} {
		wantError(t, w.Get(path, a), 404, "attachment_not_found")
	}
	wantError(t, patchKind(w, a, photo, "OTHER"), 404, "attachment_not_found")
}

func TestChildSeesOwnReceiptNotGiftReceipt(t *testing.T) {
	w := apitest.New(t)
	a, c := w.Login(admin), w.AddPerson("Kim", "")
	thing := w.CreateThing(a, fields{"name": "Velo", "owner_id": idOf(w, c), "visibility": "ALL"})
	gift := w.Upload(a, thing, "RECEIPT", true)
	wantError(t, w.Get(filePath(gift), c), 404, "attachment_not_found")
	wantFields(t, getThing(t, w, c, thing), fields{"attachments": []any{}, "receipts_hidden": 1})
	own := w.Upload(c, thing, "RECEIPT", true)
	wantStatus(t, w.Get(filePath(own), c), http.StatusOK)
	wantFiles(t, w, c, thing, "id", own["id"].(string))
	wantFields(t, getThing(t, w, c, thing), fields{"receipts_hidden": 1})
	// A child can't change a receipt it doesn't see: it stays as it was
	wantError(t, patchKind(w, c, gift, "PHOTO"), 404, "attachment_not_found")
}

func TestSwitchShowsReceiptsToTheFamily(t *testing.T) {
	w := apitest.New(t)
	a, c := w.Login(admin), w.AddPerson("Kim", "")
	thing := w.CreateThing(a, fields{"name": "Sofa", "visibility": "ALL"})
	receipt := w.Upload(a, thing, "WARRANTY", true)
	manual := w.Upload(a, thing, "MANUAL", true)
	wantFiles(t, w, c, thing, "id", manual["id"].(string))
	patched(t, w, a, thing, fields{"price_public": true})
	wantFiles(t, w, c, thing, "id", receipt["id"].(string), manual["id"].(string))
	wantFields(t, getThing(t, w, c, thing), fields{"receipts_hidden": 0})
	wantStatus(t, w.Get(filePath(receipt), c), http.StatusOK)
}

// --- Changing the kind and the cover ---------------------------------------------------------------------------------

func TestChangeKind(t *testing.T) {
	w := apitest.New(t)
	a, c := w.Login(admin), w.AddPerson("Kim", "")
	thing := w.CreateThing(a, fields{"name": "Waschmaschine"})
	manual := w.Upload(a, thing, "OTHER", true)
	changed := patchKind(w, a, manual, "MANUAL")
	wantStatus(t, changed, http.StatusOK)
	wantFields(t, changed.JSON(), fields{"kind": "MANUAL"})
	// A child sees the household's manual, but doesn't change it
	wantError(t, patchKind(w, c, manual, "OTHER"), 403, "parents_only")
	// From outside, nothing becomes a receipt
	wantError(t, patchKind(w, apitest.Outside(admin), manual, "RECEIPT"), 403, "not_from_outside")
	wantStatus(t, patchKind(w, a, manual, "NOPE"), http.StatusUnprocessableEntity)
	wantFiles(t, w, a, thing, "kind", "MANUAL")
}

func TestCoverMustBeAPhotoOfTheThing(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	thing, other := w.CreateThing(a, fields{"name": "Velo"}), w.CreateThing(a, fields{"name": "Auto"})
	photo := w.Upload(a, thing, "PHOTO", false)
	manual := w.Upload(a, thing, "MANUAL", true)
	elsewhere := w.Upload(a, other, "PHOTO", false)
	for _, wrong := range []any{manual["id"], elsewhere["id"], "nope"} {
		wantError(t, setCover(w, a, thing, wrong), 400, "cover_not_a_photo")
	}
	wantError(t, post(w, a, fields{"name": "Neu", "cover_id": photo["id"]}), 400, "cover_not_a_photo")
	wantFields(t, setCover(w, a, thing, photo["id"]).JSON(), fields{"cover_id": photo["id"]})
	// No longer a photo: no longer the cover
	wantStatus(t, patchKind(w, a, photo, "OTHER"), http.StatusOK)
	wantFields(t, getThing(t, w, a, thing), fields{"cover_id": nil})
	wantStatus(t, patchKind(w, a, photo, "PHOTO"), http.StatusOK)
	wantStatus(t, setCover(w, a, thing, photo["id"]), http.StatusOK)
	wantFields(t, setCover(w, a, thing, nil).JSON(), fields{"cover_id": nil})
}

func TestAPdfIsNeverAPhoto(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	thing := w.CreateThing(a, fields{"name": "Kühlschrank"})
	wantError(t, w.SendFile(a, thing, "PHOTO", pdfNamed("anleitung.pdf")), 400, "photo_not_an_image")
	wantFiles(t, w, a, thing, "id")
	wantNothingOnDisk(t, w)
	manual := w.Upload(a, thing, "MANUAL", true)
	wantError(t, patchKind(w, a, manual, "PHOTO"), 400, "photo_not_an_image")
	wantError(t, setCover(w, a, thing, manual["id"]), 400, "cover_not_a_photo")
	wantFiles(t, w, a, thing, "kind", "MANUAL")
}

// A PDF stored as a photo before photos had to be pictures still can't become the cover.
func TestCoverWithoutAThumbnailIsRefused(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	thing := w.CreateThing(a, fields{"name": "Ofen"})
	manual := w.Upload(a, thing, "MANUAL", true)
	if _, err := w.DB.Exec("UPDATE attachments SET kind = 'PHOTO' WHERE id = ?", manual["id"]); err != nil {
		t.Fatal(err)
	}
	wantError(t, setCover(w, a, thing, manual["id"]), 400, "cover_not_a_photo")
}

// The browser's name is only shown: no folders, no control characters (clients escape those in the form, so they are
// checked here directly), ".jpg" for what is stored as a JPEG, at most 200 characters.
func TestShownNameIsCleaned(t *testing.T) {
	const pdf, jpeg = "application/pdf", "image/jpeg"
	for _, c := range []struct{ name, contentType, want string }{
		{"C:\\Users\\x\\Anleitung \"Herd\"\r\n.pdf", pdf, `Anleitung "Herd".pdf`},
		{"../../etc/passwd", pdf, "passwd.pdf"},
		{"rechnung\u202efdp.exe", pdf, "rechnungfdp.pdf"},
		{"IMG_0001.HEIC", jpeg, "IMG_0001.jpg"},
		{"", jpeg, "datei.jpg"},
		{"..", pdf, "datei.pdf"},
		{".bashrc", pdf, ".bashrc.pdf"},
		{"anleitung.exe", pdf, "anleitung.pdf"},
		{"Anleitung", pdf, "Anleitung.pdf"},
		{"Anleitung.PDF", pdf, "Anleitung.PDF"},
		{strings.Repeat("x", 300) + ".pdf", pdf, strings.Repeat("x", 196) + ".pdf"},
		// Characters are counted, not bytes
		{strings.Repeat("ü", 300) + ".heic", jpeg, strings.Repeat("ü", 196) + ".jpg"},
	} {
		if got := attachments.ShownName(c.name, c.contentType); got != c.want {
			t.Errorf("%q: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestChildCantTurnAParentsReceiptIntoAnOrdinaryFile(t *testing.T) {
	w := apitest.New(t)
	a, c := w.Login(admin), w.AddPerson("Kim", "")
	thing := w.CreateThing(a, fields{"name": "Velo", "owner_id": idOf(w, c), "visibility": "ALL", "price_public": true})
	receipt := w.Upload(a, thing, "RECEIPT", true)
	warranty := w.Upload(a, thing, "WARRANTY", true)
	// The child sees them through the switch, and may change the thing, but not make them ordinary files
	for _, shown := range []fields{receipt, warranty} {
		wantStatus(t, w.Get(filePath(shown), c), http.StatusOK)
		for _, kind := range []string{"OTHER", "PHOTO", "MANUAL"} {
			wantError(t, patchKind(w, c, shown, kind), 403, "parents_only")
		}
	}
	// Between the receipt kinds is fine: still a receipt
	wantFields(t, patchKind(w, c, receipt, "WARRANTY").JSON(), fields{"kind": "WARRANTY"})
	wantStatus(t, patchKind(w, c, receipt, "RECEIPT"), http.StatusOK)
	patched(t, w, a, thing, fields{"price_public": false})
	wantError(t, w.Get(filePath(receipt), c), 404, "attachment_not_found")
	// From outside it stays not found, also as an attempt to change it
	wantError(t, patchKind(w, apitest.Outside(admin), receipt, "OTHER"), 404, "attachment_not_found")
	wantError(t, w.Get(filePath(receipt), apitest.Outside(admin)), 404, "attachment_not_found")
	wantFiles(t, w, a, thing, "kind", "RECEIPT", "WARRANTY")
}

func TestUploaderAndParentsMayTurnAReceiptIntoAFile(t *testing.T) {
	w := apitest.New(t)
	a, c := w.Login(admin), w.AddPerson("Kim", "")
	thing := w.CreateThing(a, fields{"name": "Lego", "owner_id": idOf(w, c)})
	own := w.Upload(c, thing, "RECEIPT", true)
	wantFields(t, patchKind(w, c, own, "MANUAL").JSON(), fields{"kind": "MANUAL"})
	parents := w.Upload(a, thing, "WARRANTY", true)
	wantFields(t, patchKind(w, a, parents, "OTHER").JSON(), fields{"kind": "OTHER"})
}

// --- Not in the Python tests -----------------------------------------------------------------------------------------

// The names and headers the Python backend gave for the same uploads (through FastAPI's TestClient, 2026-12-15).
func TestShownNamesInTheHeader(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	thing := w.CreateThing(a, fields{"name": "Velo"})
	picture := apitest.JPEG(40, 20)
	check := func(sentAs string, r *apitest.Response, name, disposition string) {
		t.Helper()
		wantStatus(t, r, http.StatusCreated)
		wantFields(t, r.JSON(), fields{"filename": name})
		if got := w.Get(filePath(r.JSON()), a).Header.Get("Content-Disposition"); got != disposition {
			t.Errorf("%s: Content-Disposition %q, want %q", sentAs, got, disposition)
		}
	}
	for _, c := range []struct {
		file              apitest.File
		kind              string
		name, disposition string
	}{
		{pdfNamed(`Müller "Beleg".pdf`), "MANUAL", "Müller %22Beleg%22.pdf",
			"inline; filename*=utf-8''M%C3%BCller%20%2522Beleg%2522.pdf"},
		{apitest.File{Name: "📷.jpg", ContentType: "image/jpeg", Data: picture}, "PHOTO", "📷.jpg",
			"inline; filename*=utf-8''%F0%9F%93%B7.jpg"},
		{pdfNamed("a\r\nb.pdf"), "MANUAL", "a%0D%0Ab.pdf", "inline; filename*=utf-8''a%250D%250Ab.pdf"},
		{apitest.File{Name: `C:\fotos\x.heic`, ContentType: "image/heic", Data: picture}, "PHOTO", "x.jpg",
			`inline; filename="x.jpg"`},
	} {
		check(c.file.Name, w.SendFile(a, thing, c.kind, c.file), c.name, c.disposition)
	}
	// Names as other clients write them into the form
	for _, c := range []struct{ parameter, name, disposition string }{
		{`Müller \"Beleg\".pdf`, `Müller "Beleg".pdf`, "inline; filename*=utf-8''M%C3%BCller%20%22Beleg%22.pdf"},
		{`C:\fotos\x.heic`, "x.pdf", `inline; filename="x.pdf"`},
		{"", "datei.pdf", `inline; filename="datei.pdf"`},
		{"a&b+c'(1)~!.pdf", "a&b+c'(1)~!.pdf", "inline; filename*=utf-8''a%26b%2Bc%27%281%29~%21.pdf"},
	} {
		check(c.parameter, w.SendForm(a, thing, "multipart/form-data; boundary=B",
			form(filePart(`; filename="`+c.parameter+`"`), kindPart("MANUAL"))), c.name, c.disposition)
	}
}

// A form with the boundary B.

func form(parts ...string) []byte { return []byte(strings.Join(parts, "") + "--B--\r\n") }

func filePart(parameters string) string {
	return "--B\r\nContent-Disposition: form-data; name=\"file\"" + parameters +
		"\r\nContent-Type: application/pdf\r\n\r\n" + string(apitest.PDF) + "\r\n"
}

func kindPart(kind string) string {
	return "--B\r\nContent-Disposition: form-data; name=\"kind\"\r\n\r\n" + kind + "\r\n"
}

func TestAFormThatLacksSomethingIsRefused(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	thing := w.CreateThing(a, fields{"name": "Velo"})
	const multipartB = "multipart/form-data; boundary=B"
	file := filePart(`; filename="x.pdf"`)
	missing := func(name string) any {
		return fields{"type": "missing", "loc": []any{"body", name}, "msg": "Field required"}
	}
	for _, c := range []struct {
		what, contentType string
		body              []byte
		want              []any
	}{
		{"no kind", multipartB, form(file), []any{missing("kind")}},
		{"an empty kind", multipartB, form(file, kindPart("")), []any{missing("kind")}},
		{"no file", multipartB, form(kindPart("MANUAL")), []any{missing("file")}},
		{"not a form", "application/json", []byte(`{"kind":"MANUAL"}`), []any{missing("kind"), missing("file")}},
		{"an unknown kind", multipartB, form(kindPart("FOTO"), file), []any{fields{
			"type": "enum", "loc": []any{"body", "kind"},
			"msg": "Input should be 'PHOTO', 'MANUAL', 'RECEIPT', 'WARRANTY' or 'OTHER'",
		}}},
	} {
		t.Run(c.what, func(t *testing.T) {
			r := w.SendForm(a, thing, c.contentType, c.body)
			wantStatus(t, r, http.StatusUnprocessableEntity)
			wantFields(t, r.JSON(), fields{"detail": c.want})
		})
	}
	wantStatus(t, w.SendForm(a, thing, multipartB, []byte(file)), http.StatusBadRequest) // cut off
	wantNothingOnDisk(t, w)
	// The kind may come first
	wantStatus(t, w.SendForm(a, thing, multipartB, form(kindPart("MANUAL"), file)), http.StatusCreated)
}

// An upload refused at its start is read to its end, or a client still sending it could see a broken connection, not the
// answer.
func TestALargeRefusedUploadGetsItsAnswer(t *testing.T) {
	w := apitest.New(t)
	a, c := w.Login(admin), w.AddPerson("Kim", "")
	thing := w.CreateThing(a, fields{"name": "Sofa"})
	server := httptest.NewServer(w.Handler)
	defer server.Close()
	file := strings.Replace(filePart(`; filename="x.pdf"`), "%%EOF", strings.Repeat("\x00", 20*1024*1024)+"%%EOF", 1)
	req, err := http.NewRequest(http.MethodPost, server.URL+thingPath(thing)+"/attachments",
		bytes.NewReader(form(file, kindPart("MANUAL"))))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range c.With(apitest.CSRF, apitest.Headers{"Content-Type": "multipart/form-data; boundary=B"}) {
		req.Header.Set(k, v)
	}
	r, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusForbidden || r.Close {
		t.Errorf("%s, connection closed: %v; want 403 on a connection that stays", r.Status, r.Close)
	}
}

func TestAPdfCanBeReadInParts(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	pdf := w.Upload(a, w.CreateThing(a, fields{"name": "Herd"}), "MANUAL", true)
	got := w.Get(filePath(pdf), a, apitest.Headers{"Range": "bytes=0-4"})
	if got.Status != http.StatusPartialContent || string(got.Body) != "%PDF-" {
		t.Errorf("%d %q, want 206 %q", got.Status, got.Body, "%PDF-")
	}
	wantFileHeaders(t, got)

	// Going on with a download: the part of the file it was, the whole of another one
	tag := got.Header.Get("ETag")
	if tag == "" || tag != w.Get(filePath(pdf), a).Header.Get("ETag") {
		t.Errorf("ETag %q, want the same for every answer", tag)
	}
	rest := apitest.Headers{"Range": "bytes=5-", "If-Range": tag}
	wantStatus(t, w.Get(filePath(pdf), a, rest), http.StatusPartialContent)
	wantStatus(t, w.Get(filePath(pdf), a, rest.With(apitest.Headers{"If-Range": `"another"`})), http.StatusOK)
}

// Asking only whether a receipt changed, or for a part of it, tells no more than asking for it.
func TestAHiddenReceiptIs404AlsoToAConditionalRequest(t *testing.T) {
	w := apitest.New(t)
	a, c := w.Login(admin), w.AddPerson("Kim", "")
	receipt := w.Upload(a, w.CreateThing(a, fields{"name": "Velo", "owner_id": idOf(w, c)}), "RECEIPT", true)
	got := w.Get(filePath(receipt), a)
	wantStatus(t, got, http.StatusOK)
	modified, tag := got.Header.Get("Last-Modified"), got.Header.Get("ETag")
	if modified == "" || tag == "" {
		t.Fatal("no Last-Modified or no ETag")
	}
	for _, q := range []struct {
		headers apitest.Headers
		parent  int
	}{
		{apitest.Headers{"If-Modified-Since": modified}, http.StatusNotModified},
		{apitest.Headers{"If-None-Match": tag}, http.StatusNotModified},
		{apitest.Headers{"Range": "bytes=0-4"}, http.StatusPartialContent},
	} {
		wantError(t, w.Get(filePath(receipt), apitest.Outside(admin), q.headers), 404, "attachment_not_found")
		wantError(t, w.Get(filePath(receipt), c, q.headers), 404, "attachment_not_found")
		wantStatus(t, w.Get(filePath(receipt), a, q.headers), q.parent)
	}
}

// Pillow trips over this JPEG's EXIF and Python refused it; here it is stored.
func TestAPhotoWithDamagedExifIsStored(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	photo := sent(t, w, a, w.CreateThing(a, fields{"name": "Velo"}), "PHOTO", apitest.File{
		Name: "x.jpg", ContentType: "image/jpeg", Data: testdata(t, "jpeg_broken_exif.jpg"),
	})
	img, _ := stored(t, w, a, filePath(photo))
	wantSize(t, img, 20, 30)
}

// whilePreparing is the answer to a photo's upload, with meanwhile run while the picture is being processed.
func whilePreparing(
	t *testing.T, w *apitest.World, headers apitest.Headers, thing fields, meanwhile func(),
) *apitest.Response {
	t.Helper()
	entered, release := make(chan struct{}), make(chan struct{})
	restore := filestest.WhilePreparing(func() {
		close(entered)
		<-release
	})
	defer restore()
	req := w.FileRequest(headers, thing, "PHOTO", apitest.File{
		Name: "x.jpg", ContentType: "image/jpeg", Data: apitest.JPEG(40, 20),
	})
	answer := make(chan *apitest.Response, 1)
	go func() { answer <- w.Serve(req) }()
	select {
	case <-entered:
		meanwhile()
	case r := <-answer:
		t.Errorf("answered without being processed: %d %s", r.Status, r.Body)
		return r
	}
	close(release)
	return <-answer
}

func TestOthersAreAnsweredWhileAPictureIsProcessed(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	thing := w.CreateThing(a, fields{"name": "Velo"})
	r := whilePreparing(t, w, a, thing, func() { wantListedMeanwhile(t, w, a, "Velo") })
	wantStatus(t, r, http.StatusCreated)
}

// wantListedMeanwhile: the list is answered, with the thing of the name, while something else is going on.
func wantListedMeanwhile(t *testing.T, w *apitest.World, headers apitest.Headers, name string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/things", nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	r := w.Serve(req) // waiting for the connection ends with the context
	if r.Status != http.StatusOK || !strings.Contains(string(r.Body), name) {
		t.Errorf("meanwhile: %d %s", r.Status, r.Body)
	}
}

// A phone on a slow line sends its file for minutes.
func TestOthersAreAnsweredWhileAnUploadArrives(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	thing := w.CreateThing(a, fields{"name": "Velo"})
	body, phone := io.Pipe()
	req := apitest.FormRequest(a, thing, "multipart/form-data; boundary=B", body)
	answer := make(chan *apitest.Response, 1)
	go func() {
		r := w.Serve(req)
		body.Close() // a handler that stopped reading must not block the phone for ever
		answer <- r
	}()
	whole := form(strings.Replace(filePart(`; filename="x.pdf"`), "%%EOF", strings.Repeat("\x00", 1024*1024)+"%%EOF", 1),
		kindPart("MANUAL"))
	// A write returns when all of it was read. Half a MiB is more than any buffer: the handler is inside the file, past
	// its first questions to the database
	half := len(whole) / 2
	if _, err := phone.Write(whole[:half]); err != nil {
		t.Fatal(err)
	}
	wantListedMeanwhile(t, w, a, "Velo")
	if _, err := phone.Write(whole[half:]); err != nil {
		t.Fatal(err)
	}
	phone.Close()
	wantStatus(t, <-answer, http.StatusCreated)
}

func TestAFailedInsertLeavesNoFile(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	thing := w.CreateThing(a, fields{"name": "Velo"})
	r := whilePreparing(t, w, a, thing, func() {
		if _, err := w.DB.Exec("DELETE FROM things WHERE id = ?", thing["id"]); err != nil {
			t.Error(err)
		}
	})
	wantError(t, r, 404, "thing_not_found")
	wantNothingOnDisk(t, w)
	// And when the database itself refuses the row
	thing = w.CreateThing(a, fields{"name": "Helm"})
	if _, err := w.DB.Exec(`CREATE TRIGGER no_files BEFORE INSERT ON attachments
			BEGIN SELECT RAISE(ABORT, 'no files today'); END`); err != nil {
		t.Fatal(err)
	}
	logged := captureLog(t)
	r = w.SendFile(a, thing, "MANUAL", pdfNamed("x.pdf"))
	wantStatus(t, r, http.StatusInternalServerError)
	if strings.Contains(string(r.Body), "no files today") || !strings.Contains(logged.String(), "no files today") {
		t.Errorf("answered %s, logged %s; want the reason in the log only", r.Body, logged)
	}
	wantNothingOnDisk(t, w)
}

// captureLog collects what the app logs from warnings up until the test ends.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var out bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(before) })
	return &out
}

// What was allowed when the upload began is checked again when it is stored.
func TestTheRightToChangeIsCheckedAgainAfterProcessing(t *testing.T) {
	w := apitest.New(t)
	a, c := w.Login(admin), w.AddPerson("Kim", "")
	thing := w.CreateThing(a, fields{"name": "Velo", "owner_id": idOf(w, c)})
	r := whilePreparing(t, w, c, thing, func() { patched(t, w, a, thing, fields{"owner_id": nil}) })
	wantError(t, r, 403, "parents_only")
	wantFiles(t, w, a, thing, "id")
	wantNothingOnDisk(t, w)
}

// A page left while its upload is processed is no fault to log.
func TestACancelledUploadIsNoErrorInTheLog(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	thing := w.CreateThing(a, fields{"name": "Velo"})
	ctx, cancel := context.WithCancel(context.Background())
	defer filestest.WhilePreparing(cancel)()
	logged := captureLog(t)
	body := bytes.Replace(form(filePart(`; filename="x.jpg"`), kindPart("PHOTO")), apitest.PDF, apitest.JPEG(40, 20), 1)
	body = bytes.Replace(body, []byte("application/pdf"), []byte("image/jpeg"), 1)
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, thingPath(thing)+"/attachments", bytes.NewReader(body))
	for k, v := range a.With(apitest.CSRF, apitest.Headers{"Content-Type": "multipart/form-data; boundary=B"}) {
		req.Header.Set(k, v)
	}
	w.Handler.ServeHTTP(httptest.NewRecorder(), req)
	if ctx.Err() == nil {
		t.Error("the upload was never processed")
	}
	if logged.Len() != 0 {
		t.Errorf("logged: %s", logged)
	}
	wantFiles(t, w, a, thing, "id")
	wantNothingOnDisk(t, w)
}

func TestAFileMissingOnDiskIs404(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	photo := w.Upload(a, w.CreateThing(a, fields{"name": "Velo"}), "PHOTO", false)
	if err := files.Remove(photo["id"].(string)); err != nil {
		t.Fatal(err)
	}
	wantError(t, w.Get(filePath(photo), a), 404, "attachment_not_found")
	wantError(t, w.Get(filePath(photo)+"/thumbnail", a), 404, "attachment_not_found")
}

func TestThumbnailsHaveTheFilesHeaders(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	photo := w.Upload(a, w.CreateThing(a, fields{"name": "Velo"}), "PHOTO", false)
	wantFileHeaders(t, w.Get(filePath(photo)+"/thumbnail", a))
}

func TestDeletingAFilePutsItInTheBin(t *testing.T) {
	w := apitest.New(t)
	a, c := w.Login(admin), w.AddPerson("Kim", "")
	thing := w.CreateThing(a, fields{"name": "Velo", "owner_id": idOf(w, c), "visibility": "ALL", "price_public": true})
	receipt := w.Upload(a, thing, "RECEIPT", true)
	photo := w.Upload(a, thing, "PHOTO", false)
	// A parent's receipt, seen through the switch only, isn't the child's to delete; from outside it isn't there
	wantError(t, deleteFile(w, c, receipt), 403, "parents_only")
	wantError(t, deleteFile(w, apitest.Outside(admin), receipt), 404, "attachment_not_found")
	household := w.CreateThing(a, fields{"name": "Sofa"})
	wantError(t, deleteFile(w, c, w.Upload(a, household, "MANUAL", true)), 403, "parents_only")

	wantStatus(t, deleteFile(w, c, photo), http.StatusNoContent)
	wantError(t, w.Get(filePath(photo), a), 404, "attachment_not_found")
	wantError(t, deleteFile(w, a, photo), 404, "attachment_not_found")
	wantFiles(t, w, a, thing, "kind", "RECEIPT")
	// In the bin, not gone: the file is kept for restoring it
	path, err := files.Path(photo["id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Error(err)
	}
	wantStatus(t, deleteFile(w, a, receipt), http.StatusNoContent)
}

// updated_at moves with the cover, and only then: a file that isn't the cover changes nothing of the thing.
func TestLosingTheCoverIsAChangeOfTheThing(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	moment := fixedNow
	w.SetNow(moment)
	for name, lose := range map[string]func(fields) *apitest.Response{
		"deleted":      func(photo fields) *apitest.Response { return deleteFile(w, a, photo) },
		"kind changed": func(photo fields) *apitest.Response { return patchKind(w, a, photo, "OTHER") },
	} {
		thing := w.CreateThing(a, fields{"name": "Velo"})
		cover, other := w.Upload(a, thing, "PHOTO", false), w.Upload(a, thing, "PHOTO", false)
		before := setCover(w, a, thing, cover["id"]).JSON()
		moment = moment.Add(time.Minute)
		w.SetNow(moment)
		if r := lose(other); r.Status >= 300 {
			t.Fatalf("%s: %d %s", name, r.Status, r.Body)
		}
		wantFields(t, getThing(t, w, a, thing), fields{"cover_id": cover["id"], "updated_at": before["updated_at"]})
		if r := lose(cover); r.Status >= 300 {
			t.Fatalf("%s: %d %s", name, r.Status, r.Body)
		}
		wantFields(t, getThing(t, w, a, thing), fields{
			"cover_id": nil, "updated_at": moment.Format("2006-01-02T15:04:05"),
		})
	}
}

func TestDisposingCanBinPhotosAndManuals(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	w.SetNow(fixedNow)
	thing := w.CreateThing(a, fields{"name": "Velo"})
	for _, kind := range []string{"MANUAL", "RECEIPT", "WARRANTY", "OTHER"} {
		w.Upload(a, thing, kind, true)
	}
	photo, binned := w.Upload(a, thing, "PHOTO", false), w.Upload(a, thing, "PHOTO", false)
	wantStatus(t, setCover(w, a, thing, photo["id"]), http.StatusOK)
	wantStatus(t, deleteFile(w, a, binned), http.StatusNoContent)

	w.SetNow(fixedNow.Add(time.Hour))
	kept := dispose(w, a, thing, fields{"disposed_on": "2026-10-30"})
	wantStatus(t, kept, http.StatusOK)
	wantFields(t, kept.JSON(), fields{"cover_id": photo["id"]})
	wantFiles(t, w, a, thing, "kind", "MANUAL", "RECEIPT", "WARRANTY", "OTHER", "PHOTO")

	disposed := dispose(w, a, thing, fields{"disposed_on": "2026-10-31", "remove_manuals_and_photos": true})
	wantStatus(t, disposed, http.StatusOK)
	wantFields(t, disposed.JSON(), fields{"cover_id": nil, "disposed_on": "2026-10-31"})
	wantFiles(t, w, a, thing, "kind", "RECEIPT", "WARRANTY", "OTHER")
	// What was in the bin already keeps its day there
	var since string
	if err := w.DB.QueryRow("SELECT CAST(deleted_at AS TEXT) FROM attachments WHERE id = ?", binned["id"]).Scan(&since); err != nil {
		t.Fatal(err)
	}
	if want := "2026-10-30 12:00:00.000000"; since != want {
		t.Errorf("in the bin since %s, want %s", since, want)
	}
}
