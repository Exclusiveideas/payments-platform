import { useEffect, useRef, useState, type FormEvent } from 'react'
import {
  createLink,
  getDetail,
  getSite,
  getSummary,
  listPayments,
  lookAround,
  openDemo,
  Refused,
  signIn,
  signOut,
  type Detail,
  type NewLink,
  type Payment,
  type Status,
  type Summary,
} from './api'
import './dashboard.css'
import { money, sentence, when } from './text'

const statusNames: Record<Status, string> = {
  succeeded: 'Paid',
  declined: 'Declined',
  pending: 'Processing',
  unknown: 'Checking with bank',
}

const cardNames: Record<string, string> = { test_ok: 'Test card 4242', test_declined: 'Test card 0002' }

/** Links for visitors end in ?look. They open the demo shop without a key. */
const wantsToLook = () => new URLSearchParams(location.search).has('look')

const isSignedOut = (error: unknown) => error instanceof Refused && error.status === 401

export default function Dashboard() {
  const [summary, setSummary] = useState<Summary>()
  const [signedOut, setSignedOut] = useState(false)
  const [offline, setOffline] = useState(false)
  const [filter, setFilter] = useState<Status | ''>('')
  const [payments, setPayments] = useState<Payment[]>()
  const [more, setMore] = useState<boolean>()
  const [selected, setSelected] = useState<string>()
  const [linking, setLinking] = useState(false)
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
      history.replaceState(null, '', '/dashboard')
      setSummary(undefined)
      setPayments(undefined)
      setSignedOut(true)
    } catch {
      setOffline(true) // still signed in, so don't pretend otherwise
    }
  }

  async function buy() {
    setProblem('')
    try {
      location.assign((await openDemo()).url)
    } catch (error) {
      setProblem(error instanceof Refused ? sentence(error.message) : "We couldn't reach the server. Try again.")
    }
  }

  if (signedOut) return <SignIn onDone={() => setSignedOut(false)} />
  if (!summary) return <p className="loading">{offline ? "Can't connect. We keep trying." : 'Loading'}</p>

  return (
    <div className="dash">
      <header>
        <div className="bar">
          <strong>{summary.shop}</strong>
          <span className="mode">Test mode</span>
          <nav aria-label="This project">
            {summary.read_only && (
              <>
                <a href="/">Pull the plug</a>
                <a href="/how">How it works</a>
              </>
            )}
            <button className="plain" onClick={leave}>
              {summary.read_only ? 'Use an API key' : 'Sign out'}
            </button>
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
      {offline && (
        <p className="offline" role="status">
          Connection lost. These numbers may be out of date. We keep trying.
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
          {!summary.read_only && (
            <button className="button" onClick={() => setLinking(true)}>
              New payment link
            </button>
          )}
        </div>
        {payments && (
          <PaymentTable
            payments={payments}
            filtered={filter !== ''}
            visitor={summary.read_only}
            onSelect={setSelected}
          />
        )}
        {more && (
          <button className="more" onClick={showMore}>
            Show older payments
          </button>
        )}
      </main>
      {selected && <PaymentDialog key={selected} id={selected} onClose={() => setSelected(undefined)} />}
      {linking && <LinkDialog onClose={() => setLinking(false)} />}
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

type TableProps = { payments: Payment[]; filtered: boolean; visitor: boolean; onSelect: (id: string) => void }

function PaymentTable({ payments, filtered, visitor, onSelect }: TableProps) {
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
        {payments.map((p) => (
          <tr key={p.id} onClick={() => onSelect(p.id)}>
            <td>
              <button className="open">{p.description || 'API payment'}</button>
            </td>
            <td className="number">{money(p.amount)}</td>
            <td>
              <StatusTag status={p.status} />
            </td>
            <td className="wide">{cardNames[p.card] ?? p.card}</td>
            <td className="wide">{when(p.created_at)}</td>
          </tr>
        ))}
      </tbody>
    </table>
  )
}

const StatusTag = ({ status }: { status: Status }) => <span className={`tag ${status}`}>{statusNames[status]}</span>

function PaymentDialog({ id, onClose }: { id: string; onClose: () => void }) {
  const [detail, setDetail] = useState<Detail>()
  const [failed, setFailed] = useState(false)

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
  }, [id])

  const kobo = (account: string) => detail?.entries.find((e) => e.account === account)?.amount ?? 0

  return (
    <Dialog title={detail ? money(detail.amount) : 'Payment'} onClose={onClose}>
      {failed && <p className="problem">Can't load the latest details. We keep trying.</p>}
      {detail && (
        <>
          <p>
            <StatusTag status={detail.status} /> {detail.description || 'API payment'}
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
              {detail.status === 'unknown' && "The bank hasn't answered. We're asking again, and can't charge twice"}
              <time>{when(detail.updated_at)}</time>
            </li>
            {detail.notifications.map((n) => (
              <li key={n.id} className={n.next_try_at ? 'now' : ''}>
                {n.delivered_at && 'Your server was told'}
                {n.gave_up_at && "Your server didn't accept our message, so we stopped trying"}
                {n.next_try_at &&
                  (n.tries
                    ? `Your server hasn't accepted our message. Tries so far: ${n.tries}`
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
                <dt>Our fee</dt>
                <dd>{money(-kobo('our_fees'))}</dd>
                <dt>Added to your balance</dt>
                <dd>{money(kobo('shop_waiting'))}</dd>
              </dl>
            </>
          )}
          <p className="id">{detail.id}</p>
        </>
      )}
    </Dialog>
  )
}

function LinkDialog({ onClose }: { onClose: () => void }) {
  // One key for as long as the form says the same thing. If a reply gets lost
  // and the person tries again, they get the same link, not a second one.
  const sent = useRef({ form: '', key: '' })
  const [url, setUrl] = useState('')
  const [problem, setProblem] = useState('')
  const [copied, setCopied] = useState(false)
  const [sending, setSending] = useState(false)

  async function create(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    const link: NewLink = {
      amount: Math.round(Number(form.get('amount')) * 100),
      description: String(form.get('description')),
      return_url: String(form.get('return_url')),
    }
    const text = JSON.stringify(link)
    if (sent.current.form !== text) sent.current = { form: text, key: `link ${crypto.randomUUID()}` }
    setProblem('')
    setSending(true)
    try {
      setUrl((await createLink(link, sent.current.key)).url)
    } catch (error) {
      setProblem(error instanceof Refused ? sentence(error.message) : "We couldn't reach the server. Try again.")
    }
    setSending(false)
  }

  async function copy() {
    try {
      await navigator.clipboard.writeText(url)
      setCopied(true)
    } catch {
      setProblem("Your browser didn't let us copy it. Select the link and copy it yourself.")
    }
  }

  return (
    <Dialog title={url ? 'Your link is ready' : 'New payment link'} onClose={onClose}>
      <div role="alert">{problem && <p className="problem">{problem}</p>}</div>
      {url ? (
        <>
          <p>Send it to your customer. It works for 24 hours and can only be paid once.</p>
          <input readOnly value={url} aria-label="Payment link" onFocus={(event) => event.target.select()} />
          <button className="button" onClick={copy}>
            {copied ? 'Copied' : 'Copy link'}
          </button>
          <a href={url} target="_blank" rel="noreferrer">
            Open the payment page
          </a>
        </>
      ) : (
        <form onSubmit={create}>
          <label htmlFor="amount">Amount in naira</label>
          <input id="amount" name="amount" type="number" min="100" max="10000000" step="0.01" required />
          <label htmlFor="description">What it's for</label>
          <input id="description" name="description" maxLength={200} placeholder="Leather sandals, size 42" required />
          <label htmlFor="return_url">Your website</label>
          <input id="return_url" name="return_url" type="url" placeholder="https://" required />
          <p className="hint">Customers go back here after paying.</p>
          <button className="button" disabled={sending}>
            {sending ? 'Creating' : 'Create link'}
          </button>
        </form>
      )}
    </Dialog>
  )
}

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
  const [demo, setDemo] = useState(false)

  useEffect(() => {
    let current = true
    getSite()
      .then((site) => {
        if (!current) return
        setDemo(site.demo)
        if (site.demo && wantsToLook()) look()
      })
      .catch(() => {}) // people with a key can still sign in
    return () => void (current = false)
  }, [])

  async function look() {
    setProblem('')
    try {
      await lookAround()
      onDone()
    } catch {
      setProblem("We couldn't open the demo shop. Try again.")
    }
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const apiKey = String(new FormData(event.currentTarget).get('api_key'))
    setProblem('')
    setSending(true)
    try {
      await signIn(apiKey)
      onDone()
    } catch (error) {
      setProblem(isSignedOut(error) ? "That API key isn't right." : "We couldn't sign you in. Try again.")
      setSending(false)
    }
  }

  return (
    <main className="signin">
      <div>
        <a href="/">Back to the home page</a>
        <h1>See what the shop sees</h1>
        <div role="alert">{problem && <p className="problem">{problem}</p>}</div>
        {demo && (
          <>
            <p>Look around a demo shop. You don’t need an account.</p>
            <button className="button" onClick={look}>
              Look around
            </button>
          </>
        )}
      </div>
      <form onSubmit={submit}>
        <h2>Have a shop here?</h2>
        <label htmlFor="api_key">API key</label>
        <input id="api_key" name="api_key" type="password" autoComplete="off" placeholder="sk_test_" required />
        <button className="button alt" disabled={sending}>
          {sending ? 'Signing in' : 'Sign in'}
        </button>
      </form>
    </main>
  )
}
