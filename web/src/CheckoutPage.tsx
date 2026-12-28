import { useEffect, useState, type FormEvent } from 'react'
import { getCheckout, payCheckout, Refused, type Checkout } from './api'
import './checkout.css'
import { money, sentence } from './text'

const testCards = [
  { number: '4242 4242 4242 4242', does: 'pays' },
  { number: '4000 0000 0000 0002', does: 'is declined' },
]

export default function CheckoutPage({ id }: { id: string }) {
  const [checkout, setCheckout] = useState<Checkout>()
  const [missing, setMissing] = useState(false)
  // True when we've lost touch with the server and don't know the latest state.
  const [offline, setOffline] = useState(false)
  // Goes up after each check, which starts the timer for the next one.
  const [checks, setChecks] = useState(0)

  const waiting = checkout?.state === 'processing' || checkout?.state === 'checking'
  const mustCheck = !missing && (!checkout || waiting || offline)

  // Keep asking the server until there's nothing left to wait for. Asking is
  // always safe. It also means a refresh in the middle of a payment is fine.
  useEffect(() => {
    if (!mustCheck) return
    let current = true
    const timer = setTimeout(
      async () => {
        try {
          const latest = await getCheckout(id)
          if (!current) return
          setCheckout(latest)
          setOffline(false)
        } catch (error) {
          if (!current) return
          if (error instanceof Refused) setMissing(true)
          else setOffline(true)
        }
        setChecks((n) => n + 1)
      },
      checks === 0 ? 0 : 1000,
    )
    return () => {
      current = false
      clearTimeout(timer)
    }
  }, [id, mustCheck, checks])

  if (missing)
    return <Message title="We can't find this checkout">Check the link, or ask the shop to send you a new one.</Message>
  if (!checkout)
    return (
      <Message title={offline ? "Can't connect" : 'Loading'}>
        {offline && 'Check your internet. We keep trying.'}
      </Message>
    )

  return (
    <div className="page">
      <aside>
        <div className={checkout.state === 'paid' ? 'bill paid' : 'bill'}>
          <p className="shop">{checkout.shop}</p>
          <p>{checkout.description}</p>
          <p className="total">
            {checkout.state === 'paid' ? 'Paid' : 'To pay'}
            <b>{money(checkout.amount)}</b>
          </p>
        </div>
      </aside>
      <main>
        <div className="panel">
          {offline ? (
            <Status busy title="Connection lost">
              We're checking what happened to your payment. Don't worry: you can't be charged twice for this order.
            </Status>
          ) : (
            <Panel id={id} checkout={checkout} onChange={setCheckout} onLost={() => setOffline(true)} />
          )}
        </div>
        <p className="test">Test mode. No real money moves, and real cards are refused.</p>
      </main>
    </div>
  )
}

type PanelProps = {
  id: string
  checkout: Checkout
  onChange: (checkout: Checkout) => void
  onLost: () => void
}

function Panel({ id, checkout, onChange, onLost }: PanelProps) {
  switch (checkout.state) {
    case 'processing':
      return (
        <Status busy title="Talking to the bank">
          This usually takes a few seconds.
        </Status>
      )
    case 'checking':
      return (
        <Status busy title="Still checking with the bank">
          The bank is slow to answer, so we're asking again. You won't be charged twice. You can close this page: we'll
          finish the payment and tell {checkout.shop}.
        </Status>
      )
    case 'paid':
      return (
        <Status title="Payment complete">
          You paid {checkout.shop} {money(checkout.amount)}.
          <a className="button" href={checkout.return_url}>
            {/* Only the demo shop lives on our own site. */}
            {checkout.return_url.startsWith(location.origin + '/')
              ? 'See it arrive at the shop'
              : `Back to ${checkout.shop}`}
          </a>
        </Status>
      )
    case 'expired':
      return (
        <Status title="This checkout has expired">
          You haven't been charged. Go back to the shop to start again.
          <a className="button" href={checkout.return_url}>
            Back to {checkout.shop}
          </a>
        </Status>
      )
    default:
      return <CardForm id={id} checkout={checkout} onChange={onChange} onLost={onLost} />
  }
}

function CardForm({ id, checkout, onChange, onLost }: PanelProps) {
  const [card, setCard] = useState('')
  const [problem, setProblem] = useState(
    checkout.state === 'declined' ? 'That card was declined and no money was taken. Try another card.' : '',
  )
  const [sending, setSending] = useState(false)

  async function pay(event: FormEvent) {
    event.preventDefault()
    setProblem('')
    setSending(true)
    try {
      onChange(await payCheckout(id, card))
    } catch (error) {
      setSending(false)
      // No answer doesn't mean no payment. Look before letting anyone try again.
      if (error instanceof Refused) setProblem(sentence(error.message))
      else onLost()
    }
  }

  return (
    <form onSubmit={pay}>
      <h1>Pay with card</h1>
      {/* Keep the box in place so screen readers announce what appears in it. */}
      <div role="alert">{problem && <p className="problem">{problem}</p>}</div>
      <label htmlFor="card">Card number</label>
      <input
        id="card"
        value={card}
        onChange={(event) => setCard(spaced(event.target.value))}
        inputMode="numeric"
        autoComplete="off"
        placeholder="0000 0000 0000 0000"
        required
      />
      <button className="button" disabled={sending}>
        {sending ? 'Sending' : `Pay ${money(checkout.amount)}`}
      </button>
      <div className="cards">
        <p>Test cards you can use:</p>
        {testCards.map(({ number, does }) => (
          <button type="button" key={number} onClick={() => setCard(number)}>
            <span>{number}</span> {does}
          </button>
        ))}
      </div>
    </form>
  )
}

function Status({ title, busy, children }: { title: string; busy?: boolean; children: React.ReactNode }) {
  return (
    <div className="status" role="status">
      {busy && <span className="spinner" aria-hidden="true" />}
      <h1>{title}</h1>
      <div>{children}</div>
    </div>
  )
}

function Message({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <main className="message">
      <Status title={title}>{children}</Status>
    </main>
  )
}

/** Groups a card number in fours: "42424242" becomes "4242 4242". */
const spaced = (text: string) =>
  text
    .replace(/\D/g, '')
    .slice(0, 16)
    .replace(/(.{4})(?=.)/g, '$1 ')
