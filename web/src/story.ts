import type { CrashState } from './api'

/**
 * Says in words what changed between two looks at a run, or nothing if it isn't
 * worth saying. urgent means it should replace what's on screen right away.
 */
export function story(before: CrashState, now: CrashState): { text: string; urgent: boolean } | undefined {
  if (now.phase !== 'running' || before.run !== now.run) return
  const order = (i: number) => `Order ${i + 1}`

  if (before.database && !now.database)
    return { text: 'The books are shut. Nothing can be written down, so everything waits.', urgent: true }

  for (const i of now.servers.keys()) {
    if (!before.servers[i] || now.servers[i]) continue
    const mine = [...now.orders].flatMap((o, n) => (now.asked_by[n] === String(i + 1) && 'puc'.includes(o) ? [n] : []))
    const charged = mine.findLast((n) => now.orders[n] === 'c')
    if (charged !== undefined)
      return { text: `${order(charged)} was charged, then server ${i + 1} died before writing it down.`, urgent: true }
    if (mine.length)
      return {
        text: `Server ${i + 1} died with ${mine.length} ${mine.length === 1 ? 'order' : 'orders'} on the road.`,
        urgent: true,
      }
    return { text: `Server ${i + 1} is dark. The others take its orders.`, urgent: true }
  }

  if (!before.database && now.database)
    return { text: 'The books are open again. The waiting orders get written down.', urgent: true }

  for (let i = 0; i < now.orders.length; i++) {
    if (before.orders[i] !== 'c' || before.asked_by[i] === now.asked_by[i]) continue
    return {
      text: `Server ${now.asked_by[i]} asks the bank about order ${i + 1} again. The bank knows it, so it takes nothing more.`,
      urgent: false,
    }
  }
}
