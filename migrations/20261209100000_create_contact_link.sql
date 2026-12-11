-- +goose Up
-- +goose StatementBegin
-- contact_link records that an anonymous (guest) contact (source) was linked
-- to an authenticated contact (target). A source is linked at most once;
-- a target may collect several sources over time.
create table if not exists "im_contact"."contact_link" (
    "source_id" uuid primary key references "im_contact"."contact"("id") on delete cascade,
    "target_id" uuid not null references "im_contact"."contact"("id") on delete cascade,
    "domain_id" bigint not null,
    "app_id" text,
    "session_id" text,
    "device_id" text,
    -- 1: pending, 2: completed.
    "state" smallint not null default 1 check ("state" in (1, 2)),
    -- Guest attributes copied to the target on link (audit).
    "copied" jsonb not null default '{}'::jsonb,
    "created_at" timestamptz not null default now(),
    "completed_at" timestamptz,
    constraint contact_link_source_target_differ check ("source_id" <> "target_id")
);

create index if not exists contact_link_domain_target_idx
    on "im_contact"."contact_link" ("domain_id", "target_id");
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
drop table if exists "im_contact"."contact_link";
-- +goose StatementEnd
