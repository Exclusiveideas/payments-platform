# Payments platform

A payment system that charges each order once and keeps books that balance, even
when its servers and database crash halfway through. **Test money only.** It
accepts two test card numbers and refuses all others.

Try it at [pay.muftau.dev](https://pay.muftau.dev).

## How it works

1. A shop sends a payment. It's saved in one transaction, with a job to charge it.
2. A worker takes the job and asks the bank to charge the card. Every retry sends
   the same key, so the bank can't charge twice.
3. The bank's answer, the books and the finished job are saved in one transaction,
   with a new job to tell the shop.

If a server dies at any point, its job goes back on the list and another server
finishes it.

## Run it

You need Go 1.27 or later, Node 22 or later, and Docker.

```sh
git clone https://github.com/Exclusiveideas/payments-platform.git
cd payments-platform
docker compose up -d
make web build
./bin/bank -file bin/bank.jsonl &     # the fake bank, which remembers what it did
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

To take a payment on the payment page, open a checkout and visit the `url` it returns:

```sh
curl localhost:8080/v1/checkouts \
  -H "Authorization: Bearer YOUR_KEY" -H "Idempotency-Key: order-2" \
  -d '{"amount": 2450000, "description": "Leather sandals", "return_url": "https://example.com"}'
```

A declined card can be replaced, but an order can't be paid twice, even from two
tabs at once. The database enforces it. A checkout lasts 24 hours.

Shop owners can do this without any code. Open `localhost:8080/dashboard` and sign
in with the API key to see payments, follow each one, refund it, and make payment
links.

To give money back, refund some or all of a payment. The shop pays back the full
amount and I keep my fee:

```sh
curl localhost:8080/v1/payments/PAYMENT_ID/refunds \
  -H "Authorization: Bearer YOUR_KEY" -H "Idempotency-Key: refund-1" \
  -d '{"amount": 300000}'
```

Refunds can never add up to more than the payment, even when many arrive at once.
There's a button for this on the dashboard too. The customer sees the refund on the
page where they paid. If they have closed it, the dashboard gives you a link to send
them.

To hear about payments and refunds, give the platform an address on your shop's
server. Start the app with `ALLOW_LOCAL_URLS=yes` to use one on your own computer:

```sh
curl -X PUT localhost:8080/v1/webhook -H "Authorization: Bearer YOUR_KEY" \
  -d '{"url": "http://localhost:3000/payments"}'
```

Each notification is signed in the [Standard Webhooks](https://www.standardwebhooks.com)
format with the secret this returns. If your server doesn't answer with a 2xx
status, there are nine more tries over about three days. The same notification can
arrive twice, so skip any `webhook-id` you have already seen.

Amounts are in kobo: 1000000 is ₦10,000. Send the first command again and you get
the same payment back. The card `4000 0000 0000 0002` is always declined.

### Test shops

Start the app with `TEST_SHOP_DAYS=3` and anyone can open a shop of their own at
`localhost:8080/open`, without an email or a password. It gets the same dashboard,
API key and payment links as any other shop, and is deleted after 3 days. Shops
made with `create-shop` stay forever.

Strangers use these, so they have limits:

- 200 test shops at a time, and 5 a day from one network
- 200 payments, 200 links and 200 refunds for each shop
- no names of well known companies, as far as the code can recognise them
- a payment page that says the shop is made up, and has no box for a card number
- three tries for each notification, not ten

Deleting a shop removes its name, key, links and notifications. Its successful
payments and refunds stay in the books as amounts without a name, because the books
can only be added to. A payment or refund that the bank hasn't answered yet delays the
deletion.

If someone misuses a shop, close it with any of its payment links:
`./bin/app close-shop https://pay.example.com/pay/co_...`

## Test it

```sh
make test    # needs the database from docker compose
make crash   # needs PostgreSQL installed, because it starts and crashes its own
```

`make crash` sends 5,000 orders and refunds some of them, while killing the app
servers and the database. Then it compares the bank's records with the platform's
books and checks that the shop heard about every payment and refund.

To watch it happen, start the app with `CRASH_PAGE=yes`. It needs PostgreSQL
installed too. Both pages use separate copies of the platform, and what dies there
is a real program, killed without warning:

- **Pull the plug** (`localhost:8080`): you make one payment, and pull the plug of
  the server that handles it. A second server finishes the job. Each visitor gets
  their own database and servers, for up to six visitors at a time.
- **The market** (`localhost:8080/crash`): 300 orders, drawn as motorbikes. Turn
  off any server or the database, then see whether the books still match. Everyone
  watches the same run.

Each copy of the app would run its own show, so turn it
on for one only.

## Put it online

You need a small server with Docker (2 GB of memory is enough) and a web address
that points to it.

```sh
cd deploy
printf 'DOMAIN=pay.example.com\nPOSTGRES_PASSWORD=%s\n' "$(openssl rand -hex 24)" > .env
docker network create apps    # skip this if deploy-platform is already there
docker compose up -d --build
docker compose exec app app create-shop "Ada's Shoes"    # prints an API key
```

Add `DEMO_API_KEY=` and that key to `deploy/.env`, then run `docker compose up -d`
again. Visitors can now buy from that shop and look around its dashboard. They can
see its payments but not change anything. To make payment links, sign in there with
the key.

Visitors can also open test shops there. Set `TEST_SHOP_DAYS=` in `deploy/.env` to
change how long they last, or to 0 to stop new ones. To close one early, run
`docker compose exec app app close-shop PAYMENT_LINK`.

To update, merge your change into `main`. CI runs the tests, then a deploy job
streams the new code to the server over SSH and rebuilds the containers. The
server keeps its own `deploy/.env` across deploys and never holds Git
credentials.

Caddy also passes every other address on this server to
[deploy-platform](https://github.com/Exclusiveideas/deploy-platform). Without it,
those addresses don't open and payments work as usual.

## Where things are

| Folder | Job |
| --- | --- |
| `cmd/app` | Starts one app server |
| `cmd/bank` | Starts the fake bank |
| `cmd/crashtest` | Breaks everything, then checks the books |
| `internal/crashlab` | A complete copy of the platform that is safe to break |
| `internal/payments` | Takes a payment from pending to succeeded. **Start reading here** |
| `internal/refunds` | Gives back some or all of a payment |
| `internal/ledger` | The books, and the only code that records money |
| `internal/jobs` | The to-do list |
| `internal/checkout` | One order on the payment page |
| `internal/dashboard` | What a shop owner sees about their payments |
| `deploy` | Everything needed to run it on a server |
| `web` | All the pages, in TypeScript and React |
| `internal/notify` | Tells shops what happened, and keeps trying |
| `internal/bank` | How the platform talks to a bank |
| `internal/api` | The web API |
| `internal/testshops` | Shops that visitors open, their limits, and deleting them |
| `internal/merchants` | Shops and API keys |
| `internal/db/migrations` | The tables, and the rules the database enforces |

## License

[MIT](LICENSE)
