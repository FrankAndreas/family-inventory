package files_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/frankandreas/family-hub/go/pictures"

	"github.com/frankandreas/family-inventory/backend/internal/apierr"
	"github.com/frankandreas/family-inventory/backend/internal/files"
	"github.com/frankandreas/family-inventory/backend/internal/ids"
)

func TestMain(m *testing.M) {
	if err := pictures.Start(); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

// everything in the data folder, by its path there.
func everything(t *testing.T, dir string) []string {
	t.Helper()
	var found []string
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			path, err = filepath.Rel(dir, path)
			found = append(found, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestOnlyAUuidBecomesAPath(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	for _, id := range []string{"", "nope", "../inventory.db", "/etc/passwd", ids.New() + "/..", ids.New() + "\n"} {
		if path, err := files.Path(id); err == nil {
			t.Errorf("Path(%q) = %q", id, path)
		}
		if path, err := files.ThumbPath(id); err == nil {
			t.Errorf("ThumbPath(%q) = %q", id, path)
		}
		if err := files.Remove(id); err == nil {
			t.Errorf("Remove(%q): no error", id)
		}
		if err := (files.Prepared{Content: []byte("x")}).Write(id); err == nil {
			t.Errorf("Write(%q): no error", id)
		}
	}
}

func TestWriteAndRemove(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DATA_DIR", dir)
	// The budget import prepares a receipt once and keeps it for several things
	p := files.Prepared{Content: []byte("content"), Thumb: []byte("thumb"), ContentType: "image/jpeg"}
	one, two := ids.New(), ids.New()
	for _, id := range []string{one, two} {
		if err := p.Write(id); err != nil {
			t.Fatal(err)
		}
	}
	for path, want := range map[string]string{"files/" + two: "content", "thumbs/" + two + ".jpg": "thumb"} {
		if got, err := os.ReadFile(filepath.Join(dir, path)); err != nil || string(got) != want {
			t.Errorf("%s: %q, %v", path, got, err)
		}
	}
	for range 2 { // the second time nothing is there, which is fine
		if err := files.Remove(one); err != nil {
			t.Error(err)
		}
	}
	if got := everything(t, dir); len(got) != 2 {
		t.Errorf("left: %v, want the other's file and thumbnail", got)
	}
}

func TestWriteMakesTheFoldersThatAreMissing(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DATA_DIR", filepath.Join(dir, "new", "data"))
	id := ids.New()
	if err := (files.Prepared{Content: []byte("content"), Thumb: []byte("thumb")}).Write(id); err != nil {
		t.Fatal(err)
	}
	if got := everything(t, filepath.Join(dir, "new", "data")); len(got) != 2 {
		t.Errorf("written: %v, want the file and its thumbnail", got)
	}
}

func TestAFailedWriteLeavesNothing(t *testing.T) {
	p := files.Prepared{Content: []byte("content"), Thumb: []byte("thumb"), ContentType: "image/jpeg"}
	id := ids.New()
	for _, blocked := range []string{"files/" + id, "thumbs/" + id + ".jpg"} {
		dir := t.TempDir()
		t.Setenv("DATA_DIR", dir)
		// A folder where the file belongs: the rename fails, after the file was written under its other name
		if err := os.MkdirAll(filepath.Join(dir, blocked, "in the way"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := p.Write(id); err == nil {
			t.Errorf("%s: no error", blocked)
		}
		if got := everything(t, dir); len(got) != 0 {
			t.Errorf("%s blocked: left %v", blocked, got)
		}
	}
}

func TestPrepareTellsABadFileFromOtherErrors(t *testing.T) {
	for _, contentType := range []string{"image/jpeg", "application/pdf", ""} {
		_, err := files.Prepare(context.Background(), []byte("nur Text"), contentType)
		var refused *apierr.Error
		if !errors.As(err, &refused) || refused.Status != http.StatusBadRequest || refused.Detail != "file_unreadable" {
			t.Errorf("%q: %v, want 400 file_unreadable", contentType, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := files.Prepare(ctx, []byte("a picture never looked at"), "image/jpeg"); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}

// The content decides what a file is, not what the browser says.
func TestAPdfIsKeptAsItIsWhateverItIsCalled(t *testing.T) {
	data := []byte("%PDF-1.4\nnothing more")
	p, err := files.Prepare(context.Background(), data, "image/jpeg")
	if err != nil || !bytes.Equal(p.Content, data) || p.Thumb != nil || p.ContentType != "application/pdf" {
		t.Errorf("%+v, %v", p, err)
	}
}
