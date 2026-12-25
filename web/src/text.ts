import type { Kobo } from './api'

const naira = new Intl.NumberFormat('en-NG', { style: 'currency', currency: 'NGN' })

export const money = (amount: Kobo) => naira.format(amount / 100)

/** The API's messages start with a small letter. */
export const sentence = (text: string) => `${text.charAt(0).toUpperCase()}${text.slice(1)}.`

const clock = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' })
export const when = (time: string) => clock.format(new Date(time))
