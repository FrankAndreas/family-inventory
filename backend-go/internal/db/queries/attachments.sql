-- name: AttachmentByID :one
SELECT * FROM attachments WHERE id = ?;

-- name: AttachmentsOfThings :many
SELECT * FROM attachments WHERE thing_id IN (sqlc.slice(thing_ids)) ORDER BY thing_id, created_at, rowid;
