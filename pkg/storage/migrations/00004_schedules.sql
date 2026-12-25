-- +goose Up

-- There is no queue of requested titles: only the programme decides what plays.
DROP TABLE autodj_queue;

UPDATE play_log SET source = 'autodj' WHERE source = 'queue';
ALTER TABLE play_log DROP CONSTRAINT play_log_source_check;
ALTER TABLE play_log ADD CONSTRAINT play_log_source_check CHECK (source IN ('autodj', 'insert', 'dj'));

ALTER TABLE streams
	-- 0 switches the crossfade off
	ADD COLUMN crossfade_ms integer NOT NULL DEFAULT 0 CHECK (crossfade_ms BETWEEN 0 AND 10000);

-- The default category and the default playlist of the system. They cannot be
-- deleted; new music goes into the category, and a stream without an own base
-- playlist plays the playlist.
ALTER TABLE categories ADD COLUMN is_default boolean NOT NULL DEFAULT false;
CREATE UNIQUE INDEX categories_default_key ON categories (is_default) WHERE is_default;
ALTER TABLE playlists ADD COLUMN is_default boolean NOT NULL DEFAULT false;
CREATE UNIQUE INDEX playlists_default_key ON playlists (is_default) WHERE is_default;

INSERT INTO categories (name, is_default) VALUES ('Default', true)
	ON CONFLICT ((lower(name))) DO UPDATE SET is_default = true;
INSERT INTO playlists (name, kind, shuffle, is_default) VALUES ('Default', 'categories', true, true);
INSERT INTO playlist_categories (playlist_id, category_id)
	SELECT p.id, c.id FROM playlists p, categories c WHERE p.is_default AND c.is_default;
INSERT INTO media_categories (media_id, category_id)
	SELECT m.id, c.id FROM media m, categories c WHERE m.type = 'music' AND c.is_default
	ON CONFLICT DO NOTHING;

-- Playlists that play at certain times instead of the base playlist.
CREATE TABLE schedules (
	id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	stream_id    uuid NOT NULL REFERENCES streams (id) ON DELETE CASCADE,
	name         text NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
	-- NO ACTION, not RESTRICT: deleting a stream also deletes its playlists
	playlist_id  uuid NOT NULL REFERENCES playlists (id),
	priority     integer NOT NULL DEFAULT 50 CHECK (priority BETWEEN 0 AND 100),
	enabled      boolean NOT NULL DEFAULT true,
	-- 1 = Monday ... 7 = Sunday; empty = every day
	weekdays     smallint[] NOT NULL DEFAULT '{}' CHECK (weekdays <@ ARRAY[1, 2, 3, 4, 5, 6, 7]::smallint[]),
	-- minutes after midnight in the zone of the stream; both or none
	start_minute integer CHECK (start_minute BETWEEN 0 AND 1439),
	end_minute   integer CHECK (end_minute BETWEEN 0 AND 1439),
	from_date    date,
	to_date      date,
	-- a playlist that plays in order starts over every time
	from_start   boolean NOT NULL DEFAULT false,
	-- it starts over when it is through; else the schedule is done
	repeat       boolean NOT NULL DEFAULT true,
	created_at   timestamptz NOT NULL DEFAULT now(),
	updated_at   timestamptz NOT NULL DEFAULT now(),
	CHECK ((start_minute IS NULL) = (end_minute IS NULL)),
	CHECK (start_minute <> end_minute),
	CHECK (to_date >= from_date)
);

CREATE INDEX schedules_stream_idx ON schedules (stream_id);

-- Titles that run between others, such as jingles and ads.
CREATE TABLE inserts (
	id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	stream_id     uuid NOT NULL REFERENCES streams (id) ON DELETE CASCADE,
	name          text NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
	playlist_id   uuid NOT NULL REFERENCES playlists (id),
	priority      integer NOT NULL DEFAULT 50 CHECK (priority BETWEEN 0 AND 100),
	enabled       boolean NOT NULL DEFAULT true,
	weekdays      smallint[] NOT NULL DEFAULT '{}' CHECK (weekdays <@ ARRAY[1, 2, 3, 4, 5, 6, 7]::smallint[]),
	start_minute  integer CHECK (start_minute BETWEEN 0 AND 1439),
	end_minute    integer CHECK (end_minute BETWEEN 0 AND 1439),
	from_date     date,
	to_date       date,
	-- titles per run
	count         integer NOT NULL DEFAULT 1 CHECK (count BETWEEN 1 AND 10),
	-- exactly one of the three says when it is due
	every_minutes integer CHECK (every_minutes BETWEEN 1 AND 1440),
	every_songs   integer CHECK (every_songs BETWEEN 1 AND 1000),
	at_minutes    smallint[] CHECK (cardinality(at_minutes) BETWEEN 1 AND 60
		AND 0 <= ALL (at_minutes) AND 59 >= ALL (at_minutes)),
	created_at    timestamptz NOT NULL DEFAULT now(),
	updated_at    timestamptz NOT NULL DEFAULT now(),
	CHECK ((start_minute IS NULL) = (end_minute IS NULL)),
	CHECK (start_minute <> end_minute),
	CHECK (to_date >= from_date),
	CHECK (num_nonnulls(every_minutes, every_songs, at_minutes) = 1)
);

CREATE INDEX inserts_stream_idx ON inserts (stream_id);

-- The run of a schedule that starts over or plays only once.
CREATE TABLE schedule_state (
	schedule_id uuid PRIMARY KEY REFERENCES schedules (id) ON DELETE CASCADE,
	-- day the run started
	day         date NOT NULL,
	-- playlist the run goes through and minute its window starts, -1 for all
	-- day; a change of either starts a new run
	playlist_id uuid NOT NULL,
	start_minute integer NOT NULL,
	item_id     uuid NOT NULL,
	position    integer NOT NULL,
	-- entries of the playlist the run has passed
	done        integer NOT NULL
);

-- What an insert counted since it ran the last time.
CREATE TABLE insert_state (
	insert_id   uuid PRIMARY KEY REFERENCES inserts (id) ON DELETE CASCADE,
	since       timestamptz NOT NULL,
	songs       integer NOT NULL DEFAULT 0,
	-- the fixed minute it ran for last
	served_mark timestamptz,
	item_id     uuid,
	position    integer NOT NULL DEFAULT 0
);

-- A title that continues after a restart keeps where it came from.
ALTER TABLE autodj_state
	ADD COLUMN source      text NOT NULL DEFAULT 'autodj' CHECK (source IN ('autodj', 'insert')),
	ADD COLUMN schedule_id uuid,
	ADD COLUMN insert_id   uuid;

-- +goose Down

ALTER TABLE autodj_state DROP COLUMN source, DROP COLUMN schedule_id, DROP COLUMN insert_id;
DROP TABLE insert_state;
DROP TABLE schedule_state;
DROP TABLE inserts;
DROP TABLE schedules;
UPDATE streams SET base_playlist_id = NULL
	WHERE base_playlist_id IN (SELECT id FROM playlists WHERE is_default);
DELETE FROM playlists WHERE is_default;
ALTER TABLE playlists DROP COLUMN is_default;
ALTER TABLE categories DROP COLUMN is_default;
ALTER TABLE streams DROP COLUMN crossfade_ms;

UPDATE play_log SET source = 'autodj' WHERE source = 'insert';
ALTER TABLE play_log DROP CONSTRAINT play_log_source_check;
ALTER TABLE play_log ADD CONSTRAINT play_log_source_check CHECK (source IN ('autodj', 'queue', 'dj'));

CREATE TABLE autodj_queue (
	id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	stream_id  uuid NOT NULL REFERENCES streams (id) ON DELETE CASCADE,
	media_id   uuid NOT NULL REFERENCES media (id) ON DELETE CASCADE,
	rank       bigint NOT NULL,
	created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX autodj_queue_order_idx ON autodj_queue (stream_id, rank);
