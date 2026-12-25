export type State = 'open' | 'declined' | 'processing' | 'checking' | 'paid' | 'expired'

export type Checkout = {
  shop: string
  amount: number // in kobo
  description: string
  return_url: string
  state: State
}

/** The server understood us and said no. The message is safe to show. */
export class Refused extends Error {
  constructor(
    message: string,
    readonly status: number,
  ) {
    super(message)
  }
}

/** Anything else that goes wrong throws a plain Error: we don't know what happened. */
async function call(path: string, body?: object): Promise<Checkout> {
  const response = await fetch(`/public/checkouts/${path}`, {
    method: body ? 'POST' : 'GET',
    headers: body ? { 'Content-Type': 'application/json' } : undefined,
    body: body && JSON.stringify(body),
    signal: AbortSignal.timeout(10_000),
  })
  const data = await response.json()
  if (response.ok) return data
  if (response.status < 500) throw new Refused(data.error, response.status)
  throw new Error(data.error)
}

export const getCheckout = (id: string) => call(id)
export const payCheckout = (id: string, cardNumber: string) => call(`${id}/pay`, { card_number: cardNumber })
