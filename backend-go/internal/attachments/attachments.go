// Package attachments: attaching files to things and changing their kind, and who may (spec "Who sees what", "Who may
// change what"). The files on disk are package files', who sees which attachment package visibility's.
//
// The order of the checks is the Python backend's: it decides which error is answered.
package attachments

import (
	"context"
	"net/http"
	"strings"
	"unicode"

	"github.com/frankandreas/family-inventory/backend/internal/apierr"
	"github.com/frankandreas/family-inventory/backend/internal/auth"
	"github.com/frankandreas/family-inventory/backend/internal/db"
	"github.com/frankandreas/family-inventory/backend/internal/db/q"
	"github.com/frankandreas/family-inventory/backend/internal/files"
	"github.com/frankandreas/family-inventory/backend/internal/pytext"
	"github.com/frankandreas/family-inventory/backend/internal/store"
	"github.com/frankandreas/family-inventory/backend/internal/visibility"
)

const (
	// defaultName is shown when the browser sends no usable name.
	defaultName = "datei"
	maxName     = 200
)

func forbidden(code string) error { return apierr.New(http.StatusForbidden, code, nil) }

func isReceiptKind(kind string) bool { return store.IsReceipt(q.Attachment{Kind: kind}) }

// CheckUpload says whether the viewer may attach a file of the kind to the thing (which they see), also before the
// upload is read and processed.
func CheckUpload(v auth.Viewer, t *store.Thing, kind string) error { return checkChange(v, t, kind) }

func checkChange(v auth.Viewer, t *store.Thing, kind string) error {
	if !visibility.CanChange(v, t) {
		return forbidden("parents_only")
	}
	if v.Outside && isReceiptKind(kind) {
		// Receipts never come or go through the tunnel (spec): one sent from outside couldn't be seen there anyway
		return forbidden("not_from_outside")
	}
	return nil
}

// CheckPhoto: a photo is a picture (one with a thumbnail). A PDF filed as a photo would become the cover and show as
// nothing.
func CheckPhoto(kind string, hasThumbnail bool) error {
	if kind == "PHOTO" && !hasThumbnail {
		return apierr.New(http.StatusBadRequest, "photo_not_an_image", nil)
	}
	return nil
}

// ShownName is the uploaded name, only for showing and as the download's name: no folders (a browser on Windows may send
// them), no control characters (they would break the Content-Disposition header), ".jpg" for a picture, which is stored
// as a JPEG whatever it was, and ".pdf" for a PDF (whatever name it was sent under).
func ShownName(filename, contentType string) string {
	name := strings.ReplaceAll(filename, `\`, "/")
	name = name[strings.LastIndex(name, "/")+1:]
	name = pytext.Strip(strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, name))
	if strings.Trim(name, ".") == "" {
		name = defaultName
	}
	stem, suffix := name, ""
	// ".bashrc" is a name, not an extension
	if dot := strings.LastIndex(name, "."); dot > 0 {
		stem, suffix = name[:dot], name[dot+1:]
	}
	switch lower := strings.ToLower(suffix); {
	case contentType == files.JPEG && lower != "jpg" && lower != "jpeg":
		suffix = "jpg"
	case contentType == files.PDF && lower != "pdf":
		suffix = "pdf"
	}
	if suffix != "" {
		suffix = "." + suffix
	}
	return pytext.Cut(pytext.Cut(stem, max(0, maxName-pytext.Len(suffix)))+suffix, maxName)
}

// Insert adds the row of a file that is written already, under the id. The caller has checked CheckUpload and
// CheckPhoto, and removes the file when the transaction fails.
func Insert(
	ctx context.Context, tx q.DBTX, v auth.Viewer, thingID, kind, filename, id string, p files.Prepared, now db.Time,
) error {
	return q.New(tx).InsertAttachment(ctx, q.InsertAttachmentParams{
		ID: id, ThingID: thingID, Kind: kind, Filename: ShownName(filename, p.ContentType), ContentType: p.ContentType,
		Size: int64(len(p.Content)), HasThumbnail: p.Thumb != nil, UploadedBy: v.ID, CreatedAt: now,
	})
}

// GetVisible is the attachment and its thing, if the viewer may see it. Every refusal to read is "not found", never
// "forbidden": that would confirm a hidden thing or receipt exists.
func GetVisible(ctx context.Context, tx q.DBTX, v auth.Viewer, id string) (*q.Attachment, *store.Thing, error) {
	a, t, err := store.OfAttachment(ctx, tx, id)
	if err != nil {
		return nil, nil, err
	}
	if a == nil || !visibility.SeesAttachment(v, t, *a) {
		return nil, nil, apierr.New(http.StatusNotFound, "attachment_not_found", nil)
	}
	return a, t, nil
}

// checkReceiptAlterable: a receipt a child sees only through the switch isn't theirs to alter: parents, or whoever
// uploaded it.
func checkReceiptAlterable(v auth.Viewer, a *q.Attachment) error {
	if store.IsReceipt(*a) && !v.IsParent() && a.UploadedBy != v.ID {
		return forbidden("parents_only")
	}
	return nil
}

// ChangeKind files the attachment (which the viewer sees) under another kind. a and t stay as they were loaded.
func ChangeKind(
	ctx context.Context, tx q.DBTX, v auth.Viewer, a *q.Attachment, t *store.Thing, kind string, now db.Time,
) error {
	if err := checkChange(v, t, kind); err != nil {
		return err
	}
	if store.IsReceipt(*a) && !isReceiptKind(kind) {
		if v.Outside {
			// Can't happen (a receipt isn't visible from outside, GetVisible says 404); kept so no future route can turn a
			// receipt into an ordinary file through the tunnel
			return forbidden("not_from_outside")
		}
		// A child who sees a parent's receipt only through the switch must not make it an ordinary file: it would stay
		// visible to them after the switch goes off, and be served from outside
		if err := checkReceiptAlterable(v, a); err != nil {
			return err
		}
	}
	if err := CheckPhoto(kind, a.HasThumbnail); err != nil {
		return err
	}
	if err := q.New(tx).SetAttachmentKind(ctx, q.SetAttachmentKindParams{Kind: kind, ID: a.ID}); err != nil {
		return err
	}
	if kind == "PHOTO" {
		return nil
	}
	return dropCover(ctx, tx, *a, t, now)
}

// Delete puts the attachment (which the viewer sees) into the bin, for those who may change the thing.
func Delete(ctx context.Context, tx q.DBTX, v auth.Viewer, a *q.Attachment, t *store.Thing, now db.Time) error {
	if !visibility.CanChange(v, t) {
		return forbidden("parents_only")
	}
	if err := checkReceiptAlterable(v, a); err != nil {
		return err
	}
	return ToBin(ctx, tx, *a, t, now)
}

// ToBin puts the attachment into the bin, without asking who may. A binned photo stops being the cover, and restoring
// it doesn't bring that back. t stays as it was loaded.
func ToBin(ctx context.Context, tx q.DBTX, a q.Attachment, t *store.Thing, now db.Time) error {
	if err := q.New(tx).AttachmentToBin(ctx, q.AttachmentToBinParams{
		DeletedAt: db.NullTime{V: now, Valid: true}, ID: a.ID,
	}); err != nil {
		return err
	}
	return dropCover(ctx, tx, a, t, now)
}

// dropCover: the cover is always one of the thing's photos, so an attachment that no longer is one stops being it.
func dropCover(ctx context.Context, tx q.DBTX, a q.Attachment, t *store.Thing, now db.Time) error {
	if !t.CoverID.Valid || t.CoverID.String != a.ID {
		return nil
	}
	return q.New(tx).ClearCover(ctx, q.ClearCoverParams{UpdatedAt: now, ID: t.ID})
}
