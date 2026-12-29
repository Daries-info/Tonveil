-- +goose Up

-- A copy like artist and title, so later changes of a title do not alter the
-- history. NULL for DJ programs and for entries whose title is gone.
ALTER TABLE play_log ADD COLUMN media_type text CHECK (media_type IN ('music', 'jingle', 'ad', 'other'));
UPDATE play_log p SET media_type = m.type FROM media m WHERE m.id = p.media_id;

-- +goose Down

ALTER TABLE play_log DROP COLUMN media_type;
