-- +goose Up

-- exactly one row once a backup was configured
CREATE TABLE backup (
	id               boolean PRIMARY KEY DEFAULT true CHECK (id),
	-- marks the targets this server writes to
	installation_id  uuid NOT NULL,
	-- target, contents and schedule
	settings         jsonb NOT NULL,
	-- the key pair backups are encrypted with; the private half is wrapped
	-- with the passphrase and never stored in clear
	key_id           text NOT NULL DEFAULT '',
	public_key       text NOT NULL DEFAULT '',
	wrapped_key      bytea,
	-- the last time of the schedule that was served
	scheduled_at     timestamptz,
	last_started_at  timestamptz,
	last_finished_at timestamptz,
	last_status      text NOT NULL DEFAULT '',
	last_error       text NOT NULL DEFAULT '',
	last_snapshot    text NOT NULL DEFAULT '',
	last_warnings    text[] NOT NULL DEFAULT '{}'
);

-- the login of an SFTP target; a table of its own, so no dump ever holds it
CREATE TABLE backup_secret (
	id          boolean PRIMARY KEY DEFAULT true CHECK (id),
	password    text NOT NULL DEFAULT '',
	private_key text NOT NULL DEFAULT ''
);

-- +goose Down

DROP TABLE backup_secret;
DROP TABLE backup;
