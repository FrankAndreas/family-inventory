-- name: ThingByID :one
SELECT * FROM things WHERE id = ?;

-- The visibility rule in SQL, once (visibility.CanSee says the same in Go; a test keeps them equal). is_parent is 0 or 1,
-- deleted 0 (the things outside the bin) or 1 (the bin's).
-- name: VisibleThings :many
SELECT * FROM things
WHERE (deleted_at IS NOT NULL) = CAST(sqlc.arg(deleted) AS INTEGER)
  AND (visibility = 'ALL'
    OR (visibility = 'PARENTS' AND (CAST(sqlc.arg(is_parent) AS INTEGER) = 1 OR owner_id = CAST(sqlc.arg(viewer_id) AS INTEGER)))
    OR (visibility = 'ONLY_ME' AND owner_id = CAST(sqlc.arg(viewer_id) AS INTEGER)))
ORDER BY created_at, id;

-- name: FieldsOfThings :many
SELECT * FROM thing_fields WHERE thing_id IN (sqlc.slice(thing_ids)) ORDER BY thing_id, position, id;

-- name: UsersByIDs :many
SELECT * FROM users WHERE id IN (sqlc.slice(ids));
