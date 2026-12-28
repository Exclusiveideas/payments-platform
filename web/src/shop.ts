// The visitor's own test shop, as this browser remembers it. This is only for
// showing the right words. The session cookie is what lets them in.

export type OwnShop = { name: string; until: string }

const key = 'test-shop'

export function rememberShop(shop: OwnShop) {
  try {
    localStorage.setItem(key, JSON.stringify(shop))
  } catch {
    // Private windows can refuse. Then we just don't remember.
  }
}

export function ownShop(): (OwnShop & { open: boolean }) | undefined {
  try {
    const shop: OwnShop = JSON.parse(localStorage.getItem(key) ?? 'null')
    if (shop) return { ...shop, open: Date.parse(shop.until) > Date.now() }
  } catch {
    // Nothing we can read is the same as nothing there.
  }
}
