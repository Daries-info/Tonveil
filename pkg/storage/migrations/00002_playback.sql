-- +goose Up

ALTER TABLE streams
	-- whether the stream is meant to run; restored after a server restart
	ADD COLUMN enabled         boolean NOT NULL DEFAULT false,
	ADD COLUMN default_bitrate integer NOT NULL DEFAULT 128 CHECK (default_bitrate IN (128, 192, 256, 320));

ALTER TABLE settings
	ADD COLUMN max_encoders         integer NOT NULL DEFAULT 20 CHECK (max_encoders BETWEEN 1 AND 1000),
	ADD COLUMN max_listeners        integer NOT NULL DEFAULT 10000 CHECK (max_listeners BETWEEN 1 AND 1000000),
	ADD COLUMN max_listeners_per_ip integer NOT NULL DEFAULT 50 CHECK (max_listeners_per_ip BETWEEN 1 AND 1000000);

-- +goose Down

ALTER TABLE settings DROP COLUMN max_encoders, DROP COLUMN max_listeners, DROP COLUMN max_listeners_per_ip;
ALTER TABLE streams DROP COLUMN enabled, DROP COLUMN default_bitrate;
