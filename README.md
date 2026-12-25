# Payments platform

A payment system that charges each order once and keeps books that balance, even
when its servers and database crash halfway through. **Test money only.** It
accepts two test card numbers and refuses all others.

## How it works

1. A shop sends a payment. We save it and a job to charge it in one transaction.
2. A worker takes the job and asks the bank to charge the card. Every retry sends
   the same key, so the bank can't charge twice.
3. The bank's answer, the books and the finished job are saved in one transaction.

If a server dies at any point, its job goes back on the list and another server
finishes it.

## Run it

You need Go 1.27 or later and Docker.

```sh
docker compose up -d
make build
./bin/bank &                          # the fake bank
./bin/app create-shop "Ada's Shop"    # prints an API key
./bin/app                             # the app, on port 8080
```

In another terminal:

```sh
curl localhost:8080/v1/payments \
  -H "Authorization: Bearer YOUR_KEY" -H "Idempotency-Key: order-1" \
  -d '{"amount": 1000000, "card_number": "4242 4242 4242 4242"}'

curl localhost:8080/v1/balance -H "Authorization: Bearer YOUR_KEY"
```

Amounts are in kobo: 1000000 is ₦10,000. Send the first command again and you get
the same payment back. The card `4000 0000 0000 0002` is always declined.

## Test it

```sh
make test    # needs the database from docker compose
make crash   # needs PostgreSQL installed, because it starts and crashes its own
```

`make crash` sends 5,000 orders while killing the app servers and the database,
then compares the bank's records with our books.

## Where things are

| Folder | Job |
| --- | --- |
| `cmd/app` | Starts one app server |
| `cmd/bank` | Starts the fake bank |
| `cmd/crashtest` | Breaks everything, then checks the books |
| `internal/payments` | Takes a payment from pending to succeeded. **Start reading here** |
| `internal/ledger` | The books, and the only code that records money |
| `internal/jobs` | The to-do list |
| `internal/bank` | How we talk to a bank |
| `internal/api` | The web API |
| `internal/merchants` | Shops and API keys |
| `internal/db/migrations` | The tables, and the rules the database enforces |
