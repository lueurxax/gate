-- +goose Up

-- A wait without a conversation is for new ones. Its `seen` is how many had
-- come for the agent when the link was made.
alter table waits
    alter column conversation_id drop not null,
    add column created_at timestamptz not null default now();
alter table waits alter column created_at drop default;
