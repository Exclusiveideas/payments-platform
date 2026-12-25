-- Telling a shop's server what happened to a payment.

alter table merchants
    add column webhook_url    text,  -- where to send notifications; null means don't
    add column webhook_secret bytea; -- signs them, so the shop knows they're from us

create table notifications (
    id           text primary key default 'msg_' || replace(gen_random_uuid()::text, '-', ''),
    payment_id   text not null references payments (id),
    type         text not null,
    body         text not null, -- saved once, so every resend is identical
    created_at   timestamptz not null default now(),
    delivered_at timestamptz,
    gave_up_at   timestamptz,
    unique (payment_id, type)
);

-- Each kind of job now has its own workers, so look jobs up by kind.
drop index jobs_run_at_idx;
create index on jobs (kind, run_at);
