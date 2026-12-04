-- name: PlayableItemExists :one
SELECT EXISTS (SELECT 1 FROM playable_items WHERE id = @id);

-- Re-transcoding an item replaces its asset row.
-- name: UpsertAsset :exec
INSERT INTO assets (item_id, manifest_path, renditions)
VALUES (@item_id, @manifest_path, @renditions)
ON CONFLICT (item_id) DO UPDATE
SET manifest_path = EXCLUDED.manifest_path,
    renditions    = EXCLUDED.renditions,
    created_at    = now();

-- name: GetAssetManifest :one
SELECT manifest_path FROM assets WHERE item_id = @item_id;
