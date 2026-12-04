-- +goose Up

-- The subtitle under a collection: "Album - Nirvana" in the library and
-- "Album - 26 Sep 1991" on the detail screen. Playlists have neither, so both
-- are nullable; podcasts have an artist (the host) but no release date.
-- 'infinity' is a valid Postgres date that pgx cannot scan into a time.Time,
-- so one such row would fail every library page that shows it.
ALTER TABLE collections
    ADD COLUMN artist       text,
    ADD COLUMN release_date date CHECK (isfinite(release_date));

-- +goose Down
ALTER TABLE collections
    DROP COLUMN release_date,
    DROP COLUMN artist;
