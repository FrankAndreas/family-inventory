-- name: ActiveUserByHubID :one
SELECT * FROM users WHERE hub_id = ? AND is_active = 1 LIMIT 1;

-- name: UserByID :one
SELECT * FROM users WHERE id = ?;

-- name: AllUsers :many
SELECT * FROM users ORDER BY id;

-- name: ActiveUsers :many
SELECT * FROM users WHERE is_active = 1 ORDER BY name_key;

-- name: SetUserName :exec
UPDATE users SET name = ?, name_key = ? WHERE id = ?;

-- name: UpdateUserFromHub :exec
UPDATE users SET name = ?, name_key = ?, role = ?, language = ?, theme = ?, is_active = 1 WHERE id = ?;

-- name: InsertUser :exec
INSERT INTO users (hub_id, name, name_key, role, language, theme, is_active, created_at)
VALUES (?, ?, ?, ?, ?, ?, 1, ?);

-- name: HideUser :exec
UPDATE users SET is_active = 0 WHERE id = ?;

-- name: RemovedPersonsThingsToParents :exec
UPDATE things SET visibility = 'PARENTS', updated_at = sqlc.arg(now) WHERE visibility = 'ONLY_ME' AND owner_id = sqlc.arg(owner_id);
