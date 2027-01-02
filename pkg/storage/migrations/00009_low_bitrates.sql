-- +goose Up

ALTER TABLE streams
	DROP CONSTRAINT streams_listener_bitrates_check,
	ADD CONSTRAINT streams_listener_bitrates_check
		CHECK (listener_bitrates <@ '{64,96,128,192,256,320}'::integer[] AND cardinality(listener_bitrates) > 0),
	ALTER COLUMN listener_bitrates SET DEFAULT '{64,96,128,192,256,320}';

-- Streams which offered everything keep doing so.
UPDATE streams SET listener_bitrates = '{64,96}'::integer[] || listener_bitrates
	WHERE listener_bitrates @> '{128,192,256,320}'::integer[];

-- +goose Down

-- The checks would refuse a list which is empty for a moment.
ALTER TABLE streams DROP CONSTRAINT streams_listener_bitrates_check;

UPDATE streams SET listener_bitrates = array_remove(array_remove(listener_bitrates, 64), 96);
UPDATE streams SET listener_bitrates = '{128}' WHERE cardinality(listener_bitrates) = 0;

ALTER TABLE streams
	ADD CONSTRAINT streams_listener_bitrates_check
		CHECK (listener_bitrates <@ '{128,192,256,320}'::integer[] AND cardinality(listener_bitrates) > 0),
	ALTER COLUMN listener_bitrates SET DEFAULT '{128,192,256,320}';
