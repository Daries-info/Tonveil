-- +goose Up

CREATE TABLE streams (
	id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	name             text NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
	description      text NOT NULL DEFAULT '' CHECK (length(description) <= 1000),
	timezone         text NOT NULL DEFAULT 'UTC',
	grace_seconds    integer NOT NULL DEFAULT 60 CHECK (grace_seconds BETWEEN 0 AND 3600),
	-- NULL = no maximum wait, the current title always finishes
	max_wait_seconds integer CHECK (max_wait_seconds BETWEEN 1 AND 86400),
	dj_buffer_ms     integer NOT NULL DEFAULT 2000 CHECK (dj_buffer_ms BETWEEN 200 AND 10000),
	created_at       timestamptz NOT NULL DEFAULT now(),
	updated_at       timestamptz NOT NULL DEFAULT now()
);

-- The primary key prevents double use across all streams and port kinds.
CREATE TABLE stream_ports (
	port      integer PRIMARY KEY CHECK (port BETWEEN 1 AND 65535),
	stream_id uuid NOT NULL REFERENCES streams (id) ON DELETE CASCADE,
	kind      text NOT NULL CHECK (kind IN ('dj', 'listener')),
	UNIQUE (stream_id, kind)
);

CREATE TABLE api_keys (
	id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	name         text NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
	role         text NOT NULL CHECK (role IN ('admin', 'manager', 'operator', 'viewer')),
	-- first characters of the key, only to recognise it
	prefix       text NOT NULL,
	-- SHA-256 is enough because keys are 256 bits of randomness
	secret_hash  bytea NOT NULL UNIQUE,
	all_streams  boolean NOT NULL DEFAULT true,
	expires_at   timestamptz,
	revoked_at   timestamptz,
	last_used_at timestamptz,
	created_at   timestamptz NOT NULL DEFAULT now(),
	CHECK (role <> 'admin' OR all_streams)
);

-- When the last stream of a restricted key is deleted, all_streams stays
-- false, so the key sees nothing.
CREATE TABLE api_key_streams (
	key_id    uuid NOT NULL REFERENCES api_keys (id) ON DELETE CASCADE,
	stream_id uuid NOT NULL REFERENCES streams (id) ON DELETE CASCADE,
	PRIMARY KEY (key_id, stream_id)
);

CREATE TABLE dj_accounts (
	id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	username      text NOT NULL CHECK (username ~ '^[A-Za-z0-9_.-]{1,64}$'),
	display_name  text NOT NULL DEFAULT '' CHECK (length(display_name) <= 100),
	-- Argon2id in PHC format
	password_hash text NOT NULL,
	enabled       boolean NOT NULL DEFAULT true,
	created_at    timestamptz NOT NULL DEFAULT now(),
	updated_at    timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX dj_accounts_username_key ON dj_accounts (lower(username));

CREATE TABLE dj_stream_access (
	dj_id     uuid NOT NULL REFERENCES dj_accounts (id) ON DELETE CASCADE,
	stream_id uuid NOT NULL REFERENCES streams (id) ON DELETE CASCADE,
	PRIMARY KEY (dj_id, stream_id)
);

-- exactly one row
CREATE TABLE settings (
	id                          boolean PRIMARY KEY DEFAULT true CHECK (id),
	port_range_min              integer NOT NULL DEFAULT 8000,
	port_range_max              integer NOT NULL DEFAULT 8999,
	auth_failure_limit          integer NOT NULL DEFAULT 10 CHECK (auth_failure_limit BETWEEN 1 AND 1000),
	auth_failure_window_seconds integer NOT NULL DEFAULT 300 CHECK (auth_failure_window_seconds BETWEEN 10 AND 86400),
	updated_at                  timestamptz NOT NULL DEFAULT now(),
	CHECK (port_range_min >= 1024 AND port_range_max <= 65535 AND port_range_min < port_range_max)
);

INSERT INTO settings DEFAULT VALUES;

-- exactly one row, created on first start
CREATE TABLE tls_certificate (
	id          boolean PRIMARY KEY DEFAULT true CHECK (id),
	cert_pem    text NOT NULL,
	key_pem     text NOT NULL,
	self_signed boolean NOT NULL,
	updated_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE audit_log (
	id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	at            timestamptz NOT NULL DEFAULT now(),
	-- no foreign key: entries stay readable without the key.
	-- NULL = admin key from .env or the command line
	actor_key_id  uuid,
	actor_name    text NOT NULL,
	action        text NOT NULL,
	resource_type text NOT NULL,
	resource_id   text NOT NULL DEFAULT '',
	changes       jsonb NOT NULL DEFAULT '{}'
);

-- +goose Down

DROP TABLE audit_log;
DROP TABLE tls_certificate;
DROP TABLE settings;
DROP TABLE dj_stream_access;
DROP TABLE dj_accounts;
DROP TABLE api_key_streams;
DROP TABLE api_keys;
DROP TABLE stream_ports;
DROP TABLE streams;
