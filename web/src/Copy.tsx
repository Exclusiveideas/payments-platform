import { useState } from 'react'

/** Shows some text with a button to copy it. */
export default function Copy({ text, label, children }: { text: string; label: string; children: React.ReactNode }) {
  const [state, setState] = useState<'copied' | 'refused'>()
  async function copy() {
    try {
      await navigator.clipboard.writeText(text)
      setState('copied')
    } catch {
      setState('refused')
    }
  }
  return (
    <div className="copy">
      {children}
      <button type="button" onClick={copy}>
        {state === 'copied' ? 'Copied' : label}
      </button>
      <span role="status">
        {state === 'refused' && "Your browser didn't let us copy it. Select the text and copy it yourself."}
      </span>
    </div>
  )
}
