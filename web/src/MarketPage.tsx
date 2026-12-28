import { useEffect, useRef, useState } from 'react'
import { crash, getCrash, Refused, startCrashRun, type CrashState, type Target } from './api'
import { createMarket, type Place } from './market'
import './market.css'
import { story } from './story'
import { sentence } from './text'

const total = 300

const targets: { id: Target; name: string }[] = [
  { id: 'server-1', name: 'Server 1' },
  { id: 'server-2', name: 'Server 2' },
  { id: 'server-3', name: 'Server 3' },
  { id: 'database', name: 'The books' },
]

export default function MarketPage() {
  const [state, setState] = useState<CrashState>()
  const [offline, setOffline] = useState(false)
  const [problem, setProblem] = useState('')
  const [news, setNews] = useState('')
  const [flat, setFlat] = useState(false) // no 3D on this device
  const canvas = useRef<HTMLCanvasElement>(null)
  const top = useRef<HTMLElement>(null)
  const bar = useRef<HTMLElement>(null)
  const tags = useRef<Partial<Record<Place, HTMLElement | null>>>({})
  const market = useRef<ReturnType<typeof createMarket>>(null)
  const seen = useRef<CrashState>(undefined)
  const told = useRef(0)
  const busy = state?.phase === 'starting' || state?.phase === 'running'

  // Watch closely during a run. Otherwise look now and then, in case another
  // visitor starts one: everybody watches the same run.
  useEffect(() => {
    let current = true
    let timer: ReturnType<typeof setTimeout>
    async function refresh() {
      if (!document.hidden) {
        try {
          const latest = await getCrash()
          if (!current) return
          setState(latest)
          setOffline(false)
        } catch {
          if (!current) return
          setOffline(true)
        }
      }
      timer = setTimeout(refresh, busy ? 250 : 2000)
    }
    refresh()
    return () => {
      current = false
      clearTimeout(timer)
    }
  }, [busy])

  async function act(action: () => Promise<CrashState>) {
    setProblem('')
    try {
      setState(await action())
    } catch (error) {
      setProblem(error instanceof Refused ? sentence(error.message) : "We couldn't reach the site. Try again.")
    }
  }

  const canBreak = (index: number) =>
    Boolean(state?.phase === 'running' && state.can_break && (index < 3 ? state.servers[index] : state.database))
  const press = useRef<(target: Target) => void>(undefined)
  press.current = (target) => {
    if (canBreak(targets.findIndex((t) => t.id === target))) act(() => crash(target))
  }

  useEffect(() => {
    try {
      market.current = createMarket({
        canvas: canvas.current!,
        onPress: (target) => press.current?.(target),
        onPlace(place, x, y) {
          const tag = tags.current[place]
          if (!tag) return
          const half = tag.offsetWidth / 2 + 6
          const inside = Math.max(half, Math.min(innerWidth - half, x))
          tag.style.transform = `translate(${inside}px, ${y}px) translate(-50%, -50%)`
        },
      })
    } catch {
      setFlat(true)
      return
    }
    const fit = () => {
      const narrow = innerWidth < 760
      market.current?.resize({
        width: innerWidth,
        height: innerHeight - bar.current!.offsetHeight,
        top: narrow ? top.current!.offsetTop + top.current!.offsetHeight : 0,
      })
    }
    fit()
    const watch = new ResizeObserver(fit)
    watch.observe(document.documentElement)
    watch.observe(top.current!)
    watch.observe(bar.current!)
    return () => {
      watch.disconnect()
      market.current?.dispose()
      market.current = null
    }
  }, [])

  useEffect(() => {
    if (!state) return
    market.current?.update(state)
    const said = seen.current && story(seen.current, state)
    if (said && (said.urgent || performance.now() - told.current > 2600)) {
      setNews(said.text)
      told.current = performance.now()
    } else if (seen.current?.phase !== state.phase || seen.current?.run !== state.run) setNews('')
    seen.current = state
  }, [state])

  const orders = state?.orders ?? ''
  const count = (letters: string) => [...orders].filter((o) => letters.includes(o)).length
  const waiting = count('c')
  const done = state?.phase === 'finished' || state?.phase === 'failed'

  return (
    <div className={flat ? 'market flat' : 'market'}>
      <canvas ref={canvas} aria-hidden="true" />
      <section ref={top} className="intro">
        <a href="/">Back to your own payment</a>
        {done ? (
          <Result state={state} />
        ) : (
          <>
            <h1>Every bike is a payment. Turn the lights off.</h1>
            <p>
              Three servers take {total} orders to the bank, then write them in the books. Cut the power to any of them
              and see if anyone pays twice.
            </p>
          </>
        )}
      </section>

      <div className="tags">
        {targets.map(({ id, name }, i) => {
          const down = state?.phase === 'running' && !(i < 3 ? state.servers[i] : state.database)
          return (
            <button
              key={id}
              ref={(e) => void (tags.current[id] = e)}
              className={down ? 'down' : ''}
              disabled={!canBreak(i)}
              onClick={() => press.current?.(id)}
            >
              {name} {down ? <i>No power</i> : canBreak(i) && <i>Cut the power</i>}
            </button>
          )
        })}
        <span ref={(e) => void (tags.current.bank = e)}>Bank</span>
        <span ref={(e) => void (tags.current.shoppers = e)}>Shoppers</span>
      </div>

      <section ref={bar} className="bar">
        <p className="news" role="status">
          {problem || (offline && 'Connection lost. We keep trying.') || news || resting(state)}
        </p>
        <dl>
          <div>
            <dt>finished</dt>
            <dd>
              {count('sd')} of {total}
            </dd>
          </div>
          <div className={waiting ? 'warn' : ''}>
            <dt>charged, not written down</dt>
            <dd>{waiting}</dd>
          </div>
          <div>
            <dt>charged twice</dt>
            <dd>{state?.twice ?? 0}</dd>
          </div>
        </dl>
        <button disabled={!state || busy} onClick={() => act(startCrashRun)}>
          {state?.phase === 'starting'
            ? 'Starting the servers'
            : state?.phase === 'running'
              ? 'Orders are coming in'
              : state?.run
                ? 'Open it again'
                : 'Open the market'}
        </button>
      </section>
    </div>
  )
}

function resting(state?: CrashState): string {
  switch (state?.phase) {
    case 'starting':
      return 'Starting three real servers and a database.'
    case 'running':
      return state.can_break
        ? 'Orders are coming in. Press a building to cut its power.'
        : 'No more power cuts for this run, so it can finish.'
    case 'finished':
      return 'One order in ten used a card that is always declined, and the shop refunded part of every fourth order.'
    case 'failed':
      return ''
    default:
      return `The market is quiet. Open it to send ${total} orders.`
  }
}

function Result({ state }: { state: CrashState }) {
  if (state.phase === 'failed')
    return (
      <>
        <h1>This run didn’t finish</h1>
        <p>Something went wrong with the test itself, so there’s no result. Please open the market again.</p>
      </>
    )
  const cuts = [
    state.server_kills && plural(state.server_kills, 'server'),
    state.database_crashes && `the database ${times(state.database_crashes)}`,
  ].filter(Boolean)
  return (
    <>
      <h1>
        {!state.passed
          ? 'You found a mistake.'
          : cuts.length
            ? `${total} orders. Nobody paid twice.`
            : `${total} orders, and you were too kind.`}
      </h1>
      <p>
        {cuts.length
          ? `Visitors crashed ${cuts.join(' and ')}. `
          : 'Nothing was switched off. Open the market again and cut some power. '}
        {state.passed &&
          `The servers asked the bank again ${times(state.repeats)}, and no extra money moved. Our books match the bank to the kobo.`}
      </p>
      <a href="/how">See how it works</a>
      <details open={!state.passed}>
        <summary>See all {state.checks.length} checks</summary>
        <table>
          <thead>
            <tr>
              <th>Check</th>
              <th>Found</th>
              <th>Expected</th>
            </tr>
          </thead>
          <tbody>
            {state.checks.map((c) => (
              <tr key={c.name} className={c.got === c.want ? '' : 'wrong'}>
                <td>{c.name.charAt(0).toUpperCase() + c.name.slice(1)}</td>
                <td>{c.got.toLocaleString()}</td>
                <td>{c.want.toLocaleString()}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </details>
    </>
  )
}

const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? '' : 's'}`
const times = (n: number) => (n === 1 ? 'once' : `${n} times`)
