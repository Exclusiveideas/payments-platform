import { useEffect, useState } from 'react'
import { crash, getCrash, Refused, startCrashRun, type CrashState, type Target } from './api'
import './crash.css'
import { money, sentence } from './text'

const total = 300

const targets: { id: Target; name: string }[] = [
  { id: 'server-1', name: 'Server 1' },
  { id: 'server-2', name: 'Server 2' },
  { id: 'server-3', name: 'Server 3' },
  { id: 'database', name: 'Database' },
]

const kinds = [
  { letter: '.', name: 'Not sent yet' },
  { letter: 'p', name: 'Being charged' },
  { letter: 'u', name: 'Asking the bank again' },
  { letter: 's', name: 'Paid' },
  { letter: 'd', name: 'Declined' },
]

export default function CrashPage() {
  const [state, setState] = useState<CrashState>()
  const [offline, setOffline] = useState(false)
  const [problem, setProblem] = useState('')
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
      timer = setTimeout(refresh, busy ? 300 : 2000)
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

  const orders = (state?.orders ?? '').padEnd(total, '.')
  const isUp = (index: number) => (index < 3 ? state?.servers[index] : state?.database)

  return (
    <div className="crash">
      <header>
        <h1>Try to break this payment system</h1>
        <p>
          Three servers and a database will take {total} test orders. Crash any of them while they work. Every customer
          should still be charged exactly once.
        </p>
        <button className="start" disabled={!state || busy} onClick={() => act(startCrashRun)}>
          {state?.phase === 'starting'
            ? 'Starting the servers'
            : state?.phase === 'running'
              ? 'Orders are coming in'
              : state?.run
                ? `Send ${total} new orders`
                : `Send ${total} orders`}
        </button>
      </header>
      <main>
        <div role="alert">
          {(problem || offline) && <p className="problem">{problem || 'Connection lost. We keep trying.'}</p>}
        </div>
        {state && <Result state={state} />}

        <section aria-labelledby="targets">
          <h2 id="targets">Crash something</h2>
          <div className="targets">
            {targets.map(({ id, name }, index) => {
              const up = state?.phase === 'running' && isUp(index)
              const down = state?.phase === 'running' && !up
              return (
                <button
                  key={id}
                  className={down ? 'down' : up ? 'up' : ''}
                  disabled={!up || !state.can_break}
                  onClick={() => act(() => crash(id))}
                >
                  <strong>{name}</strong>
                  <span>
                    {down ? 'Down, restarting' : up ? (state.can_break ? 'Running. Crash it' : 'Running') : 'Off'}
                  </span>
                </button>
              )
            })}
          </div>
          <p className="note">
            These are real programs, stopped without warning. They're a separate copy, so nothing else on this site is
            affected.{' '}
            {state?.phase === 'running' && !state.can_break && 'Crashing is over for this run, so it can finish.'}
          </p>
        </section>

        <section aria-labelledby="orders">
          <h2 id="orders">{total} orders</h2>
          <div className="grid" aria-hidden="true">
            {[...orders].map((letter, order) => (
              <i key={order} className={`is-${letter === '.' ? 'none' : letter}`} />
            ))}
          </div>
          <ul className="legend">
            {kinds.map(({ letter, name }) => (
              <li key={letter}>
                <i className={`is-${letter === '.' ? 'none' : letter}`} aria-hidden="true" />
                {name} <b>{[...orders].filter((o) => o === letter).length}</b>
              </li>
            ))}
          </ul>
          <p className="note">One order in ten uses a test card that is always declined.</p>
        </section>

        <section aria-labelledby="money">
          <h2 id="money">Where the money is</h2>
          <dl className="money">
            <div>
              <dt>The bank has moved</dt>
              <dd>{money(state?.bank_moved ?? 0)}</dd>
            </div>
            <div>
              <dt>Our books say</dt>
              <dd>{money(state?.books_say ?? 0)}</dd>
            </div>
            <div>
              <dt>Difference</dt>
              <dd>{money((state?.bank_moved ?? 0) - (state?.books_say ?? 0))}</dd>
            </div>
          </dl>
          <p className="note">
            A difference means the bank has charged someone and we haven't written it down yet. That's the worst moment
            to crash. When it happens, another server asks the bank again with the same key, and the bank repeats its
            answer without charging again.
          </p>
        </section>
      </main>
    </div>
  )
}

function Result({ state }: { state: CrashState }) {
  if (state.phase === 'failed')
    return (
      <section className="result bad" role="status">
        <h2>This run didn't finish</h2>
        <p>Something went wrong with the test itself, so there's no result. Please start another one.</p>
      </section>
    )
  if (state.phase !== 'finished') return null

  const crashes = state.server_kills + state.database_crashes
  return (
    <section className={state.passed ? 'result' : 'result bad'} role="status">
      <h2>{state.passed ? 'Nobody was charged twice' : 'You found a mistake'}</h2>
      <p>
        {crashes === 0
          ? 'Nothing was crashed this time. Start again and crash something.'
          : `${count(state.server_kills, 'server crash', 'server crashes')} and ${count(state.database_crashes, 'database crash', 'database crashes')}. `}
        {crashes > 0 &&
          state.passed &&
          `Every order was handled exactly once, and our books match the bank. We asked the bank again ${count(state.repeats, 'time', 'times')}, and it moved no extra money.`}
      </p>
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
    </section>
  )
}

const count = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`
