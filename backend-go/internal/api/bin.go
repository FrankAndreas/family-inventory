package api

// The bin: routes only; the rules are in package bin, what goes out in out.go.

import (
	"context"
	"database/sql"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/frankandreas/family-inventory/backend/internal/auth"
	"github.com/frankandreas/family-inventory/backend/internal/bin"
	"github.com/frankandreas/family-inventory/backend/internal/store"
)

func (s *server) registerBin() {
	tags := []string{"bin"}

	loggedIn(s, huma.Operation{
		OperationID: "list_bin", Method: http.MethodGet, Path: "/api/bin", Tags: tags, Summary: "List Bin",
	}, func(ctx context.Context, _ *struct{}) (*struct{ Body BinOut }, error) {
		viewer := auth.ViewerFrom(ctx)
		var out *struct{ Body BinOut }
		err := store.InTx(ctx, s.DB, func(tx *sql.Tx) error {
			things, err := bin.Things(ctx, tx, viewer)
			if err != nil {
				return err
			}
			attachments, err := bin.Attachments(ctx, tx, viewer)
			if err != nil {
				return err
			}
			out = &struct{ Body BinOut }{binOut(things, attachments)}
			return nil
		})
		return out, err
	})

	loggedIn(s, huma.Operation{
		OperationID: "restore_thing", Method: http.MethodPost, Path: "/api/bin/things/{thing_id}/restore", Tags: tags,
		Summary: "Restore Thing",
	}, func(ctx context.Context, in *struct {
		ThingID string `path:"thing_id"`
	}) (*thingOutput, error) {
		viewer := auth.ViewerFrom(ctx)
		return s.answerThing(ctx, viewer, func(tx *sql.Tx) (string, error) {
			return in.ThingID, bin.RestoreThing(ctx, tx, viewer, in.ThingID, s.now())
		})
	})

	loggedIn(s, huma.Operation{
		OperationID: "restore_attachment", Method: http.MethodPost, Path: "/api/bin/attachments/{attachment_id}/restore",
		Tags: tags, Summary: "Restore Attachment",
	}, func(ctx context.Context, in *attachmentPath) (*attachmentOutput, error) {
		return s.answerAttachment(ctx, func(tx *sql.Tx) (string, error) {
			return in.AttachmentID, bin.RestoreAttachment(ctx, tx, auth.ViewerFrom(ctx), in.AttachmentID)
		})
	})
}

// purgeBin removes what has been in the bin for too long, if that is due: beside the request, which neither waits for it
// nor ends it.
func (s *server) purgeBin(ctx context.Context) {
	ctx, now := context.WithoutCancel(ctx), s.now()
	if s.Purger.InBackground {
		go s.Purger.IfDue(ctx, now)
		return
	}
	s.Purger.IfDue(ctx, now)
}
