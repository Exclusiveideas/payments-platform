import '@fontsource-variable/inter'
import '@fontsource-variable/space-grotesk'
import { createRoot } from 'react-dom/client'
import { CheckoutPage } from './CheckoutPage'
import './style.css'

const id = location.pathname.match(/^\/pay\/([\w-]+)$/)?.[1]
createRoot(document.getElementById('root')!).render(<CheckoutPage id={id ?? ''} />)
