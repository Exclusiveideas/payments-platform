import { useEffect, useState } from 'react'
import { getSite, type Site } from './api'
import './how.css'
import Top from './Top'

export default function HowPage() {
  const [site, setSite] = useState<Site>()
  useEffect(() => {
    getSite()
      .then(setSite)
      .catch(() => {}) // only some links in the menu are missing
  }, [])

  return (
    <div className="how">
      <div className="hero">
        <Top site={site} />
        <h1>One payment, and every place it can die.</h1>
        <p>
          A server can stop between any two lines of code. This system expects that. Here is the path of one payment,
          the four places where a crash can hurt it, and what saves the money each time.
        </p>
      </div>

      <main>
        <section className="path" aria-label="The path of one payment">
          <div className="lanes" aria-hidden="true">
            <b>Shop</b>
            <b>Server</b>
            <b>PostgreSQL</b>
            <b>Bank</b>
          </div>
          <Arrow from={1} to={2} label="Charge ₦24,500 for order 17" />
          <Cut title="Dies before saving">
            Nothing was saved and nothing was taken. The shop sends order 17 again, and it’s safe to do so as often as
            it likes.
          </Cut>
          <Together>
            <Arrow from={2} to={3} label="Save the payment" />
            <Arrow from={2} to={3} label="Save a job: charge it" />
          </Together>
          <Cut title="Dies before the bank">
            The job is still on the list. The server had only borrowed it, for 20 seconds. When the time is up, another
            server takes it.
          </Cut>
          <Arrow from={2} to={4} label="Charge it. The key is the payment’s id" />
          <Arrow from={4} to={2} label="Approved" />
          <Cut title="Dies after the bank took the money" worst>
            The customer has paid and my books don’t know. Another server takes the job and asks again with the same
            key. The bank has seen that key, so it repeats its first answer and moves no money.
          </Cut>
          <Together>
            <Arrow from={2} to={3} label="Mark it paid" />
            <Arrow from={2} to={3} label="Write it in the books" />
            <Arrow from={2} to={3} label="Save a job: tell the shop" />
            <Arrow from={2} to={3} label="Remove the first job" />
          </Together>
          <Cut title="Dies before telling the shop">
            Telling the shop is a job too, so another server does it. If the shop doesn’t answer, the server tries nine
            more times over about three days.
          </Cut>
          <Arrow from={2} to={1} label="Order 17 is paid, signed by me" />
        </section>

        <section>
          <h2>The code for the worst moment</h2>
          <p>
            This is the function that charges a card. The order of the steps is the whole trick: ask the bank with no
            transaction open, then save everything in one.
          </p>
          <pre tabIndex={0} aria-label="Go code">
            <code>
              {`func (w *Worker) charge(ctx context.Context, job jobs.Job) error {
	p, err := scan(w.Pool.QueryRow(ctx, \`select \`+columns+\` from payments where id = $1\`, job.PaymentID))
	if err != nil {
		return err
	}
	`}
              <i>{'// The payment’s id is the key, so every retry sends the same one.'}</i>
              {`
	result, err := w.Bank.Charge(ctx, p.ID, bank.ChargeRequest{Amount: int64(p.Amount), Card: p.Card})
	if err != nil {
		return w.saveUnknown(ctx, job, err) `}
              <i>{'// not "failed": nobody knows yet, so ask again'}</i>
              {`
	}
	`}
              <mark>{'// A crash here is the dangerous one.'}</mark>
              {`
	return w.saveResult(ctx, job, result) `}
              <i>{'// payment, books, next job: one transaction'}</i>
              {`
}`}
            </code>
          </pre>
        </section>

        <section>
          <h2>Giving money back</h2>
          <p>
            A refund takes the same path with the same dangers: it’s saved with a job, sent with its own key, and
            written in the books once. It adds one new danger. Two people at the shop can press “Refund” at the same
            moment, and both see money left.
          </p>
          <pre tabIndex={0} aria-label="SQL">
            <code>
              <i>{'-- The second refund waits here until the first one is saved.'}</i>
              {`
select amount, status from payments where id = $1 and merchant_id = $2 for update

`}
              <i>{'-- Then it counts every refund, also those the bank hasn’t confirmed.'}</i>
              {`
select sum(amount) from refunds where payment_id = $1`}
            </code>
          </pre>
          <p className="after">
            If the two together are more than the payment, the second one is refused, and the bank never hears about it.
          </p>
        </section>

        <section>
          <h2>The database says no, even if the code is wrong</h2>
          <dl className="rules">
            <div>
              <dt>A double tap on “Pay” makes one payment.</dt>
              <dd>
                <code>unique (merchant_id, idempotency_key)</code>
              </dd>
            </div>
            <div>
              <dt>An order can’t be paid twice, even from two tabs at once.</dt>
              <dd>
                <code>unique index on payments (checkout_id) where status &lt;&gt; 'declined'</code>
              </dd>
            </div>
            <div>
              <dt>Every movement of money adds up to zero, or none of it is saved.</dt>
              <dd>
                <code>constraint trigger on entries, deferrable initially deferred</code>
              </dd>
            </div>
            <div>
              <dt>The books can be added to, but never changed.</dt>
              <dd>
                <code>trigger before update or delete or truncate on entries</code>
              </dd>
            </div>
          </dl>
        </section>

        <section className="proof">
          <h2>Tested by breaking it</h2>
          <p>
            The crash test sends orders and refunds while it kills servers and the database at random moments. Then it
            compares the bank’s own records with the books. One full run:
          </p>
          <dl>
            <div>
              <dt>orders</dt>
              <dd>5,000</dd>
            </div>
            <div>
              <dt>refunds</dt>
              <dd>1,250</dd>
            </div>
            <div>
              <dt>servers killed</dt>
              <dd>124</dd>
            </div>
            <div>
              <dt>database crashes</dt>
              <dd>20</dd>
            </div>
            <div>
              <dt>charged or refunded twice</dt>
              <dd>0</dd>
            </div>
          </dl>
          <p>
            All 14 checks passed, down to the last kobo. You can do a small version yourself:{' '}
            <a href="/">one payment</a>
            {site?.crash && (
              <>
                {' or '}
                <a href="/crash">300 at once</a>
              </>
            )}
            .
          </p>
        </section>

        <section>
          <h2>Choices, and what they cost</h2>
          <dl className="choices">
            <div>
              <dt>The job list is a PostgreSQL table, not Kafka or Redis.</dt>
              <dd>
                A payment and its job are saved together or not at all. The cost: one database has to carry all the
                work.
              </dd>
            </div>
            <div>
              <dt>A slow bank means “I don’t know”, never “it failed”.</dt>
              <dd>Nobody is told to pay again by mistake. The cost: a few customers wait longer for an answer.</dd>
            </div>
            <div>
              <dt>The shop pays for a refund, and I keep my fee.</dt>
              <dd>
                The customer gets back every kobo. The cost: a shop that refunds everything ends up a little below zero.
              </dd>
            </div>
            <div>
              <dt>A deleted shop loses its name, not its place in the books.</dt>
              <dd>
                Test shops disappear after a few days, with their keys and links. The amounts stay, because books that
                can be erased prove nothing. The cost: a few nameless rows that I keep forever.
              </dd>
            </div>
            <div>
              <dt>Busy accounts get a new row, not an update.</dt>
              <dd>
                Payments don’t queue behind each other for the same account. The cost: its balance is about a second
                behind.
              </dd>
            </div>
          </dl>
        </section>

        <section>
          <h2>What isn’t real</h2>
          <p>
            The bank is a program made for this project, and the money is test money. Real cards are refused. Paying
            shops out isn’t built yet. The servers, the database and the crashes are real.
          </p>
          <p>Built with Go, PostgreSQL, TypeScript and React. The 3D market uses three.js.</p>
        </section>
      </main>

      <footer>
        <a className="go" href="/">
          Pull the plug yourself
        </a>
        <a href="https://muftau.dev">More of Muftau’s work</a>
      </footer>
    </div>
  )
}

const lanes = ['the shop', 'the server', 'PostgreSQL', 'the bank']

/** A message between two of the four lanes, numbered from 1. */
function Arrow({ from, to, label }: { from: number; to: number; label: string }) {
  const [left, right] = from < to ? [from, to] : [to, from]
  return (
    <p className={`arrow span${left}${right} ${from < to ? '' : 'back'}`}>
      <span className="hidden">
        From {lanes[from - 1]} to {lanes[to - 1]}:{' '}
      </span>
      {label}
    </p>
  )
}

const Together = ({ children }: { children: React.ReactNode }) => (
  <div className="together">
    <b>Saved together, or not at all</b>
    {children}
  </div>
)

const Cut = ({ title, worst, children }: { title: string; worst?: boolean; children: React.ReactNode }) => (
  <div className={worst ? 'cut worst' : 'cut'}>
    <h2>{title}</h2>
    <p>{children}</p>
  </div>
)
