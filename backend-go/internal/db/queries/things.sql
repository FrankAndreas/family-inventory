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

-- Every column, in the table's order: the parameters are a q.Thing.
-- name: InsertThing :exec
INSERT INTO things (id, name, manufacturer, model, shop, location, notes, owner_id, visibility, purchase_date, price_cents,
  price_entered_by, price_public, warranty_until, disposed_on, cover_id, created_by, created_at, updated_at, deleted_at,
  budget_transaction_id, budget_item_id, budget_asset_id)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdateThing :exec
UPDATE things SET name = ?, manufacturer = ?, model = ?, shop = ?, location = ?, notes = ?, owner_id = ?, visibility = ?,
  purchase_date = ?, price_cents = ?, price_entered_by = ?, price_public = ?, warranty_until = ?, disposed_on = ?,
  cover_id = ?, updated_at = ?
WHERE id = ?;

-- name: ThingToBin :exec
UPDATE things SET deleted_at = ?, updated_at = ? WHERE id = ?;

-- name: DisposeThing :exec
UPDATE things SET disposed_on = ?, updated_at = ? WHERE id = ?;

-- name: DeleteFieldsOfThing :exec
DELETE FROM thing_fields WHERE thing_id = ?;

-- name: InsertThingField :exec
INSERT INTO thing_fields (thing_id, position, label, value) VALUES (?, ?, ?, ?);

-- name: ClearCover :exec
UPDATE things SET cover_id = NULL, updated_at = ? WHERE id = ?;

-- name: RestoreThing :exec
UPDATE things SET deleted_at = NULL, updated_at = ? WHERE id = ?;

-- The fields go with their things, by cascade. So would the attachments: PurgeAttachments comes first and says which.
-- name: PurgeThings :execrows
DELETE FROM things WHERE deleted_at < sqlc.arg(cutoff);

-- What was bought with the booking or the investment of the budget (one purchase can be both), outside the bin, whoever may
-- see it. An empty id: none.
-- name: ThingsOfPurchase :many
SELECT * FROM things
WHERE deleted_at IS NULL
  AND ((budget_transaction_id = CAST(sqlc.arg(transaction_id) AS TEXT) AND budget_transaction_id <> '')
    OR (budget_asset_id = CAST(sqlc.arg(asset_id) AS TEXT) AND budget_asset_id <> ''));
