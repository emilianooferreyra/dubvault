-- name: PlayableItemExists :one
SELECT EXISTS (SELECT 1 FROM playable_items WHERE id = @id);

-- Re-transcoding an item replaces its asset row, cover included: a new file
-- without a cover leaves the item without one.
-- name: UpsertAsset :exec
INSERT INTO assets (item_id, manifest_path, renditions, artwork_path)
VALUES (@item_id, @manifest_path, @renditions, @artwork_path)
ON CONFLICT (item_id) DO UPDATE
SET manifest_path = EXCLUDED.manifest_path,
    renditions    = EXCLUDED.renditions,
    artwork_path  = EXCLUDED.artwork_path,
    created_at    = now();

-- name: GetAssetManifest :one
SELECT manifest_path FROM assets WHERE item_id = @item_id;

-- name: GetAssetArtwork :one
SELECT artwork_path FROM assets WHERE item_id = @item_id;
