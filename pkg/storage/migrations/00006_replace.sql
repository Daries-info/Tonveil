-- +goose Up

-- A saved position only fits the file it was measured in.
ALTER TABLE autodj_state ADD COLUMN checksum bytea;
UPDATE autodj_state s SET checksum = m.checksum FROM media m WHERE m.id = s.media_id;

-- +goose Down

ALTER TABLE autodj_state DROP COLUMN checksum;
