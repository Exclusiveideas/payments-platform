import { useState } from 'react'
import { openDemo, Refused, type Site } from './api'
import { ownShop } from './shop'
import { sentence } from './text'
import './top.css'

/** The top of the pages that visitors walk between. */
export default function Top({ site }: { site?: Site }) {
  const [problem, setProblem] = useState('')

  async function checkout() {
    try {
      location.assign((await openDemo()).url)
    } catch (error) {
      setProblem(error instanceof Refused ? sentence(error.message) : "We couldn't reach the server. Try again.")
    }
  }

  const here = (path: string) => (location.pathname === path ? 'page' : undefined)
  return (
    <header className="top">
      <a href="https://muftau.dev">Muftau Jimoh</a>
      <nav aria-label="This project">
        <a href="/" aria-current={here('/')}>
          Pull the plug
        </a>
        {site?.crash && <a href="/crash">The market</a>}
        {site?.test_shop_days ? (
          ownShop()?.open ? (
            <a href="/dashboard">Your shop</a>
          ) : (
            <a href="/open" aria-current={here('/open')}>
              Open a shop
            </a>
          )
        ) : (
          site?.demo && <button onClick={checkout}>Checkout</button>
        )}
        <a href="/dashboard?look">{site?.test_shop_days ? 'Demo shop' : 'Dashboard'}</a>
        <a href="/how" aria-current={here('/how')}>
          How it works
        </a>
      </nav>
      <div role="alert">{problem && <p>{problem}</p>}</div>
    </header>
  )
}
