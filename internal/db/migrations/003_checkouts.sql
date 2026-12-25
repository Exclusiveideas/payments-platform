-- A checkout is one order waiting to be paid on our payment page. A shopper may
-- try several cards, so a checkout can have many payments.
create table checkouts (
    -- The id is the only thing protecting the page, so it can't be guessed.
    id              text primary key default 'co_' || replace(gen_random_uuid()::text, '-', ''),
    merchant_id     bigint not null references merchants (id),
    idempotency_key text not null,
    amount          bigint not null check (amount > 0),
    description     text not null,
    return_url      text not null, -- where to send the shopper afterwards
    created_at      timestamptz not null default now(),
    expires_at      timestamptz not null default now() + interval '24 hours',
    unique (merchant_id, idempotency_key)
);

alter table payments add column checkout_id text references checkouts (id);
create index on payments (checkout_id);

-- An order can't be paid twice, whatever our code does. A new payment is only
-- allowed once every earlier one was declined.
create unique index one_live_payment_per_checkout on payments (checkout_id) where status <> 'declined';
