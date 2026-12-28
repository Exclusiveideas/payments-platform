/** Splits a long name in two, at the space nearest to the middle. */
function signLines(name: string) {
  const spaces = [...name.matchAll(/ /g)].map((space) => space.index)
  if (name.length <= 20 || !spaces.length) return [name]
  const middle = spaces.reduce((a, b) => (Math.abs(b - name.length / 2) < Math.abs(a - name.length / 2) ? b : a))
  return [name.slice(0, middle), name.slice(middle + 1)]
}

type Props = {
  name: string
  open: boolean
  /** What the paper on the wall says, one line each */
  notice: string[]
}

/** The visitor's shop. Its sign shows the name while they type it. */
export default function Shopfront({ name, open, notice }: Props) {
  const lines = signLines(name || 'Your shop’s name')
  // Long names get smaller letters, so that they always fit on the sign.
  const size = Math.min(lines.length > 1 ? 29 : 38, 590 / Math.max(...lines.map((line) => line.length)))
  return (
    <svg className={open ? 'front open' : 'front'} viewBox="0 0 440 400" aria-hidden="true">
      <defs>
        <clipPath id="way-in">
          <rect x="34" y="166" width="260" height="212" />
        </clipPath>
      </defs>

      <rect x="14" y="62" width="412" height="338" fill="#fffdf5" />
      <rect x="14" y="378" width="412" height="22" fill="#d9cfb4" />
      <rect x="4" y="50" width="432" height="16" fill="#d9cfb4" />

      <rect x="24" y="4" width="392" height="72" rx="6" fill="#17130a" />
      {lines.map((line, i) => (
        <text
          key={i}
          className={name ? 'sign' : 'sign empty'}
          x="220"
          y={41 + (i - (lines.length - 1) / 2) * 31}
          fontSize={size}
        >
          {line}
        </text>
      ))}

      {/* Inside: shelves, things to sell, a counter and a card machine */}
      <g clipPath="url(#way-in)">
        <rect x="34" y="166" width="260" height="212" fill="#4a3514" />
        <rect className="light" x="34" y="166" width="260" height="212" fill="#ffc51f" />
        <path d="M50 226h228M50 278h228" stroke="#17130a" strokeWidth="6" />
        <g>
          <rect x="62" y="195" width="34" height="28" rx="2" fill="#1c46e8" />
          <rect x="100" y="203" width="24" height="20" rx="2" fill="#fffdf5" />
          <path d="M150 223v-14q0-12 12-12t12 12v14z" fill="#d8261c" />
          <path d="M182 223v-10q0-9 9-9t9 9v10z" fill="#a4531e" />
          <rect x="216" y="191" width="20" height="32" rx="2" fill="#d8261c" />
          <rect x="240" y="199" width="24" height="24" rx="2" fill="#1c46e8" />
          <circle cx="76" cy="264" r="11" fill="#d8261c" />
          <circle cx="98" cy="264" r="11" fill="#a4531e" />
          <circle cx="120" cy="264" r="11" fill="#d8261c" />
          <rect x="146" y="250" width="46" height="25" rx="2" fill="#fffdf5" />
          <rect x="146" y="258" width="46" height="6" fill="#1c46e8" />
          <path d="M200 275l5-22h28l5 22z" fill="#a4531e" />
        </g>
        <rect x="34" y="318" width="260" height="60" fill="#a4531e" />
        <rect x="34" y="310" width="260" height="12" fill="#17130a" />
        <g>
          <rect x="248" y="272" width="32" height="42" rx="5" fill="#17130a" />
          <rect x="253" y="278" width="22" height="13" rx="2" fill="#fffdf5" />
          <path d="M255 298h18M255 305h18" stroke="#8d8471" strokeWidth="3" strokeDasharray="4 3" />
        </g>

        <g className="shutter">
          <rect x="34" y="166" width="260" height="212" fill="#c3b795" />
          <path
            d="M34 184h260M34 202h260M34 220h260M34 238h260M34 256h260M34 274h260M34 292h260M34 310h260M34 328h260M34 346h260"
            stroke="#9d9170"
            strokeWidth="3"
          />
          <rect x="34" y="362" width="260" height="16" fill="#6d634a" />
          <rect x="146" y="366" width="36" height="7" rx="3.5" fill="#17130a" />
        </g>
      </g>

      {/* The awning, seven stripes wide */}
      <g>
        {[0, 1, 2, 3, 4, 5, 6].map((i) => (
          <path
            key={i}
            d={`M${20 + i * 57.2} 92h57.2v60a28.6 22 0 0 1-57.2 0z`}
            fill={i % 2 ? '#fffdf5' : '#d8261c'}
            stroke="#17130a"
            strokeOpacity=".12"
          />
        ))}
        <rect x="20" y="84" width="400.4" height="12" fill="#a91a12" />
      </g>

      {/* The paper on the wall */}
      <g className="notice">
        <rect x="310" y="206" width="102" height="116" fill="#ffc51f" />
        <rect x="343" y="199" width="36" height="14" fill="#17130a" opacity=".2" />
        {notice.map((line, i) => (
          <text key={line} x="361" y={238 + i * 24} className={i === 1 ? 'big' : ''}>
            {line}
          </text>
        ))}
      </g>
    </svg>
  )
}
