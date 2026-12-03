-- Versioning note: this migration exists only on the v26.06 release branch.
-- Its version is deliberately placed between the last v26.06 migration
-- (20260508135357) and the first main/v26.10-only migration (20261021100000),
-- so upgrading a v26.06 database to v26.10 applies the newer migrations in
-- order and goose never sees a "missing" (out-of-order) version.
-- main/v26.10 adds the same column with its own, later migration using
-- ADD COLUMN IF NOT EXISTS, which is a no-op on databases migrated here.
-- Do NOT copy this file to main.

-- +goose Up
-- +goose StatementBegin
ALTER TABLE im_contact.contact ADD COLUMN IF NOT EXISTS chat_display_name TEXT NOT NULL DEFAULT '';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE im_contact.contact DROP COLUMN IF EXISTS chat_display_name;
-- +goose StatementEnd
