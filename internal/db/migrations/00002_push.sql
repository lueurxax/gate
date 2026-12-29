-- +goose Up

alter table phones
    -- Where the notifications of this phone go. Empty until it says so.
    add column push_service text,
    add column push_token   text,
    -- The last new login that this phone was told about.
    add column warned_at    timestamptz,
    add check ((push_service is null) = (push_token is null)),
    add unique (push_service, push_token);

-- When the owner was told about the message.
alter table messages add column notified_at timestamptz;
create index on messages (created_at) where state = 'pending' and notified_at is null;
