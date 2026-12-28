import { useEffect, useRef, useState, type FormEvent } from 'react'
import { getSite, openShop, Refused, type NewShop, type Site } from './api'
import Copy from './Copy'
import './open.css'
import { ownShop, rememberShop } from './shop'
import Shopfront from './Shopfront'
import { moment, sentence, shortDay } from './text'
import Top from './Top'

export default function OpenPage() {
  const [site, setSite] = useState<Site>()
  const [name, setName] = useState('')
  const [shop, setShop] = useState<NewShop>()
  const [mine, setMine] = useState(ownShop)
  const [problem, setProblem] = useState('')
  const [sending, setSending] = useState(false)
  const heading = useRef<HTMLHeadingElement>(null)

  useEffect(() => {
    getSite()
      .then(setSite)
      .catch(() => {}) // only some links in the menu are missing
  }, [])

  // The form is gone once the shop is open, so take screen readers to the news.
  useEffect(() => {
    if (shop) heading.current?.focus()
  }, [shop])

  async function open(event: FormEvent) {
    event.preventDefault()
    setProblem('')
    setSending(true)
    try {
      const opened = await openShop(name)
      rememberShop({ name: opened.name, until: opened.expires_at })
      setShop(opened)
    } catch (error) {
      setProblem(error instanceof Refused ? sentence(error.message) : "We couldn't reach the server. Try again.")
    }
    setSending(false)
  }

  const days = site?.test_shop_days ?? 3
  const back = !shop && mine?.open ? mine : undefined
  const until = shop?.expires_at ?? back?.until

  return (
    <div className="open-page">
      <Top site={site} />
      <main>
        <div className="words">
          <h1 ref={heading} tabIndex={-1}>
            {shop ? `${shop.name} is open.` : back ? 'Your shop is still open.' : 'Open a test shop.'}
          </h1>
          <p>
            {shop
              ? 'This is your shop’s key. It lets you back in from another browser, and lets your code take payments. We only show it once, so copy it now.'
              : back
                ? `${back.name} is yours until ${moment(back.until)}. Then we delete it.`
                : 'Give it a name. You get a real dashboard and payment links you can send to a friend, and you see their money arrive. It’s all test money.'}
          </p>
        </div>

        <Shopfront
          name={shop?.name ?? back?.name ?? name.trim()}
          open={!!until}
          notice={until ? ['Open until', shortDay(until), 'then gone'] : ['Here for', `${days} days`, 'then gone']}
        />

        <div className="act">
          {shop ? (
            <>
              <Copy text={shop.api_key} label="Copy the key">
                <code>{shop.api_key}</code>
              </Copy>
              <a className="button" href="/dashboard">
                Go to your shop
              </a>
              <p className="small">
                This browser stays signed in. The shop is deleted on {moment(shop.expires_at)}.
              </p>
            </>
          ) : back ? (
            <>
              <a className="button" href="/dashboard">
                Go to {back.name}
              </a>
              <button className="plain" onClick={() => setMine(undefined)}>
                Open another shop
              </button>
            </>
          ) : (
            <form onSubmit={open}>
              <label htmlFor="name">What’s your shop called?</label>
              <input
                id="name"
                value={name}
                onChange={(event) => setName(event.target.value)}
                minLength={2}
                maxLength={40}
                autoComplete="off"
                placeholder="Tola’s Cakes"
                aria-describedby="rules"
                required
              />
              <div role="alert">{problem && <p className="problem">{problem}</p>}</div>
              <button className="button" disabled={sending}>
                {sending ? 'Opening' : 'Open the shop'}
              </button>
              <p className="small" id="rules">
                No email or password. We delete the shop after {days} days. Make the name up: real companies’ names are
                refused.
              </p>
            </form>
          )}
        </div>
      </main>
    </div>
  )
}
