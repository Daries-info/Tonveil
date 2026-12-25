-- +goose Up

-- Directories that hold the titles of the library. Only the server stores files
-- in them.
CREATE TABLE storage_locations (
	id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	name          text NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
	-- directory below the media root, "." for the root itself
	path          text NOT NULL UNIQUE,
	-- free space that uploads must leave untouched
	reserve_bytes bigint NOT NULL DEFAULT 1073741824 CHECK (reserve_bytes >= 0),
	last_check_at timestamptz,
	last_check    jsonb,
	created_at    timestamptz NOT NULL DEFAULT now(),
	updated_at    timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE media (
	id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	location_id      uuid NOT NULL REFERENCES storage_locations (id) ON DELETE CASCADE,
	-- below the location, with slashes
	path             text NOT NULL,
	size             bigint NOT NULL,
	modified_at      timestamptz NOT NULL,
	-- SHA-256 of the file
	checksum         bytea NOT NULL,
	-- SHA-256 of the audio data alone: the same recording with other tags or
	-- another cover is a duplicate
	audio_hash       bytea,
	-- name the file had when it was uploaded or imported
	original_name    text NOT NULL DEFAULT '' CHECK (length(original_name) <= 500),
	type             text NOT NULL CHECK (type IN ('music', 'jingle', 'ad', 'other')),
	-- only ready titles are played; needs_info ones lack the artist; removed
	-- ones do not come back by themselves
	state            text NOT NULL DEFAULT 'pending'
		CHECK (state IN ('pending', 'ready', 'needs_info', 'failed', 'missing', 'removed')),
	title            text NOT NULL DEFAULT '' CHECK (length(title) <= 500),
	artist           text NOT NULL DEFAULT '' CHECK (length(artist) <= 500),
	album            text NOT NULL DEFAULT '' CHECK (length(album) <= 500),
	genre            text NOT NULL DEFAULT '' CHECK (length(genre) <= 100),
	year             integer CHECK (year BETWEEN 1 AND 9999),
	-- ffmpeg input format
	format           text NOT NULL,
	duration_ms      integer NOT NULL DEFAULT 0,
	-- positions from the start of the title, set through the API
	start_cut_ms     integer CHECK (start_cut_ms >= 0),
	end_cut_ms       integer CHECK (end_cut_ms > 0),
	-- positions of the first and last audible sample, found by the analysis
	audio_start_ms   integer,
	audio_end_ms     integer,
	loudness_lufs    real,
	peak_db          real,
	error            text NOT NULL DEFAULT '',
	created_at       timestamptz NOT NULL DEFAULT now(),
	updated_at       timestamptz NOT NULL DEFAULT now(),
	UNIQUE (location_id, path),
	CHECK (end_cut_ms IS NULL OR start_cut_ms IS NULL OR end_cut_ms > start_cut_ms)
);

CREATE UNIQUE INDEX media_audio_hash_key ON media (audio_hash);
CREATE INDEX media_state_idx ON media (state);

CREATE TABLE categories (
	id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	name       text NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
	created_at timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX categories_name_key ON categories (lower(name));

CREATE TABLE media_categories (
	media_id    uuid NOT NULL REFERENCES media (id) ON DELETE CASCADE,
	category_id uuid NOT NULL REFERENCES categories (id) ON DELETE CASCADE,
	PRIMARY KEY (media_id, category_id)
);

CREATE INDEX media_categories_category_idx ON media_categories (category_id);

-- Directories that are emptied into the library. They never overlap a storage
-- location.
CREATE TABLE import_folders (
	id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	name        text NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
	-- directory below the media root
	path        text NOT NULL UNIQUE,
	-- type of the titles imported from here
	type        text NOT NULL CHECK (type IN ('music', 'jingle', 'ad', 'other')),
	last_run_at timestamptz,
	last_result jsonb,
	created_at  timestamptz NOT NULL DEFAULT now(),
	updated_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE import_folder_categories (
	folder_id   uuid NOT NULL REFERENCES import_folders (id) ON DELETE CASCADE,
	category_id uuid NOT NULL REFERENCES categories (id) ON DELETE CASCADE,
	PRIMARY KEY (folder_id, category_id)
);

-- Days of a title that do not have the default level "low". The ranges of one
-- title never overlap.
CREATE TABLE rotation_plan (
	media_id uuid NOT NULL REFERENCES media (id) ON DELETE CASCADE,
	from_day date NOT NULL,
	to_day   date NOT NULL,
	level    text NOT NULL CHECK (level IN ('low', 'medium', 'high')),
	PRIMARY KEY (media_id, from_day),
	CHECK (to_day >= from_day)
);

CREATE TABLE playlists (
	id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	name       text NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
	-- NULL = usable by all streams
	stream_id  uuid REFERENCES streams (id) ON DELETE CASCADE,
	kind       text NOT NULL CHECK (kind IN ('tracks', 'categories')),
	-- category playlists are always shuffled
	shuffle    boolean NOT NULL DEFAULT false,
	created_at timestamptz NOT NULL DEFAULT now(),
	updated_at timestamptz NOT NULL DEFAULT now(),
	CHECK (kind = 'tracks' OR shuffle)
);

CREATE TABLE playlist_items (
	id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	playlist_id uuid NOT NULL REFERENCES playlists (id) ON DELETE CASCADE,
	media_id    uuid NOT NULL REFERENCES media (id) ON DELETE CASCADE,
	position    integer NOT NULL
);

CREATE INDEX playlist_items_order_idx ON playlist_items (playlist_id, position);

CREATE TABLE playlist_categories (
	playlist_id uuid NOT NULL REFERENCES playlists (id) ON DELETE CASCADE,
	category_id uuid NOT NULL REFERENCES categories (id) ON DELETE CASCADE,
	PRIMARY KEY (playlist_id, category_id)
);

ALTER TABLE streams
	ADD COLUMN autodj_enabled   boolean NOT NULL DEFAULT false,
	-- NO ACTION, not RESTRICT: deleting a stream also deletes its playlists
	ADD COLUMN base_playlist_id uuid REFERENCES playlists (id);

-- Where each stream is in a playlist that plays in order. item_id may be gone,
-- then playback continues at the same position.
CREATE TABLE playlist_positions (
	stream_id   uuid NOT NULL REFERENCES streams (id) ON DELETE CASCADE,
	playlist_id uuid NOT NULL REFERENCES playlists (id) ON DELETE CASCADE,
	item_id     uuid NOT NULL,
	position    integer NOT NULL,
	PRIMARY KEY (stream_id, playlist_id)
);

CREATE TABLE autodj_queue (
	id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	stream_id  uuid NOT NULL REFERENCES streams (id) ON DELETE CASCADE,
	media_id   uuid NOT NULL REFERENCES media (id) ON DELETE CASCADE,
	rank       bigint NOT NULL,
	created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX autodj_queue_order_idx ON autodj_queue (stream_id, rank);

-- The title a stream was playing, so it continues there after a restart.
CREATE TABLE autodj_state (
	stream_id   uuid PRIMARY KEY REFERENCES streams (id) ON DELETE CASCADE,
	media_id    uuid NOT NULL REFERENCES media (id) ON DELETE CASCADE,
	position_ms integer NOT NULL,
	log_id      bigint,
	saved_at    timestamptz NOT NULL DEFAULT now()
);

-- Last use of a title per stream, for the rotation distances.
CREATE TABLE media_plays (
	stream_id uuid NOT NULL REFERENCES streams (id) ON DELETE CASCADE,
	media_id  uuid NOT NULL REFERENCES media (id) ON DELETE CASCADE,
	at        timestamptz NOT NULL,
	PRIMARY KEY (stream_id, media_id)
);

CREATE INDEX media_plays_recent_idx ON media_plays (stream_id, at);

-- What was on air. No foreign keys: entries stay when titles or streams go.
CREATE TABLE play_log (
	id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	stream_id  uuid NOT NULL,
	media_id   uuid,
	source     text NOT NULL CHECK (source IN ('autodj', 'queue', 'dj')),
	artist     text NOT NULL DEFAULT '',
	title      text NOT NULL,
	dj_name    text NOT NULL DEFAULT '',
	started_at timestamptz NOT NULL,
	played_ms  integer NOT NULL DEFAULT 0
);

CREATE INDEX play_log_stream_idx ON play_log (stream_id, started_at);
CREATE INDEX play_log_age_idx ON play_log (started_at);

ALTER TABLE settings
	ADD COLUMN rotation_low_hours      integer NOT NULL DEFAULT 24 CHECK (rotation_low_hours BETWEEN 0 AND 720),
	ADD COLUMN rotation_medium_hours   integer NOT NULL DEFAULT 6 CHECK (rotation_medium_hours BETWEEN 0 AND 720),
	ADD COLUMN rotation_high_hours     integer NOT NULL DEFAULT 3 CHECK (rotation_high_hours BETWEEN 0 AND 720),
	ADD COLUMN weight_low              integer NOT NULL DEFAULT 1 CHECK (weight_low BETWEEN 1 AND 100),
	ADD COLUMN weight_medium           integer NOT NULL DEFAULT 2 CHECK (weight_medium BETWEEN 1 AND 100),
	ADD COLUMN weight_high             integer NOT NULL DEFAULT 3 CHECK (weight_high BETWEEN 1 AND 100),
	ADD COLUMN artist_distance_minutes integer NOT NULL DEFAULT 120 CHECK (artist_distance_minutes BETWEEN 0 AND 10080),
	ADD COLUMN loudness_normalization  boolean NOT NULL DEFAULT true,
	ADD COLUMN loudness_target_lufs    integer NOT NULL DEFAULT -14 CHECK (loudness_target_lufs BETWEEN -30 AND -5),
	ADD COLUMN skip_silence            boolean NOT NULL DEFAULT true,
	ADD COLUMN max_upload_mb           integer NOT NULL DEFAULT 1024 CHECK (max_upload_mb BETWEEN 1 AND 102400),
	ADD COLUMN history_retention_days  integer NOT NULL DEFAULT 400 CHECK (history_retention_days BETWEEN 1 AND 36500),
	-- 0 imports only on request
	ADD COLUMN import_interval_minutes integer NOT NULL DEFAULT 5 CHECK (import_interval_minutes BETWEEN 0 AND 1440),
	ADD COLUMN import_batch_size       integer NOT NULL DEFAULT 100 CHECK (import_batch_size BETWEEN 1 AND 10000),
	-- how long a file must stay unchanged before it is imported
	ADD COLUMN import_settle_seconds   integer NOT NULL DEFAULT 60 CHECK (import_settle_seconds BETWEEN 1 AND 3600);

-- +goose Down

ALTER TABLE settings
	DROP COLUMN rotation_low_hours, DROP COLUMN rotation_medium_hours, DROP COLUMN rotation_high_hours,
	DROP COLUMN weight_low, DROP COLUMN weight_medium, DROP COLUMN weight_high,
	DROP COLUMN artist_distance_minutes, DROP COLUMN loudness_normalization, DROP COLUMN loudness_target_lufs,
	DROP COLUMN skip_silence, DROP COLUMN max_upload_mb, DROP COLUMN history_retention_days,
	DROP COLUMN import_interval_minutes, DROP COLUMN import_batch_size, DROP COLUMN import_settle_seconds;
DROP TABLE play_log;
DROP TABLE media_plays;
DROP TABLE autodj_state;
DROP TABLE autodj_queue;
DROP TABLE playlist_positions;
ALTER TABLE streams DROP COLUMN autodj_enabled, DROP COLUMN base_playlist_id;
DROP TABLE playlist_categories;
DROP TABLE playlist_items;
DROP TABLE playlists;
DROP TABLE rotation_plan;
DROP TABLE import_folder_categories;
DROP TABLE import_folders;
DROP TABLE media_categories;
DROP TABLE categories;
DROP TABLE media;
DROP TABLE storage_locations;
