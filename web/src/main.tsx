import '@fontsource-variable/archivo'
import '@fontsource-variable/spline-sans-mono'
import { lazy, StrictMode, Suspense } from 'react'
import { createRoot } from 'react-dom/client'
import './style.css'

// Each page is its own download, so shoppers don't wait for dashboard code.
const CheckoutPage = lazy(() => import('./CheckoutPage'))
const Dashboard = lazy(() => import('./Dashboard'))
const HomePage = lazy(() => import('./HomePage'))
const HowPage = lazy(() => import('./HowPage'))
const OpenPage = lazy(() => import('./OpenPage'))
const MarketPage = lazy(() => import('./MarketPage'))

const checkoutId = location.pathname.match(/^\/pay\/([\w-]+)$/)?.[1]

function page() {
  if (location.pathname === '/') return <HomePage />
  if (location.pathname === '/how') return <HowPage />
  if (location.pathname === '/open') return <OpenPage />
  if (location.pathname === '/dashboard') return <Dashboard />
  if (location.pathname === '/crash') return <MarketPage />
  return <CheckoutPage id={checkoutId ?? ''} />
}

const titles: Record<string, string> = {
  '/': 'Pull the plug on a payment',
  '/crash': 'Black out the market',
  '/how': 'How a payment survives a crash',
  '/open': 'Open a test shop',
  '/dashboard': 'Dashboard',
}
document.title = titles[location.pathname] ?? 'Checkout'

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <Suspense>{page()}</Suspense>
  </StrictMode>,
)
