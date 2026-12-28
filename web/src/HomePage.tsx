import '@fontsource-variable/archivo'
import '@fontsource-variable/spline-sans-mono'
import { useEffect, useRef, useState } from 'react'
import { getPlug, getSite, openDemo, openPlug, pullPlug, Refused, type PlugState, type Site } from './api'
import './home.css'
import { Bank, Books, Phone, Servers, Socket } from './pictures'
import { sentence } from './text'

const price = '₦24,500'

/** What the page is showing. The server decides, and we only pace it. */
type Step = 'idle' | 'sending' | 'going' | 'back' | 'home' | 'dark' | 'waiting'

function stepOf(p: PlugState): Step {
  if (p.pulled_at === 'written') return 'dark'
  if (p.stage === 'written') return 'home'
  if (!p.pulled_at) return p.stage === 'charged' ? 'back' : p.stage === 'saved' ? 'going' : 'sending'
  if (!p.spare) return 'dark'
  if (p.stage === 'sending') return 'sending'
  if (p.taken_by !== 2) return 'waiting'
  const answered = p.pulled_at === 'charged' ? p.asked >= 2 : p.charges >= 1
  return answered ? 'back' : 'going'
}

/** Where the order is on the line, in percent, and how long each part takes. */
const at = { phone: 12.5, books: 37.5, server: 62.5, bank: 87.5 }
const paths: Record<Step, [from: number, to: number, ms: number][]> = {
  idle: [],
  sending: [[at.phone, at.books, 1400]],
  going: [
    [at.books, at.server, 800],
    [at.server, at.bank, 1000],
  ],
  back: [
    [at.bank, at.server, 1700],
    [at.server, at.books, 1500],
  ],
  home: [[at.books, at.phone, 1200]],
  dark: [],
  waiting: [[at.books, at.books, 1]],
}

/**
 * After the plug is pulled, every step stays up long enough to read and none is
 * skipped, even if the servers are quicker.
 */
const atLeast: Record<Step, number> = {
  idle: 0,
  dark: 3600,
  waiting: 2200,
  sending: 1600,
  going: 2000,
  back: 3200,
  home: 0,
}
function nextStep(step: Step, plug: PlugState): Step {
  const goal = stepOf(plug)
  if (!plug.pulled_at || plug.pulled_at === 'written' || step === 'home') return goal
  const order: Step[] = ['dark', plug.pulled_at === 'sending' ? 'sending' : 'waiting', 'going', 'back', 'home']
  return order.indexOf(goal) > order.indexOf(step) ? order[order.indexOf(step) + 1]! : step
}

export default function HomePage() {
  const [site, setSite] = useState<Site>()
  const [id, setId] = useState('')
  const [plug, setPlug] = useState<PlugState>()
  const [step, setStep] = useState<Step>('idle')
  const [receipt, setReceipt] = useState(false)
  const [problem, setProblem] = useState('')
  const pulling = useRef(false)
  const since = useRef(0) // when the current step began
  const slip = useRef<HTMLDivElement>(null)
  const pin = useRef<HTMLElement>(null)

  useEffect(() => {
    getSite()
      .then(setSite)
      .catch(() => setProblem("We couldn't reach the server. Refresh the page to try again."))
  }, [])

  // Follow the payment until it's in the books.
  const over = plug?.stage === 'written' || plug?.stage === 'failed'
  useEffect(() => {
    if (!id || over) return
    let current = true
    const timer = setInterval(async () => {
      try {
        const latest = await getPlug(id)
        if (!current) return
        setPlug((now) => (now?.pulled_at && !latest.pulled_at ? now : latest)) // an older answer can arrive late
        setProblem('')
      } catch (error) {
        if (!current) return
        if (error instanceof Refused) stop(sentence(error.message))
        else setProblem('Connection lost. We keep trying.')
      }
    }, 200)
    return () => {
      current = false
      clearInterval(timer)
    }
  }, [id, over])

  // Move to the next step, but not before people could read the last one.
  const recovering = useRef(false) // the steps after the plug was pulled have begun
  useEffect(() => {
    if (plug?.stage === 'failed') return stop('Something went wrong with the demo. Please try again.')
    if (!plug) return
    const cut = Boolean(plug.pulled_at) && !recovering.current
    const next = cut ? 'dark' : nextStep(step, plug)
    if (next === step && !cut) return
    const left = recovering.current ? atLeast[step] - (performance.now() - since.current) : 0
    const timer = setTimeout(
      () => {
        recovering.current = Boolean(plug.pulled_at)
        since.current = performance.now()
        setStep(next)
      },
      Math.max(0, left),
    )
    return () => clearTimeout(timer)
  }, [plug, step])

  useEffect(() => {
    if (step !== 'home' && !(step === 'dark' && plug?.pulled_at === 'written')) return
    const timer = setTimeout(() => setReceipt(true), step === 'home' ? 1900 : 3600)
    return () => clearTimeout(timer)
  }, [step, plug?.pulled_at])

  // Move the order along its path.
  useEffect(() => {
    const still = matchMedia('(prefers-reduced-motion: reduce)').matches
    let frame = 0
    function move() {
      let ms = performance.now() - since.current
      const path = paths[step]
      for (const [i, [from, to, takes]] of path.entries()) {
        const last = i === path.length - 1
        if (ms > takes && !last) {
          ms -= takes
          continue
        }
        const k = still ? 1 : Math.min(1, ms / takes)
        const eased = k < 0.5 ? 2 * k * k : 1 - 2 * (1 - k) ** 2
        if (slip.current) slip.current.style.left = `${from + (to - from) * eased}%`
        break
      }
      frame = requestAnimationFrame(move)
    }
    move()
    return () => cancelAnimationFrame(frame)
  }, [step])

  // The marker on the timeline stops where the plug was pulled.
  const pulled = plug?.pulled_at ?? ''
  useEffect(() => {
    if (pulled) return
    const parts: Partial<Record<Step, [number, number, number]>> = {
      sending: [0, 15, 1400],
      going: [15, 50, 1800],
      back: [50, 85, 3200],
      home: [85, 100, 1200],
    }
    const part = parts[step]
    let frame = 0
    function move() {
      const [from, to, takes] = part ?? [0, 0, 1]
      const k = Math.min(1, (performance.now() - since.current) / takes)
      if (pin.current) pin.current.style.left = `${from + (to - from) * k}%`
      if (part) frame = requestAnimationFrame(move)
    }
    move()
    return () => cancelAnimationFrame(frame)
  }, [step, pulled])

  function stop(message: string) {
    setProblem(message)
    setId('')
    setPlug(undefined)
    setStep('idle')
  }

  async function buy() {
    setReceipt(false)
    setProblem('')
    setPlug(undefined)
    since.current = performance.now()
    setStep('sending')
    pulling.current = recovering.current = false
    try {
      setId((await openPlug()).id)
    } catch (error) {
      stop(error instanceof Refused ? sentence(error.message) : "We couldn't reach the server. Try again.")
    }
  }

  const canPull = Boolean(id) && step !== 'idle' && !pulled && !receipt
  async function pull() {
    if (!canPull || pulling.current) return
    pulling.current = true
    try {
      setPlug(await pullPlug(id))
    } catch (error) {
      pulling.current = false // a server that's still starting can't be killed yet
      if (!(error instanceof Refused)) setProblem("We couldn't reach the server. Try again.")
    }
  }

  async function checkout() {
    try {
      location.assign((await openDemo()).url)
    } catch (error) {
      setProblem(error instanceof Refused ? sentence(error.message) : "We couldn't reach the server. Try again.")
    }
  }

  const [title, text] = words(step, plug)
  const charged = Boolean(plug?.charges)
  const again = (plug?.asked ?? 0) > 1 && step !== 'going' && step !== 'waiting'
  const saved = plug && plug.stage !== 'sending'
  const written = plug?.stage === 'written' && step !== 'back'
  const lost = Boolean(pulled) && step === 'dark'

  return (
    <div className={`plug-page ${lost ? 'dark' : ''} ${pulled ? 'pulled' : ''}`}>
      <header>
        <a href="https://muftau.dev">Muftau Jimoh</a>
        <nav aria-label="Also here">
          {site?.crash && <a href="/crash">The market</a>}
          {site?.demo && <button onClick={checkout}>Checkout</button>}
          <a href="/dashboard">Shop sign-in</a>
        </nav>
      </header>
      <main>
        <div className="say" aria-live="polite">
          <h1>{title}</h1>
          <p>{text}</p>
        </div>

        <div className="line">
          <figure>
            <Phone />
            <figcaption>
              <b>You</b>Sandals, {price}
            </figcaption>
          </figure>
          <figure>
            <Books saved={Boolean(saved)} written={written} />
            <figcaption className={saved ? 'on' : ''}>
              <b>The books</b>
              {written ? `Paid ${price}` : saved ? 'Your order, to do' : 'Nothing written'}
            </figcaption>
          </figure>
          <figure>
            <Servers first={!pulled} second={Boolean(plug?.spare) && !lost} />
            <figcaption className={pulled ? 'on' : ''}>
              <b>The server</b>
              {lost ? 'No power' : pulled && plug?.spare ? 'A second one took over' : 'Does the work'}
            </figcaption>
          </figure>
          <figure>
            <Bank />
            <figcaption className={charged ? 'on' : ''}>
              <b>Your bank</b>
              {again ? 'Took nothing more' : charged ? `Took ${price}` : 'Took ₦0'}
            </figcaption>
          </figure>
          <div
            ref={slip}
            className={`slip ${step === 'idle' ? '' : lost ? 'show lost' : 'show'} ${step === 'back' || step === 'home' ? 'yes' : ''}`}
            aria-hidden="true"
          >
            Your order
            <svg viewBox="0 0 20 20">
              <circle cx="10" cy="10" r="10" />
              <path d="M5 10.5l3.4 3.3L15 7" />
            </svg>
          </div>
        </div>

        <div className="base">
          <div>
            <div className="act">
              {step === 'idle' && (
                <button className="go" onClick={buy} disabled={!site?.crash}>
                  Buy them for {price}
                </button>
              )}
              <div role="alert">
                {problem || (site && !site.crash) ? <p>{problem || 'The live demo is switched off here.'}</p> : null}
              </div>
            </div>
            <div className="track" aria-hidden="true">
              <span>Sending</span>
              <span>Order saved</span>
              <span className="bad">Money taken, not written down</span>
              <span>Done</span>
              <i ref={pin} className={pulled ? 'cut' : ''} />
            </div>
          </div>
          <Plug live={canPull} onPull={pull} pulled={Boolean(pulled)} />
        </div>
        <p className="small">Test money only. The server is a real program, and pulling the plug really kills it.</p>
      </main>
      {receipt && plug && <Receipt plug={plug} onAgain={buy} />}
    </div>
  )
}

function words(step: Step, p?: PlugState): [string, string] {
  const pulled = p?.pulled_at
  switch (step) {
    case 'idle':
      return [
        'Buy the sandals. Then pull the plug.',
        'This is a payment system, the part of a shop that takes your money. Cut its power halfway through your payment and see if it charges you twice.',
      ]
    case 'sending':
      return pulled
        ? ['Your phone sends it again.', 'It’s the same order with the same number, so sending it twice does no harm.']
        : ['Your order is on its way.', 'You can pull the server’s plug whenever you like. Go on.']
    case 'going':
      return pulled === 'charged'
        ? ['It asks the bank again.', 'It sends the same order number as last time. That number is about to save you.']
        : [
            'The server asks your bank for the money.',
            'Your order was written down first. Now its number goes to the bank.',
          ]
    case 'back':
      return pulled === 'charged'
        ? [
            'The bank says: I’ve done this one.',
            'It knows the number, so it repeats its first answer and leaves your money alone.',
          ]
        : pulled
          ? ['The bank takes your money, once.', 'It had never heard of this order until now.']
          : ['Your money has left. Nobody wrote it down yet.', 'This is the worst possible moment for a power cut.']
    case 'home':
      return ['Written down. The books match the bank.', 'Here comes your receipt.']
    case 'waiting':
      return [
        'A second server wakes up.',
        'It waits a few seconds, in case the first one is only slow. Then it takes over your unfinished order.',
      ]
    case 'dark':
      switch (pulled) {
        case 'charged':
          return [
            'The bank took your money. Then the server died.',
            `${price} is gone, and the books still say “to do”. A careless system would now charge you again.`,
          ]
        case 'written':
          return ['Too late. It’s already written down.', 'The payment was finished before you pulled the plug.']
        case 'sending':
          return [
            'You cut it before the order arrived.',
            'Nothing was saved and nothing was taken. Your phone still has the order.',
          ]
        default:
          return [
            'The server is dead. Your order isn’t.',
            'It was written down first, so it’s still on the list. The bank hasn’t taken your money.',
          ]
      }
  }
}

const moments: Record<PlugState['pulled_at'], string> = {
  '': 'Never',
  sending: 'Before the order arrived',
  saved: 'Before the bank',
  charged: 'After the bank, before the books',
  written: 'After it was done',
  failed: '',
}

function Receipt({ plug, onAgain }: { plug: PlugState; onAgain: () => void }) {
  const box = useRef<HTMLDialogElement>(null)
  useEffect(() => box.current?.showModal(), [])
  const pulled = plug.pulled_at
  return (
    <dialog ref={box} onCancel={onAgain} aria-labelledby="receipt">
      <h2 id="receipt">{pulled ? 'You still paid once.' : 'You paid once. Of course.'}</h2>
      <dl>
        <div>
          <dt>Taken from your card</dt>
          <dd>{price}</dd>
        </div>
        <div>
          <dt>Times the bank was asked</dt>
          <dd>{plug.asked}</dd>
        </div>
        <div>
          <dt>Times you were charged</dt>
          <dd>{plug.charges}</dd>
        </div>
        <div>
          <dt>Plug pulled</dt>
          <dd>{moments[pulled]}</dd>
        </div>
      </dl>
      <p>
        {pulled === 'charged'
          ? 'That was the worst moment there is. The order number saved you: the bank had seen it, so it answered without charging again.'
          : pulled
            ? 'Good, but not the worst you can do. Pull it in the red part, after the bank takes your money and before anyone writes it down.'
            : 'You never pulled the plug. Try again, and pull it during the red part.'}
      </p>
      {pulled === 'charged' ? (
        <>
          <a className="go" href="/crash">
            Now try 300 payments
          </a>
          <button className="go alt" onClick={onAgain}>
            Pull it at another moment
          </button>
        </>
      ) : (
        <>
          <button className="go" onClick={onAgain}>
            Pull it at another moment
          </button>
          <a className="go alt" href="/crash">
            Try it on 300 payments
          </a>
        </>
      )}
    </dialog>
  )
}

/** The plug can be dragged out or simply pressed. Its cord runs to the server. */
function Plug({ live, pulled, onPull }: { live: boolean; pulled: boolean; onPull: () => void }) {
  const button = useRef<HTMLButtonElement>(null)
  const cord = useRef<SVGPathElement>(null)
  const from = useRef<[number, number]>(null)

  useEffect(() => {
    const draw = () => {
      const b = button.current!.getBoundingClientRect()
      const page = cord.current!.ownerSVGElement!.getBoundingClientRect()
      const server = document.querySelector('.servers')!.getBoundingClientRect()
      const line = document.querySelector('.line')!.getBoundingClientRect()
      const unit = server.height / 120
      const s = b.width / 150
      const x0 = server.left + server.width / 2 + 40 * unit - page.left
      const y0 = server.top + 100 * unit - page.top
      const gap = line.left + line.width * 0.75 - page.left
      const under = line.bottom - page.top + 8
      const x = b.left - page.left + (pulled ? 74 : 75) * s
      const y = b.top - page.top + (pulled ? 155 : 111) * s
      const floor = b.bottom - page.top + 26
      const side = Math.min(page.width - 8, b.right - page.left + 12)
      cord.current!.setAttribute(
        'd',
        `M${x0} ${y0}H${gap - 12}Q${gap} ${y0} ${gap} ${y0 + 12}V${under - 22}Q${gap} ${under} ${gap + 24} ${under}` +
          `H${side - 34}Q${side} ${under} ${side} ${under + 34}V${floor - 30}Q${side} ${floor} ${side - 30} ${floor}` +
          `H${Math.min(x + 26, side - 30)}Q${x} ${floor} ${x} ${y}`,
      )
    }
    draw()
    const watch = new ResizeObserver(draw)
    // Any of these changing size can move the plug or the server.
    for (const part of document.querySelectorAll('.plug-page, .plug-page > header, .line, .base, .small'))
      watch.observe(part)
    return () => watch.disconnect()
  }, [pulled])

  return (
    <>
      <svg className="cord" aria-hidden="true">
        <path ref={cord} />
      </svg>
      <button
        ref={button}
        className="socket"
        disabled={!live}
        aria-label="Pull the server's plug"
        onClick={onPull}
        onPointerDown={(e) => {
          from.current = [e.clientX, e.clientY]
          e.currentTarget.setPointerCapture(e.pointerId)
        }}
        onPointerUp={() => (from.current = null)}
        onPointerMove={(e) => {
          if (from.current && Math.hypot(e.clientX - from.current[0], e.clientY - from.current[1]) > 26) {
            from.current = null
            onPull()
          }
        }}
      >
        {live && <span>Pull it out</span>}
        <Socket />
      </button>
    </>
  )
}
