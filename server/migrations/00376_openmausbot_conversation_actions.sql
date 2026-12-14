-- +goose Up
ALTER TABLE openmausbot_conversation_mappings
    ADD COLUMN conversation_mark text NOT NULL DEFAULT 'none' CHECK (conversation_mark IN ('none','pinned','archived')),
    ADD COLUMN participant_bot_ids text[] NOT NULL DEFAULT '{}' CHECK (cardinality(participant_bot_ids) <= 16),
    ADD COLUMN fork_source_id text REFERENCES openmausbot_conversation_mappings(conversation_id) ON DELETE RESTRICT;

-- +goose Down
ALTER TABLE openmausbot_conversation_mappings
    DROP COLUMN fork_source_id,
    DROP COLUMN participant_bot_ids,
    DROP COLUMN conversation_mark;
