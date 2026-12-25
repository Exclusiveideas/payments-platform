import '@fontsource-variable/inter'
import '@fontsource-variable/space-grotesk'
import { lazy, StrictMode, Suspense } from 'react'
import { createRoot } from 'react-dom/client'
import './style.css'

// Each page is its own download, so shoppers don't wait for dashboard code.
const CheckoutPage = lazy(() => import('./CheckoutPage'))
const Dashboard = lazy(() => import('./Dashboard'))

const checkoutId = location.pathname.match(/^\/pay\/([\w-]+)$/)?.[1]

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <Suspense>{location.pathname === '/dashboard' ? <Dashboard /> : <CheckoutPage id={checkoutId ?? ''} />}</Suspense>
  </StrictMode>,
)
