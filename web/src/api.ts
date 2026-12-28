/** The server understood us and said no. The message is safe to show. */
export class Refused extends Error {
  constructor(
    message: string,
    readonly status: number,
  ) {
    super(message)
  }
}

/** Links for visitors end in ?look. They show the demo shop, even to someone who has a shop. */
const looking = location.pathname === '/dashboard' && new URLSearchParams(location.search).has('look')

type Options = { method?: string; body?: object; key?: string }

/** Any other problem throws a plain Error: we don't know what happened. */
async function call<T>(path: string, { method = 'GET', body, key }: Options = {}): Promise<T> {
  const headers = new Headers()
  if (body) headers.set('Content-Type', 'application/json')
  if (key) headers.set('Idempotency-Key', key)
  if (looking) headers.set('Look-Around', 'yes')
  const response = await fetch(path, {
    method,
    headers,
    body: body && JSON.stringify(body),
    signal: AbortSignal.timeout(10_000),
  })
  if (response.status === 204) return undefined as T
  const data = await response.json()
  if (response.ok) return data
  if (response.status < 500) throw new Refused(data.error, response.status)
  throw new Error(data.error)
}

/** All amounts are in kobo. */
export type Kobo = number

// The payment page

export type State = 'open' | 'declined' | 'processing' | 'checking' | 'paid' | 'expired'

export type Checkout = {
  shop: string
  amount: Kobo
  description: string
  return_url: string
  state: State
  /** A visitor made up this shop */
  test_shop: boolean
  refunded: Kobo
  /** On its way back: the bank hasn't confirmed it yet */
  refunding: Kobo
}

export const getCheckout = (id: string) => call<Checkout>(`/public/checkouts/${id}`)
export const payCheckout = (id: string, cardNumber: string) =>
  call<Checkout>(`/public/checkouts/${id}/pay`, { method: 'POST', body: { card_number: cardNumber } })

// The dashboard

export type Status = 'pending' | 'unknown' | 'succeeded' | 'declined'

export type Summary = {
  shop: string
  waiting: Kobo
  taken: Kobo
  succeeded: number
  declined: number
  open: number
  /** A visitor to the demo shop, who can't change anything */
  read_only: boolean
  /** Visitors can open a shop of their own */
  can_open: boolean
  /** Only a test shop has these two. It gets deleted at expires_at. */
  opened_at?: string
  expires_at?: string
}

export type Payment = {
  id: string
  amount: Kobo
  status: Status
  card: string
  description: string
  created_at: string
  refunded: Kobo
  /** On its way back: the bank hasn't confirmed it yet */
  refunding: Kobo
}

export type Detail = Payment & {
  updated_at: string
  entries: { account: string; amount: Kobo }[]
  notifications: {
    id: string
    type: string
    delivered_at: string | null
    gave_up_at: string | null
    tries: number
    next_try_at: string | null
  }[]
  refunds: { id: string; amount: Kobo; status: Status; updated_at: string }[]
  /** The customer's payment page. Missing for payments made from code. */
  receipt_url?: string
}

export const signIn = (apiKey: string) => call<void>('/v1/session', { method: 'POST', body: { api_key: apiKey } })
export const signOut = () => call<void>('/v1/session', { method: 'DELETE' })
export const getSummary = () => call<Summary>('/v1/summary')
export const getDetail = (id: string) => call<Detail>(`/v1/payments/${id}/detail`)
export const listPayments = (status: Status | '', before = '') =>
  call<{ payments: Payment[]; more: boolean }>(`/v1/payments?${new URLSearchParams({ status, before })}`)

/** Send the same key again after a lost reply, and the money goes back only once. */
export const createRefund = (payment: string, amount: Kobo, key: string) =>
  call<{ id: string }>(`/v1/payments/${payment}/refunds`, { method: 'POST', body: { amount }, key })

export type NewLink = { amount: Kobo; description: string; return_url: string }

export type MadeLink = { id: string; url: string; expires_at: string }

/** Send the same key again after a lost reply, and you get the same link back. */
export const createLink = (link: NewLink, key: string) =>
  call<MadeLink>('/v1/checkouts', { method: 'POST', body: link, key })

// A visitor's own shop

export type NewShop = { name: string; api_key: string; expires_at: string }

export const openShop = (name: string) => call<NewShop>('/public/shops', { method: 'POST', body: { name } })
export const closeShop = () => call<void>('/v1/shop', { method: 'DELETE' })

// The home page: one payment, and the plug of the server that handles it

export type Stage = 'sending' | 'saved' | 'charged' | 'written' | 'failed'

export type PlugState = {
  stage: Stage
  /** The stage when the plug was pulled, or "" */
  pulled_at: Stage | ''
  /** The second server is running */
  spare: boolean
  /** The server that last set off for the bank, or 0 */
  taken_by: number
  asked: number
  charges: number
}

export const openPlug = () => call<{ id: string }>('/public/plug', { method: 'POST' })
export const getPlug = (id: string) => call<PlugState>(`/public/plug/${id}`)
export const pullPlug = (id: string) => call<PlugState>(`/public/plug/${id}/pull`, { method: 'POST' })

// The "crash it" page

export type CrashState = {
  run: number
  phase: 'idle' | 'starting' | 'running' | 'finished' | 'failed'
  /** One letter per order: . not saved yet, p pending, c charged but not in our books, u unknown, s succeeded, d declined */
  orders: string
  /** One digit per order: the server that last asked the bank about it, or 0 */
  asked_by: string
  /** Orders that the bank has charged more than once */
  twice: number
  bank_moved: Kobo
  books_say: Kobo
  servers: boolean[]
  database: boolean
  can_break: boolean
  server_kills: number
  database_crashes: number
  passed: boolean
  checks: { name: string; got: number; want: number }[]
  repeats: number
}

export type Target = 'server-1' | 'server-2' | 'server-3' | 'database'

export const getCrash = () => call<CrashState>('/public/crash')
export const startCrashRun = () => call<CrashState>('/public/crash/run', { method: 'POST' })
export const crash = (target: Target) => call<CrashState>(`/public/crash/${target}`, { method: 'POST' })

// The home page

/** What this site has switched on. */
export type Site = {
  demo: boolean
  crash: boolean
  /** How long a visitor's own shop lasts, or 0 when they can't open one */
  test_shop_days: number
}

export const getSite = () => call<Site>('/public/site')
export const openDemo = () => call<{ url: string }>('/public/demo', { method: 'POST' })
