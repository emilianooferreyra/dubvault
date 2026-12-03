-- name: AddToLibrary :exec
INSERT INTO user_library (user_id, collection_id, added_at, last_listened_at)
VALUES ($1, $2, $3, $4);
