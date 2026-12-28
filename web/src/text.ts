import type { Kobo } from './api'

const naira = new Intl.NumberFormat('en-NG', { style: 'currency', currency: 'NGN' })

export const money = (amount: Kobo) => naira.format(amount / 100)

/** The API's messages start with a small letter. */
export const sentence = (text: string) => `${text.charAt(0).toUpperCase()}${text.slice(1)}.`

const clock = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' })

const long = new Intl.DateTimeFormat(undefined, {
  weekday: 'long',
  day: 'numeric',
  month: 'long',
  hour: 'numeric',
  minute: '2-digit',
})
/** "Thursday, December 31 at 4:20 PM" */
export const moment = (time: string) => long.format(new Date(time))

const short = new Intl.DateTimeFormat(undefined, { day: 'numeric', month: 'short' })
/** "Dec 31" */
export const shortDay = (time: string) => short.format(new Date(time))

/** "2 days 4 hours", "5 hours" or "12 minutes" */
export function timeLeft(until: string) {
  const some = (n: number, what: string) => `${n} ${what}${n === 1 ? '' : 's'}`
  const minutes = Math.max(1, Math.floor((Date.parse(until) - Date.now()) / 60_000))
  const hours = Math.floor(minutes / 60)
  if (hours < 1) return some(minutes, 'minute')
  if (hours < 24) return some(hours, 'hour')
  return some(Math.floor(hours / 24), 'day') + (hours % 24 ? ` ${some(hours % 24, 'hour')}` : '')
}

export const when = (time: string) => clock.format(new Date(time))
