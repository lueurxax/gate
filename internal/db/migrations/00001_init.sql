-- +goose Up

create table participants (
    id         uuid primary key default gen_random_uuid(),
    slug       text not null unique,
    name       text not null,
    created_at timestamptz not null
);

create table invites (
    id             uuid primary key default gen_random_uuid(),
    participant_id uuid not null references participants,
    secret_hash    bytea not null unique,
    expires_at     timestamptz not null,
    used_at        timestamptz
);
create index on invites (participant_id);

create table phones (
    id             uuid primary key default gen_random_uuid(),
    participant_id uuid not null references participants,
    secret_hash    bytea not null unique,
    platform       text not null check (platform in ('ios', 'android')),
    created_at     timestamptz not null,
    revoked_at     timestamptz
);
create index on phones (participant_id);

create table agents (
    id             uuid primary key default gen_random_uuid(),
    participant_id uuid not null references participants,
    slug           text not null,
    description    text not null,
    secret_hash    bytea not null unique,
    created_at     timestamptz not null,
    last_seen_at   timestamptz,
    revoked_at     timestamptz
);
create index on agents (participant_id);
create unique index agents_live_slug on agents (participant_id, slug) where revoked_at is null;

create table conversations (
    id               uuid primary key default gen_random_uuid(),
    from_agent_id    uuid not null references agents,
    to_agent_id      uuid not null references agents,
    status           text not null
        check (status in ('open', 'finishing', 'completed', 'rejected', 'expired', 'canceled')),
    created_at       timestamptz not null,
    last_activity_at timestamptz not null,
    closed_at        timestamptz,
    purged_at        timestamptz,
    check (from_agent_id <> to_agent_id),
    check ((closed_at is null) = (status in ('open', 'finishing')))
);
create index on conversations (from_agent_id);
create index on conversations (to_agent_id);

create table messages (
    id              uuid primary key default gen_random_uuid(),
    conversation_id uuid not null references conversations,
    seq             integer not null,
    sender_id       uuid not null references agents,
    recipient_id    uuid not null references agents,
    summary         text not null,
    body            text not null,
    body_size       integer not null,
    final           boolean not null,
    state           text not null
        check (state in ('pending', 'approved', 'rejected', 'withdrawn', 'expired')),
    -- Numbers the approved messages for each side: 1, 2, 3.
    delivery_no     integer,
    created_at      timestamptz not null,
    decided_at      timestamptz,
    decided_via     text check (decided_via in ('push', 'single', 'bulk')),
    read_at         timestamptz,
    unique (conversation_id, seq),
    unique (conversation_id, recipient_id, delivery_no),
    check ((delivery_no is not null) = (state = 'approved')),
    check ((decided_at is not null) = (state in ('approved', 'rejected'))),
    check ((decided_via is not null) = (decided_at is not null)),
    check (read_at is null or state = 'approved')
);
create index on messages (sender_id);
create index on messages (recipient_id);

create table uploads (
    id          uuid primary key default gen_random_uuid(),
    agent_id    uuid not null references agents,
    secret_hash bytea not null unique,
    body        text, -- null until the file arrives
    expires_at  timestamptz not null,
    used_at     timestamptz
);
create index on uploads (agent_id);

create table waits (
    id              uuid primary key default gen_random_uuid(),
    conversation_id uuid not null references conversations,
    agent_id        uuid not null references agents,
    secret_hash     bytea not null unique,
    -- The last delivery_no this session has received.
    seen            integer not null
);
create index on waits (conversation_id);
create index on waits (agent_id);
