import '@fontsource-variable/inter'
import '@fontsource-variable/space-grotesk'
import { lazy, StrictMode, Suspense } from 'react'
import { createRoot } from 'react-dom/client'
import './style.css'

// Each page is its own download, so shoppers don't wait for dashboard code.
const CheckoutPage = lazy(() => import('./CheckoutPage'))
const Dashboard = lazy(() => import('./Dashboard'))
const CrashPage = lazy(() => import('./CrashPage'))

const HomePage = lazy(() => import('./HomePage'))

const checkoutId = location.pathname.match(/^\/pay\/([\w-]+)$/)?.[1]

function page() {
  if (location.pathname === '/') return <HomePage />
  if (location.pathname === '/dashboard') return <Dashboard />
  if (location.pathname === '/crash') return <CrashPage />
  return <CheckoutPage id={checkoutId ?? ''} />
}

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <Suspense>{page()}</Suspense>
  </StrictMode>,
)
