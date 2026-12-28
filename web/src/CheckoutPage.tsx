import { useEffect, useState, type FormEvent } from 'react'
import { getCheckout, payCheckout, Refused, type Checkout } from './api'
import './checkout.css'
import { money, sentence } from './text'

const testCards = [
  { number: '4242 4242 4242 4242', does: 'pays', name: 'This one pays' },
  { number: '4000 0000 0000 0002', does: 'is declined', name: 'This one is declined' },
]

export default function CheckoutPage({ id }: { id: string }) {
  const [checkout, setCheckout] = useState<Checkout>()
  const [missing, setMissing] = useState(false)
  // True when we've lost touch with the server and don't know the latest state.
  const [offline, setOffline] = useState(false)
  // Goes up after each check, which starts the timer for the next one.
  const [checks, setChecks] = useState(0)

  const paid = checkout?.state === 'paid'
  const waiting = checkout?.state === 'processing' || checkout?.state === 'checking'
  const mustCheck = !missing && (!checkout || waiting || paid || offline)

  // Keep asking the server until there's nothing left to wait for. Asking is
  // always safe. It also means a refresh in the middle of a payment is fine.
  // Once it's paid, look now and then: the shop may refund it.
  useEffect(() => {
    if (!mustCheck) return
    let current = true
    const timer = setTimeout(
      async () => {
        try {
          if (paid && document.hidden) return setChecks((n) => n + 1)
          const latest = await getCheckout(id)
          if (!current) return
          setCheckout(latest)
          setOffline(false)
        } catch (error) {
          if (!current) return
          if (paid) return setChecks((n) => n + 1) // what we show is still true
          if (error instanceof Refused) setMissing(true)
          else setOffline(true)
        }
        setChecks((n) => n + 1)
      },
      checks === 0 ? 0 : paid ? 4000 : 1000,
    )
    return () => {
      current = false
      clearTimeout(timer)
    }
  }, [id, mustCheck, paid, checks])

  if (missing)
    return (
      <Message title="We can't find this checkout">
        Check the link, or ask the shop to send you a new one. Test shops and their links are deleted after a few days.
      </Message>
    )
  if (!checkout)
    return (
      <Message title={offline ? "Can't connect" : 'Loading'}>
        {offline && 'Check your internet. We keep trying.'}
      </Message>
    )

  return (
    <div className={checkout.test_shop ? 'page made-up' : 'page'}>
      {checkout.test_shop && (
        <p className="warning">
          <b>This shop isn’t real.</b> A visitor made it up to try out a payment system. Nothing is for sale.
        </p>
      )}
      <aside>
        <div className={checkout.state === 'paid' ? 'bill paid' : 'bill'}>
          <p className="shop">{checkout.shop}</p>
          <p>{checkout.description}</p>
          <p className="total">
            {checkout.state === 'paid' ? 'Paid' : 'To pay'}
            <b>{money(checkout.amount)}</b>
          </p>
          {checkout.refunded > 0 && (
            <p className="back">
              Refunded <b>{money(checkout.refunded)}</b>
            </p>
          )}
          {checkout.refunding > 0 && (
            <p className="back">
              On its way back <b>{money(checkout.refunding)}</b>
            </p>
          )}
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
        <p className="test">
          Test mode. No real money moves{checkout.test_shop ? '.' : ', and real cards are refused.'}
        </p>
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
        <Status title={paidTitle(checkout)}>
          {checkout.refunded + checkout.refunding > 0 ? (
            <Refunds checkout={checkout} />
          ) : (
            <>
              You paid {checkout.shop} {money(checkout.amount)}
              {checkout.test_shop ? ' in test money. They can see it on their dashboard now.' : '.'}
            </>
          )}
          <WayBack checkout={checkout} />
        </Status>
      )
    case 'expired':
      return (
        <Status title="This checkout has expired">
          You haven't been charged.{!checkout.test_shop && ' Go back to the shop to start again.'}
          <WayBack checkout={checkout} />
        </Status>
      )
    default:
      return <CardForm id={id} checkout={checkout} onChange={onChange} onLost={onLost} />
  }
}

function paidTitle({ amount, refunded, refunding }: Checkout) {
  if (refunding > 0) return 'Your refund is on its way'
  if (refunded === amount) return 'You got your money back'
  return refunded > 0 ? 'You got some money back' : 'Payment complete'
}

/** What the shop gave back, and what the bank still has to confirm. */
function Refunds({ checkout: { shop, amount, refunded, refunding } }: { checkout: Checkout }) {
  return (
    <>
      You paid {shop} {money(amount)}.
      {refunded > 0 && ` ${refunded === amount ? 'All of it' : money(refunded)} went back to your card.`}
      {refunding > 0 && ` The bank is sending ${money(refunding)} back to your card. You don't need to do anything.`}
    </>
  )
}

/** The button that leaves this page. */
function WayBack({ checkout }: { checkout: Checkout }) {
  const { return_url: url, shop, state, test_shop: made_up } = checkout
  // Only our own shops can send people to our own site.
  const ours = url.startsWith(location.origin + '/')
  return (
    <a className="button" href={url}>
      {ours && made_up && 'Open a shop of your own'}
      {ours && !made_up && (state === 'paid' ? 'See it arrive at the shop' : `Back to ${shop}`)}
      {/* Strangers choose this address, so say where it really goes. */}
      {!ours && (made_up ? `Go to ${new URL(url).host}` : `Back to ${shop}`)}
    </a>
  )
}

function CardForm({ id, checkout, onChange, onLost }: PanelProps) {
  const [card, setCard] = useState('')
  const [problem, setProblem] = useState(
    checkout.state === 'declined' ? 'That card was declined and no money was taken. Try another card.' : '',
  )
  const [sending, setSending] = useState(false)

  async function pay(number: string) {
    setProblem('')
    setSending(true)
    try {
      onChange(await payCheckout(id, number))
    } catch (error) {
      setSending(false)
      // No answer doesn't mean no payment. Look before letting anyone try again.
      if (error instanceof Refused) setProblem(sentence(error.message))
      else onLost()
    }
  }

  // A made-up shop gets no box to type in, so nobody can be talked into giving
  // it their real card.
  if (checkout.test_shop)
    return (
      <div className="status">
        <h1>Pick a test card</h1>
        <div role="alert">{problem && <p className="problem">{problem}</p>}</div>
        {testCards.map(({ number, name }) => (
          <button className="bank-card" key={number} disabled={sending} onClick={() => pay(number)}>
            <b>{name}</b>
            <span>{number}</span>
          </button>
        ))}
        <p>Tap one to pay {money(checkout.amount)}. You never need your own card here.</p>
      </div>
    )

  function submit(event: FormEvent) {
    event.preventDefault()
    pay(card)
  }

  return (
    <form onSubmit={submit}>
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
