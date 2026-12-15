-- name: AttachmentByID :one
SELECT * FROM attachments WHERE id = ?;

-- name: AttachmentsOfThings :many
SELECT * FROM attachments WHERE thing_id IN (sqlc.slice(thing_ids)) ORDER BY thing_id, created_at, rowid;

-- Every column, in the table's order: the parameters are a q.Attachment.
-- name: InsertAttachment :exec
INSERT INTO attachments (id, thing_id, kind, filename, content_type, size, has_thumbnail, uploaded_by, created_at, deleted_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: SetAttachmentKind :exec
UPDATE attachments SET kind = ? WHERE id = ?;

-- name: AttachmentToBin :exec
UPDATE attachments SET deleted_at = ? WHERE id = ?;

-- name: RestoreAttachment :exec
UPDATE attachments SET deleted_at = NULL WHERE id = ?;

-- What has been in the bin since before the cutoff, itself or with its thing. The ids are those of the rows deleted.
-- name: PurgeAttachments :many
DELETE FROM attachments
WHERE attachments.deleted_at < sqlc.arg(cutoff) OR attachments.thing_id IN (SELECT things.id FROM things WHERE things.deleted_at < sqlc.arg(cutoff))
RETURNING id;
