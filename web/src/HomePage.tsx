import { useEffect, useState } from 'react'
import { getSite, openDemo, Refused, type Site } from './api'
import './home.css'
import { sentence } from './text'

export default function HomePage() {
  const [site, setSite] = useState<Site>()
  const [problem, setProblem] = useState('')
  const [opening, setOpening] = useState(false)

  useEffect(() => {
    getSite()
      .then(setSite)
      .catch(() => setProblem("We couldn't reach the server. Refresh the page to try again."))
  }, [])

  async function buy() {
    setProblem('')
    setOpening(true)
    try {
      location.assign((await openDemo()).url)
    } catch (error) {
      setProblem(error instanceof Refused ? sentence(error.message) : "We couldn't reach the server. Try again.")
      setOpening(false)
    }
  }

  return (
    <main className="home">
      <h1>A payment system you can crash</h1>
      <p>
        It charges every order once and keeps books that match the bank, even when its servers and database die halfway
        through a payment.
      </p>
      <div role="alert">{problem && <p className="problem">{problem}</p>}</div>
      <div className="ways">
        {site?.crash && (
          <a href="/crash">
            <strong>Crash it</strong>
            Send 300 orders, kill the servers while they work, then check the books.
          </a>
        )}
        {site?.demo && (
          <button onClick={buy} disabled={opening}>
            <strong>{opening ? 'Opening the shop' : 'Buy something'}</strong>
            Pay for a pair of sandals with a test card.
          </button>
        )}
      </div>
      <p className="small">
        Test mode. No real money moves, and real cards are refused. <a href="/dashboard">Shop owners sign in here</a>
      </p>
    </main>
  )
}
