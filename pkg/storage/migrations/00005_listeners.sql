-- +goose Up

ALTER TABLE streams
	-- what listeners may choose besides MP3 at the default bitrate
	ADD COLUMN listener_formats  text[]    NOT NULL DEFAULT '{mp3,aac,opus}'
		CHECK (listener_formats <@ '{mp3,aac,opus}'::text[] AND cardinality(listener_formats) > 0),
	ADD COLUMN listener_bitrates integer[] NOT NULL DEFAULT '{128,192,256,320}'
		CHECK (listener_bitrates <@ '{128,192,256,320}'::integer[] AND cardinality(listener_bitrates) > 0),
	-- a new Ogg link with the title whenever it changes
	ADD COLUMN opus_titles       boolean   NOT NULL DEFAULT false;

ALTER TABLE settings
	ADD COLUMN listener_retention_days integer NOT NULL DEFAULT 90
		CHECK (listener_retention_days BETWEEN 32 AND 400);

-- One connection of a listener, or several that followed each other closely.
CREATE TABLE listener_sessions (
	id         uuid PRIMARY KEY,
	stream_id  uuid NOT NULL REFERENCES streams (id) ON DELETE CASCADE,
	-- HMAC of address and user agent, never the address itself
	listener   bytea NOT NULL,
	country    text NOT NULL DEFAULT '',
	format     text NOT NULL,
	bitrate    integer NOT NULL,
	started_at timestamptz NOT NULL,
	ended_at   timestamptz,
	bytes      bigint NOT NULL DEFAULT 0,
	-- the listener had a session on an earlier day
	is_returning boolean NOT NULL
);
CREATE INDEX listener_sessions_listener_idx ON listener_sessions (stream_id, listener, started_at);
-- who was there on a day, and the running sessions
CREATE INDEX listener_sessions_end_idx ON listener_sessions (stream_id, ended_at);
CREATE INDEX listener_sessions_prune_idx ON listener_sessions (ended_at);

-- Sums, kept for good. Hours are those of the time zone of the stream.
CREATE TABLE listener_hours (
	stream_id uuid NOT NULL REFERENCES streams (id) ON DELETE CASCADE,
	hour      timestamptz NOT NULL,
	country   text NOT NULL,
	format    text NOT NULL,
	bitrate   integer NOT NULL,
	sessions  bigint NOT NULL DEFAULT 0,
	seconds   bigint NOT NULL DEFAULT 0,
	bytes     bigint NOT NULL DEFAULT 0,
	PRIMARY KEY (stream_id, hour, country, format, bitrate)
);

CREATE TABLE listener_peaks (
	stream_id uuid NOT NULL REFERENCES streams (id) ON DELETE CASCADE,
	hour      timestamptz NOT NULL,
	listeners integer NOT NULL,
	PRIMARY KEY (stream_id, hour)
);

-- Different listeners cannot be added up, so they are kept per day and month.
CREATE TABLE listener_days (
	stream_id uuid NOT NULL REFERENCES streams (id) ON DELETE CASCADE,
	day       date NOT NULL,
	listeners integer NOT NULL,
	returning_listeners integer NOT NULL,
	PRIMARY KEY (stream_id, day)
);

CREATE TABLE listener_months (
	stream_id uuid NOT NULL REFERENCES streams (id) ON DELETE CASCADE,
	month     date NOT NULL,
	listeners integer NOT NULL,
	returning_listeners integer NOT NULL,
	PRIMARY KEY (stream_id, month)
);

-- The last batch written per stream, so a repeated write does not count twice.
CREATE TABLE listener_batches (
	stream_id uuid PRIMARY KEY REFERENCES streams (id) ON DELETE CASCADE,
	batch     bigint NOT NULL
);

-- exactly one row
CREATE TABLE stats_state (
	id         boolean PRIMARY KEY DEFAULT true CHECK (id),
	-- secret of the pseudonyms
	key        bytea NOT NULL,
	flushed_at timestamptz NOT NULL DEFAULT now()
);

-- exactly one row while GeoLite2 is configured
CREATE TABLE geoip (
	id            boolean PRIMARY KEY DEFAULT true CHECK (id),
	account_id    text NOT NULL,
	license_key   text NOT NULL,
	database      bytea,
	built_at      timestamptz,
	-- the Last-Modified of the download, to notice a new release
	version       text NOT NULL DEFAULT '',
	checked_at    timestamptz,
	downloaded_at timestamptz,
	last_error    text NOT NULL DEFAULT ''
);

-- +goose Down

DROP TABLE geoip;
DROP TABLE stats_state;
DROP TABLE listener_batches;
DROP TABLE listener_months;
DROP TABLE listener_days;
DROP TABLE listener_peaks;
DROP TABLE listener_hours;
DROP TABLE listener_sessions;
ALTER TABLE settings DROP COLUMN listener_retention_days;
ALTER TABLE streams DROP COLUMN listener_formats, DROP COLUMN listener_bitrates, DROP COLUMN opus_titles;
