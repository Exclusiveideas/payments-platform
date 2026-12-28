import { useEffect, useRef, useState, type FormEvent } from 'react'
import { renderSVG } from 'uqr'
import {
  closeShop,
  createLink,
  getCheckout,
  createRefund,
  getDetail,
  getSite,
  getSummary,
  listPayments,
  openDemo,
  Refused,
  signIn,
  signOut,
  type Detail,
  type Checkout,
  type MadeLink,
  type Kobo,
  type NewLink,
  type Payment,
  type Site,
  type Status,
  type Summary,
} from './api'
import Copy from './Copy'
import './dashboard.css'
import { ownShop, rememberShop } from './shop'
import { moment, money, sentence, timeLeft, when } from './text'

const statusNames: Record<Status, string> = {
  succeeded: 'Paid',
  declined: 'Declined',
  pending: 'Processing',
  unknown: 'Checking with bank',
}

const cardNames: Record<string, string> = { test_ok: 'Test card 4242', test_declined: 'Test card 0002' }

const isSignedOut = (error: unknown) => error instanceof Refused && error.status === 401

export default function Dashboard() {
  const [summary, setSummary] = useState<Summary>()
  const [signedOut, setSignedOut] = useState(false)
  const [offline, setOffline] = useState(false)
  const [filter, setFilter] = useState<Status | ''>('')
  const [payments, setPayments] = useState<Payment[]>()
  const [more, setMore] = useState<boolean>()
  const [selected, setSelected] = useState<string>()
  const [sheet, setSheet] = useState<'link' | 'code' | 'ending' | 'leaving'>()
  const [problem, setProblem] = useState('')

  // Fetch the newest payments now, then every 3 seconds while someone is looking.
  useEffect(() => {
    if (signedOut) return
    let current = true
    let timer: ReturnType<typeof setTimeout>
    async function refresh() {
      if (!document.hidden) {
        try {
          const [latest, page] = await Promise.all([getSummary(), listPayments(filter)])
          if (!current) return
          setSummary(latest)
          setPayments((old) => (page.more ? merge(page.payments, old) : page.payments))
          setMore((old) => page.more && (old ?? true))
          setOffline(false)
        } catch (error) {
          if (!current) return
          if (isSignedOut(error)) return setSignedOut(true)
          setOffline(true)
        }
      }
      timer = setTimeout(refresh, 3000)
    }
    refresh()
    return () => {
      current = false
      clearTimeout(timer)
    }
  }, [filter, signedOut])

  function changeFilter(next: Status | '') {
    if (next === filter) return
    setPayments(undefined)
    setMore(undefined)
    setFilter(next)
  }

  async function showMore() {
    try {
      const page = await listPayments(filter, payments?.at(-1)?.id)
      setPayments((old = []) => [...old, ...page.payments.filter((p) => !old.some((o) => o.id === p.id))])
      setMore(page.more)
    } catch (error) {
      if (isSignedOut(error)) setSignedOut(true)
      else setOffline(true)
    }
  }

  async function leave() {
    try {
      await signOut()
      showSignIn()
    } catch {
      setOffline(true) // still signed in, so don't pretend otherwise
    }
  }

  function showSignIn() {
    setSheet(undefined)
    setSummary(undefined)
    setPayments(undefined)
    setSignedOut(true)
  }

  async function buy() {
    setProblem('')
    try {
      location.assign((await openDemo()).url)
    } catch (error) {
      setProblem(error instanceof Refused ? sentence(error.message) : "I couldn't reach the server. Try again.")
    }
  }

  if (signedOut) return <SignIn onDone={() => setSignedOut(false)} />
  if (!summary) return <p className="loading">{offline ? "Can't connect. Still trying." : 'Loading'}</p>

  const own = summary.expires_at !== undefined
  const close = () => setSheet(undefined)

  return (
    <div className="dash">
      <header>
        <div className="bar">
          <strong>{summary.shop}</strong>
          <span className="mode">Test mode</span>
          <nav aria-label="This project">
            {summary.read_only ? (
              <>
                <a href="/">Pull the plug</a>
                <a href="/how">How it works</a>
                <a href="/dashboard">Use an API key</a>
              </>
            ) : (
              <>
                <a href="/">Home</a>
                <button onClick={() => setSheet('code')}>Use it from code</button>
                <button onClick={own ? () => setSheet('leaving') : leave}>Sign out</button>
              </>
            )}
          </nav>
        </div>
        {summary.read_only && (
          <div className="look">
            <p>
              You’re the owner of a small shoe shop for a moment. This is where your money shows up. Buy a pair of
              sandals with a test card, and watch it arrive below.
            </p>
            <button className="button" onClick={buy}>
              Buy the sandals
            </button>
            {summary.can_open && (
              <a className="button alt" href="/open">
                Open your own shop
              </a>
            )}
          </div>
        )}
        <div className="totals">
          <div className="balance">
            <span>Your balance</span>
            <h1>{money(summary.waiting)}</h1>
          </div>
          <dl>
            <div>
              <dt>Taken in 24 hours</dt>
              <dd>{money(summary.taken)}</dd>
            </div>
            <div>
              <dt>Paid</dt>
              <dd>{summary.succeeded}</dd>
            </div>
            <div>
              <dt>Declined</dt>
              <dd>{summary.declined}</dd>
            </div>
            <div>
              <dt>In progress</dt>
              <dd>{summary.open}</dd>
            </div>
          </dl>
        </div>
      </header>
      {summary.opened_at && summary.expires_at && (
        <Ending from={summary.opened_at} until={summary.expires_at} onAsk={() => setSheet('ending')} />
      )}
      {offline && (
        <p className="offline" role="status">
          Connection lost. These numbers may be out of date. Still trying.
        </p>
      )}
      <main>
        <div role="alert">{problem && <p className="problem">{problem}</p>}</div>
        <div className="tools">
          <h2>Payments</h2>
          <div className="filters" role="group" aria-label="Show">
            {(['', 'succeeded', 'declined', 'pending', 'unknown'] as const).map((status) => (
              <button key={status} aria-pressed={filter === status} onClick={() => changeFilter(status)}>
                {status ? statusNames[status] : 'All'}
              </button>
            ))}
          </div>
          {!summary.read_only && !(own && payments?.length === 0) && (
            <button className="button" onClick={() => setSheet('link')}>
              New payment link
            </button>
          )}
        </div>
        {payments && (
          <PaymentTable
            payments={payments}
            filtered={filter !== ''}
            visitor={summary.read_only}
            onSell={own ? () => setSheet('link') : undefined}
            onSelect={setSelected}
          />
        )}
        {more && (
          <button className="more" onClick={showMore}>
            Show older payments
          </button>
        )}
      </main>
      {selected && (
        <PaymentDialog
          key={selected}
          id={selected}
          shop={summary.shop}
          testShop={own}
          visitor={summary.read_only}
          canOpen={summary.can_open}
          onClose={() => setSelected(undefined)}
        />
      )}
      {sheet === 'link' && <LinkDialog testShop={own} onClose={close} />}
      {sheet === 'code' && <CodeDialog testShop={own} onClose={close} />}
      {sheet === 'leaving' && (
        <Dialog title="Do you have your key?" onClose={close}>
          <p>You need this shop’s API key to come back. I only showed it when you opened the shop.</p>
          <button className="button" onClick={leave}>
            I have it, sign out
          </button>
          <button className="button alt" onClick={close}>
            Stay
          </button>
        </Dialog>
      )}
      {sheet === 'ending' && summary.expires_at && (
        <EndingDialog shop={summary.shop} until={summary.expires_at} onClose={close} onDeleted={showSignIn} />
      )}
    </div>
  )
}

/**
 * Puts the newest page on top of what we already show. If the two don't touch,
 * we've missed some in between, so start again from the newest page.
 */
function merge(newest: Payment[], old: Payment[] = []): Payment[] {
  const last = old.findIndex((p) => p.id === newest.at(-1)?.id)
  return last < 0 ? newest : [...newest, ...old.slice(last + 1)]
}

/** How long a test shop has left, with one piece for each day. */
function Ending({ from, until, onAsk }: { from: string; until: string; onAsk: () => void }) {
  const day = 24 * 60 * 60 * 1000
  const [start, end, now] = [Date.parse(from), Date.parse(until), Date.now()]
  const days = Math.max(1, Math.round((end - start) / day))
  const soon = end - now < day
  return (
    <section className={soon ? 'ends soon' : 'ends'} aria-label="When this shop gets deleted">
      <div className="days" aria-hidden="true">
        {Array.from({ length: days }, (_, i) => {
          const left = Math.min(1, Math.max(0, (end - (days - 1 - i) * day - now) / day))
          return (
            <i key={i}>
              <b style={{ width: `${left * 100}%` }} />
            </i>
          )
        })}
      </div>
      <p>
        <b>{timeLeft(until)} left.</b> This is a test shop, so I delete it on {moment(until)}.
      </p>
      <button className="plain" onClick={onAsk}>
        What gets deleted?
      </button>
    </section>
  )
}

type EndingProps = { shop: string; until: string; onClose: () => void; onDeleted: () => void }

function EndingDialog({ shop, until, onClose, onDeleted }: EndingProps) {
  const [sure, setSure] = useState(false)
  const [problem, setProblem] = useState('')

  async function remove() {
    try {
      await closeShop()
      rememberShop({ name: shop, until: new Date().toISOString() })
      onDeleted()
    } catch {
      setProblem("I couldn't delete it. Try again.")
    }
  }

  return (
    <Dialog title="When your shop goes" onClose={onClose}>
      <p>It closes on {moment(until)}. A few minutes later, all of this is gone for good:</p>
      <ul className="gone">
        <li>the name, the key and this dashboard</li>
        <li>your payment links, used or not</li>
        <li>what each payment was for, and the address you gave for messages</li>
      </ul>
      <p>The amounts stay in my books, without a name. Books can only be added to.</p>
      <p>You can’t make it last longer, but you can open another one.</p>
      <div role="alert">{problem && <p className="problem">{problem}</p>}</div>
      {sure ? (
        <button className="button danger" onClick={remove}>
          Yes, delete {shop} now
        </button>
      ) : (
        <button className="button alt" onClick={() => setSure(true)}>
          Delete it now
        </button>
      )}
    </Dialog>
  )
}

function CodeDialog({ testShop, onClose }: { testShop: boolean; onClose: () => void }) {
  const auth = `-H "Authorization: Bearer YOUR_KEY"`
  const examples = [
    {
      title: 'Take a payment',
      text: 'Amounts are in kobo, so 500000 is ₦5,000. Send the same Idempotency-Key again and you get the same payment back, never a second one.',
      code: `curl ${location.origin}/v1/payments \\
  ${auth} \\
  -H "Idempotency-Key: order-1" \\
  -d '{"amount": 500000, "card_number": "4242 4242 4242 4242"}'`,
    },
    {
      title: 'Send a customer to my payment page',
      text: 'This returns a url to send them to. A return_url on http://localhost works too.',
      code: `curl ${location.origin}/v1/checkouts \\
  ${auth} \\
  -H "Idempotency-Key: order-2" \\
  -d '{"amount": 500000, "description": "Cake", "return_url": "http://localhost:3000/thanks"}'`,
    },
    {
      title: 'Give money back',
      text: 'Put the payment’s id where it says PAYMENT_ID. You can refund part of a payment, and never more than was paid.',
      code: `curl ${location.origin}/v1/payments/PAYMENT_ID/refunds \\
  ${auth} \\
  -H "Idempotency-Key: refund-1" \\
  -d '{"amount": 100000}'`,
    },
    {
      title: 'Hear about each payment',
      text: `This address gets a signed message when a payment succeeds, is declined or is refunded. It has to be a public https address.${testShop ? ' For a test shop, there are three tries.' : ''}`,
      code: `curl -X PUT ${location.origin}/v1/webhook \\
  ${auth} \\
  -d '{"url": "https://your-server.example/payments"}'`,
    },
  ]
  return (
    <Dialog title="Use it from code" onClose={onClose}>
      <p>Put your shop’s key where it says YOUR_KEY. Everything shows up in this dashboard.</p>
      {examples.map(({ title, text, code }) => (
        <section key={title} className="sheet-part">
          <h3>{title}</h3>
          <p>{text}</p>
          <Copy text={code} label="Copy">
            <pre tabIndex={0}>{code}</pre>
          </Copy>
        </section>
      ))}
    </Dialog>
  )
}

type TableProps = {
  payments: Payment[]
  filtered: boolean
  visitor: boolean
  /** Only a test shop has this. It makes the first payment link. */
  onSell?: () => void
  onSelect: (id: string) => void
}

function PaymentTable({ payments, filtered, visitor, onSell, onSelect }: TableProps) {
  // Payments that arrive on top while someone is looking light up for a moment.
  const seen = useRef<Set<string>>(null)
  const firstSeen = payments.findIndex((p) => seen.current?.has(p.id))
  const isFresh = (i: number) => seen.current !== null && (firstSeen < 0 || i < firstSeen)
  useEffect(() => {
    seen.current ??= new Set()
    const timer = setTimeout(() => payments.forEach((p) => seen.current!.add(p.id)), seen.current.size ? 2500 : 0)
    return () => clearTimeout(timer)
  }, [payments])

  if (payments.length === 0 && !filtered && onSell)
    return (
      <div className="first">
        <h3>Your shop is ready. Sell something.</h3>
        <p>
          Make a payment link, open it on your phone or send it to a friend, and pay with a test card. The payment shows
          up here by itself.
        </p>
        <button className="button" onClick={onSell}>
          Make a payment link
        </button>
      </div>
    )
  if (payments.length === 0)
    return (
      <p className="empty">
        {filtered
          ? 'No payments with this status.'
          : visitor
            ? 'No payments yet. Yours can be the first.'
            : 'No payments yet. Make a payment link and pay it with a test card.'}
      </p>
    )
  return (
    <table>
      <thead>
        <tr>
          <th>For</th>
          <th className="number">Amount</th>
          <th>Status</th>
          <th className="wide">Card</th>
          <th className="wide">Date</th>
        </tr>
      </thead>
      <tbody>
        {payments.map((p, i) => (
          <tr key={p.id} className={isFresh(i) ? 'fresh' : ''} onClick={() => onSelect(p.id)}>
            <td>
              <button className="open">{p.description || 'API payment'}</button>
            </td>
            <td className="number">{money(p.amount)}</td>
            <td>
              <StatusTag payment={p} />
            </td>
            <td className="wide">{cardNames[p.card] ?? p.card}</td>
            <td className="wide">{when(p.created_at)}</td>
          </tr>
        ))}
      </tbody>
    </table>
  )
}

function StatusTag({ payment: { status, amount, refunded, refunding } }: { payment: Payment }) {
  if (refunding > 0) return <span className="tag unknown">Refunding</span>
  if (refunded > 0) return <span className="tag refunded">{refunded < amount ? 'Part refunded' : 'Refunded'}</span>
  return <span className={`tag ${status}`}>{statusNames[status]}</span>
}

type PaymentProps = {
  id: string
  shop: string
  testShop: boolean
  visitor: boolean
  canOpen: boolean
  onClose: () => void
}

function PaymentDialog({ id, shop, testShop, visitor, canOpen, onClose }: PaymentProps) {
  const [detail, setDetail] = useState<Detail>()
  const [failed, setFailed] = useState(false)
  const [refunds, setRefunds] = useState(0) // goes up after a refund, to load the details again

  useEffect(() => {
    let current = true
    let timer: ReturnType<typeof setTimeout>
    async function refresh() {
      try {
        const latest = await getDetail(id)
        if (!current) return
        setDetail(latest)
        setFailed(false)
      } catch {
        if (current) setFailed(true)
      }
      if (current) timer = setTimeout(refresh, 3000)
    }
    refresh()
    return () => {
      current = false
      clearTimeout(timer)
    }
  }, [id, refunds])

  const left = detail?.status === 'succeeded' ? detail.amount - detail.refunded - detail.refunding : 0
  const kobo = (account: string) => detail?.entries.find((e) => e.account === account)?.amount ?? 0

  return (
    <Dialog title={detail ? money(detail.amount) : 'Payment'} onClose={onClose}>
      {failed && <p className="problem">Can't load the latest details. Still trying.</p>}
      {detail && (
        <>
          <p>
            <StatusTag payment={detail} /> {detail.description || 'API payment'}
          </p>
          <h3>What happened</h3>
          <ol className="steps">
            <li>
              Payment received <time>{when(detail.created_at)}</time>
            </li>
            <li className={detail.status === 'pending' || detail.status === 'unknown' ? 'now' : ''}>
              {detail.status === 'succeeded' && 'Bank approved it'}
              {detail.status === 'declined' && 'Bank declined it. No money moved'}
              {detail.status === 'pending' && 'Asking the bank'}
              {detail.status === 'unknown' &&
                "The bank hasn't answered. It's being asked again, and can't charge twice"}
              <time>{when(detail.updated_at)}</time>
            </li>
            {detail.notifications.map((n) => (
              <li key={n.id} className={n.next_try_at ? 'now' : ''}>
                {n.delivered_at &&
                  (n.type === 'refund.succeeded' ? 'Your server was told about a refund' : 'Your server was told')}
                {n.gave_up_at && "Your server didn't accept the message, so I stopped trying"}
                {n.next_try_at &&
                  (n.tries
                    ? `Your server hasn't accepted the message. Tries so far: ${n.tries}`
                    : 'Telling your server')}
                <time>
                  {n.next_try_at && n.tries > 0 && 'Next try: '}
                  {when(n.delivered_at ?? n.gave_up_at ?? n.next_try_at ?? detail.updated_at)}
                </time>
              </li>
            ))}
          </ol>
          {detail.entries.length > 0 && (
            <>
              <h3>Where the money went</h3>
              <dl className="split">
                <dt>Customer paid</dt>
                <dd>{money(-kobo('bank_owes_us'))}</dd>
                <dt>My fee</dt>
                <dd>{money(-kobo('our_fees'))}</dd>
                <dt>Added to your balance</dt>
                <dd>{money(kobo('shop_waiting'))}</dd>
              </dl>
            </>
          )}
          {detail.refunds.length > 0 && (
            <>
              <h3>Refunds</h3>
              <ol className="steps">
                {detail.refunds.map((r) => (
                  <li key={r.id} className={r.status === 'succeeded' ? '' : 'now'}>
                    {r.status === 'succeeded' && `${money(r.amount)} went back to the customer`}
                    {r.status === 'pending' && `Sending ${money(r.amount)} back`}
                    {r.status === 'unknown' &&
                      `The bank hasn't confirmed ${money(r.amount)}. It's being asked again, and can't refund twice`}
                    <time>{when(r.updated_at)}</time>
                  </li>
                ))}
              </ol>
              {!visitor && <Receipt payment={detail} shop={shop} testShop={testShop} />}
            </>
          )}
          {left > 0 && !visitor && (
            <RefundForm key={left} payment={id} left={left} onDone={() => setRefunds((n) => n + 1)} />
          )}
          {left > 0 && visitor && canOpen && (
            <p>
              A shop’s owner can refund a payment here. <a href="/open">Open your own shop</a> to try it.
            </p>
          )}
          <p className="id">{detail.id}</p>
        </>
      )}
    </Dialog>
  )
}

/** Lets the shop send the customer their refund. The platform can't: it doesn't know who they are. */
function Receipt({ payment, shop, testShop }: { payment: Detail; shop: string; testShop: boolean }) {
  const url = payment.receipt_url
  if (!url)
    return (
      <p className="hint">
        This payment was made from code, so it has no receipt page to share. Tell the customer about the refund
        yourself.
      </p>
    )

  const { refunded, refunding } = payment
  const text = refunding
    ? `${shop} is sending ${money(refunding)} back to your card.`
    : `${shop} gave you ${money(refunded)} back.`

  return (
    <section className="sheet-part">
      <h3>Tell the customer</h3>
      <p>
        Their payment page is now a receipt that shows the refund. Send them the link.
        {testShop && ' It works until your shop is deleted.'}
      </p>
      {'share' in navigator && (
        // Closing the share menu counts as an error, and there's nothing to do about it.
        <button className="button" onClick={() => navigator.share({ text, url }).catch(() => {})}>
          Share the receipt
        </button>
      )}
      <Copy text={url} label="Copy the receipt link">
        <input readOnly value={url} aria-label="Receipt link" onFocus={(event) => event.target.select()} />
      </Copy>
    </section>
  )
}

function RefundForm({ payment, left, onDone }: { payment: string; left: Kobo; onDone: () => void }) {
  // Like the payment link form: the same request keeps its key, so trying again
  // after a lost reply can't refund twice.
  const sent = useRef({ amount: 0, key: '' })
  const [open, setOpen] = useState(false)
  const [problem, setProblem] = useState('')
  const [sending, setSending] = useState(false)

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const amount = Math.round(Number(new FormData(event.currentTarget).get('refund')) * 100)
    if (sent.current.amount !== amount) sent.current = { amount, key: `dashboard ${crypto.randomUUID()}` }
    setProblem('')
    setSending(true)
    try {
      await createRefund(payment, amount, sent.current.key)
      onDone()
    } catch (error) {
      setProblem(error instanceof Refused ? sentence(error.message) : "I couldn't reach the server. Try again.")
    }
    setSending(false)
  }

  if (!open)
    return (
      <button className="button alt" onClick={() => setOpen(true)}>
        Refund this payment
      </button>
    )
  return (
    <form onSubmit={submit}>
      <div role="alert">{problem && <p className="problem">{problem}</p>}</div>
      <label htmlFor="refund">Refund in naira</label>
      <input
        id="refund"
        name="refund"
        type="number"
        min="0.01"
        max={left / 100}
        step="0.01"
        defaultValue={left / 100}
        autoFocus
        required
      />
      <p className="hint">
        Up to {money(left)}. It comes out of your balance. My fee for the payment isn't returned, and a refund can't be
        undone.
      </p>
      <button className="button" disabled={sending}>
        {sending ? 'Refunding' : 'Refund'}
      </button>
    </form>
  )
}

function LinkDialog({ testShop, onClose }: { testShop: boolean; onClose: () => void }) {
  // One key for as long as the form says the same thing. If a reply gets lost
  // and the person tries again, they get the same link, not a second one.
  const sent = useRef({ form: '', key: '' })
  const [made, setMade] = useState<MadeLink>()
  const [paid, setPaid] = useState<Checkout>()
  const [problem, setProblem] = useState('')
  const [sending, setSending] = useState(false)

  // The customer may be paying on their phone while this is still open.
  useEffect(() => {
    if (!made || paid) return
    let current = true
    const timer = setInterval(async () => {
      try {
        const latest = await getCheckout(made.id)
        if (current && latest.state === 'paid') setPaid(latest)
      } catch {
        // The payments list says when we're offline.
      }
    }, 1500)
    return () => {
      current = false
      clearInterval(timer)
    }
  }, [made, paid])

  async function create(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    const link: NewLink = {
      amount: Math.round(Number(form.get('amount')) * 100),
      description: String(form.get('description')),
      // A test shop has no website, so its customers can open a shop of their own.
      return_url: testShop ? `${location.origin}/open` : String(form.get('return_url')),
    }
    const text = JSON.stringify(link)
    if (sent.current.form !== text) sent.current = { form: text, key: `link ${crypto.randomUUID()}` }
    setProblem('')
    setSending(true)
    try {
      setMade(await createLink(link, sent.current.key))
    } catch (error) {
      setProblem(error instanceof Refused ? sentence(error.message) : "I couldn't reach the server. Try again.")
    }
    setSending(false)
  }

  if (paid)
    return (
      <Dialog title="You got paid" onClose={onClose}>
        <div role="status">
          <p>
            Someone just paid <b>{money(paid.amount)}</b> for {paid.description}.
          </p>
        </div>
        <button className="button" onClick={onClose}>
          See it in your shop
        </button>
      </Dialog>
    )

  return (
    <Dialog title={made ? 'Your link is ready' : 'New payment link'} onClose={onClose}>
      <div role="alert">{problem && <p className="problem">{problem}</p>}</div>
      {made ? (
        <>
          {onPhone ? (
            <p>Send the link to a friend, or pay it yourself.</p>
          ) : (
            <>
              <p>Scan this with your phone, or send the link to a friend.</p>
              <img className="qr" alt="Code that opens the payment page" src={qr(made.url)} />
            </>
          )}
          <Copy text={made.url} label="Copy link">
            <input readOnly value={made.url} aria-label="Payment link" onFocus={(event) => event.target.select()} />
          </Copy>
          <a href={made.url} target="_blank" rel="noreferrer">
            Open the payment page here
          </a>
          <p className="hint">It works until {moment(made.expires_at)}, and can only be paid once.</p>
        </>
      ) : (
        <form onSubmit={create}>
          <label htmlFor="description">What it's for</label>
          <input
            id="description"
            name="description"
            maxLength={200}
            placeholder={testShop ? 'Birthday cake' : 'Leather sandals, size 42'}
            required
          />
          <label htmlFor="amount">Amount in naira</label>
          <input
            id="amount"
            name="amount"
            type="number"
            min="100"
            max="10000000"
            step="0.01"
            placeholder="5000"
            required
          />
          {!testShop && (
            <>
              <label htmlFor="return_url">Your website</label>
              <input id="return_url" name="return_url" type="url" placeholder="https://" required />
              <p className="hint">Customers go back here after paying.</p>
            </>
          )}
          <button className="button" disabled={sending}>
            {sending ? 'Creating' : 'Create link'}
          </button>
        </form>
      )}
    </Dialog>
  )
}

/** Nobody can scan a code on the phone they're holding. */
const onPhone = matchMedia('(pointer: coarse) and (max-width: 700px)').matches

/** A QR code as a picture. Our security rules only allow pictures from a data: address. */
const qr = (text: string) => `data:image/svg+xml,${encodeURIComponent(renderSVG(text, { border: 0 }))}`

/** The browser's own dialog: it traps focus, and closes with Escape. */
function Dialog({ title, onClose, children }: { title: string; onClose: () => void; children: React.ReactNode }) {
  const ref = useRef<HTMLDialogElement>(null)
  useEffect(() => {
    const dialog = ref.current
    dialog?.showModal()
    return () => dialog?.close()
  }, [])
  return (
    <dialog ref={ref} onCancel={onClose} onClick={(event) => event.target === ref.current && onClose()}>
      <div className="sheet">
        <div className="title">
          <h2>{title}</h2>
          <button className="plain" onClick={onClose}>
            Close
          </button>
        </div>
        {children}
      </div>
    </dialog>
  )
}

function SignIn({ onDone }: { onDone: () => void }) {
  const [problem, setProblem] = useState('')
  const [sending, setSending] = useState(false)
  const [site, setSite] = useState<Site>()
  const [closed] = useState(() => {
    const shop = ownShop()
    return shop && !shop.open ? shop.name : undefined
  })

  useEffect(() => {
    getSite()
      .then(setSite)
      .catch(() => {}) // people with a key can still sign in
  }, [])

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const apiKey = String(new FormData(event.currentTarget).get('api_key'))
    setProblem('')
    setSending(true)
    try {
      await signIn(apiKey)
      onDone()
    } catch (error) {
      setProblem(isSignedOut(error) ? "That API key isn't right." : "I couldn't sign you in. Try again.")
      setSending(false)
    }
  }

  return (
    <main className="signin">
      <div>
        <a href="/">Back to the home page</a>
        <h1>{closed ? `${closed} has closed` : 'See what the shop sees'}</h1>
        <p>
          {closed
            ? 'I deleted it, with its key and its links. Thanks for trying it out.'
            : site?.test_shop_days
              ? 'Open a shop of your own, or look around mine. You don’t need an account.'
              : site?.demo && 'Look around a demo shop. You don’t need an account.'}
        </p>
        {!!site?.test_shop_days && (
          <a className="button" href="/open">
            {closed ? 'Open another shop' : 'Open a test shop'}
          </a>
        )}
        {site?.demo && (
          <a className="button alt" href="/dashboard?look">
            Look around my demo shop
          </a>
        )}
      </div>
      <form onSubmit={submit}>
        <h2>Have a shop here?</h2>
        <div role="alert">{problem && <p className="problem">{problem}</p>}</div>
        <label htmlFor="api_key">API key</label>
        <input id="api_key" name="api_key" type="password" autoComplete="off" placeholder="sk_test_" required />
        <button className="button alt" disabled={sending}>
          {sending ? 'Signing in' : 'Sign in'}
        </button>
      </form>
    </main>
  )
}
