-- +goose Up

-- The item's cover, a square JPEG the transcoder extracts from the file's
-- embedded picture. Relative to MEDIA_DIR, like manifest_path. NULL when the
-- file had no cover.
ALTER TABLE assets ADD COLUMN artwork_path text;

-- +goose Down
ALTER TABLE assets DROP COLUMN artwork_path;
