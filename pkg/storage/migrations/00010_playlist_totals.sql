-- +goose Up

-- Number and length of the playable titles of each playlist. A stale or missing
-- row is computed in the background; reading never does.
CREATE TABLE playlist_totals (
	playlist_id uuid PRIMARY KEY,
	count       integer NOT NULL,
	duration_ms bigint NOT NULL,
	stale       boolean NOT NULL DEFAULT false
);

-- What changed since; each row names one of the three. Which playlists that
-- concerns is found later: while the change is written, another transaction
-- may not be visible yet. Rows are only ever added.
CREATE TABLE playlist_changes (
	playlist_id uuid,
	category_id uuid,
	media_id    uuid
);

CREATE INDEX playlist_items_media_idx ON playlist_items (media_id);

-- +goose StatementBegin
CREATE FUNCTION note_changed_playlists() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	INSERT INTO playlist_changes (playlist_id) SELECT DISTINCT playlist_id FROM changed;
	RETURN NULL;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION note_changed_categories() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	INSERT INTO playlist_changes (category_id) SELECT DISTINCT category_id FROM changed;
	RETURN NULL;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION note_changed_title() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	INSERT INTO playlist_changes (media_id) VALUES (NEW.id);
	RETURN NULL;
END $$;
-- +goose StatementEnd

-- An empty playlist leaves no other trace when it goes.
-- +goose StatementBegin
CREATE FUNCTION note_deleted_playlist() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	INSERT INTO playlist_changes (playlist_id) VALUES (OLD.id);
	RETURN NULL;
END $$;
-- +goose StatementEnd

CREATE TRIGGER playlist_deleted AFTER DELETE ON playlists
	FOR EACH ROW EXECUTE FUNCTION note_deleted_playlist();
CREATE TRIGGER playlist_items_added AFTER INSERT ON playlist_items
	REFERENCING NEW TABLE AS changed FOR EACH STATEMENT EXECUTE FUNCTION note_changed_playlists();
CREATE TRIGGER playlist_items_removed AFTER DELETE ON playlist_items
	REFERENCING OLD TABLE AS changed FOR EACH STATEMENT EXECUTE FUNCTION note_changed_playlists();
CREATE TRIGGER playlist_categories_added AFTER INSERT ON playlist_categories
	REFERENCING NEW TABLE AS changed FOR EACH STATEMENT EXECUTE FUNCTION note_changed_playlists();
CREATE TRIGGER playlist_categories_removed AFTER DELETE ON playlist_categories
	REFERENCING OLD TABLE AS changed FOR EACH STATEMENT EXECUTE FUNCTION note_changed_playlists();
CREATE TRIGGER media_categories_added AFTER INSERT ON media_categories
	REFERENCING NEW TABLE AS changed FOR EACH STATEMENT EXECUTE FUNCTION note_changed_categories();
CREATE TRIGGER media_categories_removed AFTER DELETE ON media_categories
	REFERENCING OLD TABLE AS changed FOR EACH STATEMENT EXECUTE FUNCTION note_changed_categories();
CREATE TRIGGER media_playable_changed AFTER UPDATE ON media FOR EACH ROW
	WHEN ((OLD.state = 'ready' OR NEW.state = 'ready')
		AND (OLD.state, OLD.duration_ms) IS DISTINCT FROM (NEW.state, NEW.duration_ms))
	EXECUTE FUNCTION note_changed_title();

-- +goose Down

DROP TRIGGER media_playable_changed ON media;
DROP TRIGGER media_categories_removed ON media_categories;
DROP TRIGGER media_categories_added ON media_categories;
DROP TRIGGER playlist_categories_removed ON playlist_categories;
DROP TRIGGER playlist_categories_added ON playlist_categories;
DROP TRIGGER playlist_items_removed ON playlist_items;
DROP TRIGGER playlist_items_added ON playlist_items;
DROP TRIGGER playlist_deleted ON playlists;
DROP FUNCTION note_deleted_playlist();
DROP FUNCTION note_changed_title();
DROP FUNCTION note_changed_categories();
DROP FUNCTION note_changed_playlists();
DROP INDEX playlist_items_media_idx;
DROP TABLE playlist_changes;
DROP TABLE playlist_totals;
