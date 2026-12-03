-- Versioning note: v26.06 adds the same column with its own migration
-- 20260610000000_add_contact_chat_display_name.sql, placed before the first
-- main/v26.10-only migration so goose never sees an out-of-order version.
-- This main migration uses ADD COLUMN IF NOT EXISTS, so it is a no-op on
-- databases already migrated on v26.06.

-- +goose Up
-- +goose StatementBegin
ALTER TABLE im_contact.contact ADD COLUMN IF NOT EXISTS chat_display_name TEXT NOT NULL DEFAULT '';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE im_contact.contact DROP COLUMN IF EXISTS chat_display_name;
-- +goose StatementEnd
