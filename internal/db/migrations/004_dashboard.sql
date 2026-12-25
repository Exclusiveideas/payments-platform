-- Someone signed in to the dashboard. Like API keys, we only keep a hash of the
-- secret in their cookie.
create table sessions (
    token_hash  bytea primary key,
    merchant_id bigint not null references merchants (id),
    expires_at  timestamptz not null default now() + interval '12 hours'
);

-- Lets the dashboard show a shop's newest payments without reading them all.
create index on payments (merchant_id, created_at desc, id desc);
