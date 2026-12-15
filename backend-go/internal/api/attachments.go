package api

// The things' files: routes only. The rules are in package attachments, the files on disk in package files, who sees
// which attachment in package visibility.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"reflect"
	"slices"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"

	"github.com/frankandreas/family-inventory/backend/internal/apierr"
	"github.com/frankandreas/family-inventory/backend/internal/attachments"
	"github.com/frankandreas/family-inventory/backend/internal/auth"
	"github.com/frankandreas/family-inventory/backend/internal/db/q"
	"github.com/frankandreas/family-inventory/backend/internal/files"
	"github.com/frankandreas/family-inventory/backend/internal/ids"
	"github.com/frankandreas/family-inventory/backend/internal/store"
	"github.com/frankandreas/family-inventory/backend/internal/things"
)

// maxForm bounds an upload's whole form, as nginx's client_max_body_size in front does (26m, frontend/nginx.conf): the
// file's limit and a MiB for the rest of the form.
const maxForm = files.MaxBytes + 1024*1024

type attachmentOutput struct{ Body AttachmentOut }

type attachmentPath struct {
	AttachmentID string `path:"attachment_id"`
}

func (s *server) registerAttachments() {
	tags := []string{"attachments"}
	doc := s.api.OpenAPI()

	loggedIn(s, huma.Operation{
		OperationID: "add_attachment", Method: http.MethodPost, Path: "/api/things/{thing_id}/attachments", Tags: tags,
		Summary: "Add Attachment", DefaultStatus: http.StatusCreated,
	}, func(ctx context.Context, in *struct {
		ThingID string `path:"thing_id"`
	}) (*attachmentOutput, error) {
		return s.addAttachment(ctx, in.ThingID)
	})
	// The form is read from the request itself (readUpload), as it streams in: documented only once registered, as Huma
	// would read a body it is given
	form := reflect.TypeFor[Body_add_attachment_api_things__thing_id__attachments_post]()
	doc.Paths["/api/things/{thing_id}/attachments"].Post.RequestBody = &huma.RequestBody{
		Required: true, Content: map[string]*huma.MediaType{
			"multipart/form-data": {Schema: doc.Components.Schemas.Schema(form, true, "")},
		},
	}

	loggedIn(s, huma.Operation{
		OperationID: "get_file", Method: http.MethodGet, Path: "/api/attachments/{attachment_id}", Tags: tags,
		Summary: "Get File", Responses: anyAnswer(),
	}, func(ctx context.Context, in *attachmentPath) (*huma.StreamResponse, error) {
		a, err := s.visibleAttachment(ctx, in.AttachmentID)
		if err != nil {
			return nil, err
		}
		path, err := files.Path(a.ID)
		if err != nil {
			return nil, err
		}
		// Inline: a photo or manual opens in the browser; the shown name is for "save as"
		return sendFile(path, a.ContentType, http.Header{"Content-Disposition": {inline(a.Filename)}})
	})

	loggedIn(s, huma.Operation{
		OperationID: "get_thumbnail", Method: http.MethodGet, Path: "/api/attachments/{attachment_id}/thumbnail", Tags: tags,
		Summary: "Get Thumbnail", Responses: anyAnswer(),
	}, func(ctx context.Context, in *attachmentPath) (*huma.StreamResponse, error) {
		a, err := s.visibleAttachment(ctx, in.AttachmentID)
		if err != nil {
			return nil, err
		}
		if !a.HasThumbnail {
			return nil, attachmentNotFound()
		}
		path, err := files.ThumbPath(a.ID)
		if err != nil {
			return nil, err
		}
		return sendFile(path, files.JPEG, nil)
	})

	loggedIn(s, huma.Operation{
		OperationID: "change_attachment", Method: http.MethodPatch, Path: "/api/attachments/{attachment_id}", Tags: tags,
		Summary: "Change Attachment",
	}, func(ctx context.Context, in *struct {
		AttachmentID string `path:"attachment_id"`
		Body         AttachmentPatch
	}) (*attachmentOutput, error) {
		viewer := auth.ViewerFrom(ctx)
		return s.answerAttachment(ctx, func(tx *sql.Tx) (string, error) {
			a, thing, err := attachments.GetVisible(ctx, tx, viewer, in.AttachmentID)
			if err != nil {
				return "", err
			}
			return a.ID, attachments.ChangeKind(ctx, tx, viewer, a, thing, string(in.Body.Kind), s.now())
		})
	})

	loggedIn(s, huma.Operation{
		OperationID: "delete_attachment", Method: http.MethodDelete, Path: "/api/attachments/{attachment_id}", Tags: tags,
		Summary: "Delete Attachment",
	}, func(ctx context.Context, in *attachmentPath) (*struct{}, error) {
		viewer := auth.ViewerFrom(ctx)
		return nil, store.InTx(ctx, s.DB, func(tx *sql.Tx) error {
			a, thing, err := attachments.GetVisible(ctx, tx, viewer, in.AttachmentID)
			if err != nil {
				return err
			}
			return attachments.Delete(ctx, tx, viewer, a, thing, s.now())
		})
	})
}

// anyAnswer documents a file as FastAPI does: an answer without a schema.
func anyAnswer() map[string]*huma.Response {
	return map[string]*huma.Response{"200": {
		Description: "The file", Content: map[string]*huma.MediaType{"application/json": {Schema: &huma.Schema{}}},
	}}
}

// addAttachment takes an upload. The database is asked first whether the viewer may, and again when the file is ready
// to be stored; while it is read, processed and written, the one connection is free for the others.
func (s *server) addAttachment(ctx context.Context, thingID string) (*attachmentOutput, error) {
	viewer := auth.ViewerFrom(ctx)
	check := func(tx *sql.Tx, kind string) (*store.Thing, error) {
		thing, err := things.GetVisible(ctx, tx, viewer, thingID)
		if err != nil {
			return nil, err
		}
		return thing, attachments.CheckUpload(viewer, thing, kind)
	}
	u, err := readUpload(request(ctx), func(kind string) error {
		return store.InTx(ctx, s.DB, func(tx *sql.Tx) error {
			_, err := check(tx, kind)
			return err
		})
	})
	if err != nil {
		return nil, err
	}
	prepared, err := files.Prepare(ctx, u.data, u.contentType)
	if err != nil {
		return nil, err
	}
	if err := attachments.CheckPhoto(u.kind, prepared.Thumb != nil); err != nil {
		return nil, err
	}
	id := ids.New()
	if err := prepared.Write(id); err != nil {
		return nil, err
	}
	inserted := false
	defer func() {
		// No row, no file: nothing could ever serve or remove it
		if !inserted {
			if err := files.Remove(id); err != nil {
				slog.Error("A file without an attachment is left", "error", err)
			}
		}
	}()
	out, err := s.answerAttachment(ctx, func(tx *sql.Tx) (string, error) {
		thing, err := check(tx, u.kind)
		if err != nil {
			return "", err
		}
		return id, attachments.Insert(ctx, tx, viewer, thing.ID, u.kind, u.fileName, id, prepared, s.now())
	})
	inserted = err == nil
	return out, err
}

// answerAttachment runs a change in a transaction and answers the attachment it is about (the id that change returns) as
// it is stored after it.
func (s *server) answerAttachment(
	ctx context.Context, change func(tx *sql.Tx) (string, error),
) (*attachmentOutput, error) {
	var out *attachmentOutput
	err := store.InTx(ctx, s.DB, func(tx *sql.Tx) error {
		id, err := change(tx)
		if err != nil {
			return err
		}
		a, err := q.New(tx).AttachmentByID(ctx, id)
		if err != nil {
			return err
		}
		out = &attachmentOutput{attachmentOut(a)}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// visibleAttachment is the attachment, if the viewer of the request may see it. Its file is opened after the database
// has answered.
func (s *server) visibleAttachment(ctx context.Context, id string) (*q.Attachment, error) {
	var a *q.Attachment
	err := store.InTx(ctx, s.DB, func(tx *sql.Tx) error {
		var err error
		a, _, err = attachments.GetVisible(ctx, tx, auth.ViewerFrom(ctx), id)
		return err
	})
	return a, err
}

func attachmentNotFound() error { return apierr.New(http.StatusNotFound, "attachment_not_found", nil) }

// sendFile answers the file, whole or the part asked for (Range); 404 attachment_not_found when it isn't on the disk.
func sendFile(path, contentType string, headers http.Header) (*huma.StreamResponse, error) {
	file, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, attachmentNotFound()
	}
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	return &huma.StreamResponse{Body: func(ctx huma.Context) {
		defer file.Close()
		r, w := humago.Unwrap(ctx)
		for name, values := range headers {
			w.Header()[name] = values
		}
		w.Header().Set("Content-Type", contentType)
		// Private: a shared cache (a proxy) must never keep a receipt. nosniff: served as the type stored, never guessed
		w.Header().Set("Cache-Control", "private")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		// With it a browser can go on with a download that was cut off (If-Range)
		w.Header().Set("ETag", fmt.Sprintf(`"%x-%x"`, info.ModTime().UnixNano(), info.Size()))
		http.ServeContent(w, r, "", info.ModTime(), file)
	}}, nil
}

// inline is the Content-Disposition of a file shown in the browser, as Starlette writes it.
func inline(name string) string {
	const plain = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_.-~"
	const hex = "0123456789ABCDEF"
	var escaped strings.Builder
	for _, b := range []byte(name) {
		if strings.IndexByte(plain, b) >= 0 {
			escaped.WriteByte(b)
		} else {
			escaped.Write([]byte{'%', hex[b>>4], hex[b&0xf]})
		}
	}
	if escaped.String() == name {
		return `inline; filename="` + name + `"`
	}
	return "inline; filename*=utf-8''" + escaped.String()
}

// upload is the form of an upload.
type upload struct {
	kind, fileName, contentType string
	data                        []byte
}

// readUpload reads the form as it streams in. check says whether the viewer may upload a file of the kind: it is asked
// before the file is read (with "" when the kind comes after the file, as the page sends it) and again once the kind is
// known. Of a file that is too big only one byte past the limit is kept. FastAPI takes the last of repeated fields; so
// does this.
func readUpload(r *http.Request, check func(kind string) error) (upload, error) {
	var u upload
	body := http.MaxBytesReader(nil, r.Body, maxForm)
	r.Body = body
	// Also after a refusal the rest is read, for a client that sends its whole request before it looks at the answer: it
	// would find the connection closed. nginx needs no help: it passes on an answer that comes early, such as the login's
	// refusals, which read nothing
	defer io.Copy(io.Discard, body)
	reader, err := r.MultipartReader()
	if err != nil {
		return u, formInvalid(missing("kind"), missing("file"))
	}
	found, tooBig := false, false
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return u, formError(err)
		}
		_, params, _ := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
		fileName, isFile := params["filename"]
		switch name := params["name"]; {
		case name == "file" && isFile:
			if err := check(u.kind); err != nil {
				return u, err
			}
			data, err := io.ReadAll(io.LimitReader(part, files.MaxBytes+1))
			if err != nil {
				return u, formError(err)
			}
			u.fileName, u.contentType, found = fileName, part.Header.Get("Content-Type"), true
			u.data, tooBig = data, len(data) > files.MaxBytes
		case name == "kind" && !isFile:
			// Longer than any kind is no kind
			value, err := io.ReadAll(io.LimitReader(part, 20))
			if err != nil {
				return u, formError(err)
			}
			u.kind = string(value)
		}
	}
	var wrong []apierr.ValidationItem
	if u.kind == "" {
		wrong = append(wrong, missing("kind"))
	} else if !slices.Contains(attachmentKinds, u.kind) {
		wrong = append(wrong, apierr.ValidationItem{
			Type: "enum", Loc: []any{"body", "kind"},
			Msg: "Input should be 'PHOTO', 'MANUAL', 'RECEIPT', 'WARRANTY' or 'OTHER'",
		})
	}
	if !found {
		wrong = append(wrong, missing("file"))
	}
	if len(wrong) > 0 {
		return u, formInvalid(wrong...)
	}
	if err := check(u.kind); err != nil {
		return u, err
	}
	if tooBig {
		return u, fileTooLarge()
	}
	return u, nil
}

// missing is FastAPI's entry for a form without the field.
func missing(field string) apierr.ValidationItem {
	return apierr.ValidationItem{Type: "missing", Loc: []any{"body", field}, Msg: "Field required"}
}

func formInvalid(wrong ...apierr.ValidationItem) error {
	return &apierr.Error{Status: http.StatusUnprocessableEntity, Detail: wrong}
}

func fileTooLarge() error { return apierr.New(http.StatusRequestEntityTooLarge, "file_too_large", nil) }

// formError is a form that can't be read: past the limit of the whole form the file is too large; otherwise
// Starlette's 400.
func formError(err error) error {
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		return fileTooLarge()
	}
	return apierr.New(http.StatusBadRequest, "There was an error parsing the body", nil)
}
