-- name: CreateCollection :exec
INSERT INTO collections (id, type, title, description, notes, artwork_url, owner_id, artist, release_date)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9);

-- name: AddCollectionItem :exec
INSERT INTO collection_items (collection_id, item_id, position, added_at)
VALUES ($1, $2, $3, $4);

-- name: RefreshCollectionItemCount :exec
UPDATE collections
SET item_count = (SELECT count(*) FROM collection_items WHERE collection_id = @id),
    updated_at = now()
WHERE id = @id;
