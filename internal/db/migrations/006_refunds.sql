-- A refund gives back some or all of a payment. One payment can have several.
create table refunds (
    id              text primary key default 'ref_' || replace(gen_random_uuid()::text, '-', ''),
    payment_id      text not null references payments (id),
    idempotency_key text not null,
    amount          bigint not null check (amount > 0),
    status          text not null default 'pending'
                    check (status in ('pending', 'unknown', 'succeeded')),
    created_at      timestamptz not null default now(),
    updated_at      timestamptz not null default now(),
    unique (payment_id, idempotency_key)
);

-- Jobs, transfers and notifications can now be about a refund. A payment is
-- still charged and recorded only once, and so is each refund.
alter table jobs
    add column refund_id text references refunds (id),
    drop constraint jobs_payment_id_kind_key,
    add unique nulls not distinct (payment_id, kind, refund_id);

alter table transfers
    add column refund_id text references refunds (id),
    drop constraint transfers_payment_id_kind_key,
    add unique nulls not distinct (payment_id, kind, refund_id);

alter table notifications
    add column refund_id text references refunds (id),
    drop constraint notifications_payment_id_type_key,
    add unique nulls not distinct (payment_id, type, refund_id);
