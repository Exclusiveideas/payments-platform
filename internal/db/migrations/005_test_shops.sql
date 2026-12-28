-- Shops that visitors open to try things out. They get deleted after a few days.
-- A shop made with create-shop has no expires_at, so it stays forever.
alter table merchants
    add column expires_at timestamptz,
    add column deleted_at timestamptz,
    alter column api_key_hash drop not null; -- a deleted shop has no key

create index on merchants (expires_at) where expires_at is not null and deleted_at is null;
