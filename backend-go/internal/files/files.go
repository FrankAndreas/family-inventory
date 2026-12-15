// Package files keeps the attachments' files on disk: any phone photo in, an upright JPEG of at most 1600 px without
// metadata (no GPS) out, with a 320 px thumbnail; PDFs as they are.
//
// Files live under DATA_DIR: files/<id> and thumbs/<id>.jpg, named by the attachment's id only, never by the uploaded
// name. Nothing here uses the database, so nobody waits for its connection while a picture is decoded.
package files

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"

	"github.com/frankandreas/family-hub/go/pictures"

	"github.com/frankandreas/family-inventory/backend/internal/apierr"
	"github.com/frankandreas/family-inventory/backend/internal/config"
	"github.com/frankandreas/family-inventory/backend/internal/ids"
)

// MaxBytes is the largest file taken.
const MaxBytes = 25 * 1024 * 1024

// The content types stored.
const (
	JPEG = "image/jpeg"
	PDF  = "application/pdf"
)

// options are how a picture is stored. Only what a phone or a scanner makes is opened (no GIF, TIFF, ...), and only up to
// 64 MP (48 MP phone photos fit): a small file can unpack into a giant one.
var options = pictures.Options{
	Formats:   []pictures.Format{pictures.JPEG, pictures.PNG, pictures.WebP, pictures.HEIC},
	MaxPixels: 64_000_000,
	Edge:      1600, ThumbEdge: 320,
	Output:  pictures.OutputJPEG,
	Quality: 85, ThumbQuality: 80,
}

// WhilePreparing is called by every Prepare, before the upload is looked at. Only for tests, through package filestest.
var WhilePreparing = func() {}

// Prepared is a file as it will be stored. It can be written for several attachments.
type Prepared struct {
	Content, Thumb []byte // Thumb nil: no picture
	ContentType    string
}

// Prepare makes an upload ready to be stored. The content decides what a file is; the browser's contentType is only
// believed as far as the content agrees (a "PDF" must be one). What is neither a PDF nor a whole photo is refused with
// 400 file_unreadable. It takes a while for a picture, and waits for its turn: one is decoded at a time.
func Prepare(ctx context.Context, data []byte, contentType string) (Prepared, error) {
	WhilePreparing()
	if bytes.HasPrefix(data, []byte("%PDF-")) {
		return Prepared{Content: data, ContentType: PDF}, nil
	}
	if contentType == PDF {
		return Prepared{}, unreadable()
	}
	picture, err := pictures.Process(ctx, data, options)
	if errors.Is(err, pictures.ErrUnreadable) {
		return Prepared{}, unreadable()
	}
	if err != nil {
		return Prepared{}, fmt.Errorf("files: %w", err)
	}
	return Prepared{Content: picture.Content, Thumb: picture.Thumb, ContentType: JPEG}, nil
}

func unreadable() error { return apierr.New(http.StatusBadRequest, "file_unreadable", nil) }

// Write stores the file (and its thumbnail) for the attachment of the id; when that fails, nothing of it is left.
func (p Prepared) Write(id string) error {
	path, err := Path(id)
	if err != nil {
		return err
	}
	thumbPath, err := ThumbPath(id)
	if err != nil {
		return err
	}
	if err := write(path, p.Content); err != nil {
		return err
	}
	if p.Thumb == nil {
		return nil
	}
	if err := write(thumbPath, p.Thumb); err != nil {
		return errors.Join(err, remove(path))
	}
	return nil
}

// write puts the data under another name first: a request at the same moment never gets half a file. It returns when the
// file is on the disk itself, under its name: the row is written after it, and a power cut must not leave a row whose
// file is empty or missing.
func write(path string, data []byte) error {
	folder := filepath.Dir(path)
	if err := makeFolder(folder); err != nil {
		return fmt.Errorf("files: %w", err)
	}
	partial := path + "." + ids.New() + ".part"
	err := writeSynced(partial, data)
	if err == nil {
		err = os.Rename(partial, path)
	}
	if err != nil {
		return errors.Join(fmt.Errorf("files: %w", err), remove(partial))
	}
	if err := syncFolder(folder); err != nil {
		return errors.Join(fmt.Errorf("files: %w", err), remove(path))
	}
	return nil
}

// makeFolder is os.MkdirAll, but the name of a folder it makes is on the disk when it returns.
func makeFolder(path string) error {
	err := os.Mkdir(path, 0o755)
	if errors.Is(err, fs.ErrNotExist) {
		if err = makeFolder(filepath.Dir(path)); err == nil {
			err = os.Mkdir(path, 0o755)
		}
	}
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return syncFolder(filepath.Dir(path))
}

func writeSynced(path string, data []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	return errors.Join(err, file.Close())
}

// syncFolder puts the folder's names on the disk: a rename is only certain after it.
func syncFolder(path string) error {
	folder, err := os.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(folder.Sync(), folder.Close())
}

// Path is where the attachment's file is. Only a uuid becomes a path, so no value can point outside the folder.
func Path(id string) (string, error) { return pathIn("files", id, "") }

// ThumbPath is where the attachment's thumbnail is, if it has one.
func ThumbPath(id string) (string, error) { return pathIn("thumbs", id, ".jpg") }

func pathIn(folder, id, extension string) (string, error) {
	name, err := ids.Parse(id)
	if err != nil {
		// Not ids' own 404: an id that gets here is the database's, so this is a fault, not a bad address
		return "", fmt.Errorf("files: %q is no attachment's id", id)
	}
	return filepath.Join(config.DataDir(), folder, name+extension), nil
}

// Remove deletes the attachment's file and thumbnail; a missing one is fine.
func Remove(id string) error {
	path, err := Path(id)
	if err != nil {
		return err
	}
	thumbPath, err := ThumbPath(id)
	if err != nil {
		return err
	}
	return errors.Join(remove(path), remove(thumbPath))
}

func remove(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("files: %w", err)
	}
	return nil
}
