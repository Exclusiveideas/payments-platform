// The drawings on the home page.

export const Phone = () => (
  <svg viewBox="0 0 120 120" aria-hidden="true">
    <rect x="36" y="8" width="50" height="104" rx="9" fill="#17130a" />
    <rect x="41" y="17" width="40" height="84" rx="3" fill="#fffdf5" />
    <path
      d="M61 24c9 0 12 9 11 18-1 7-3 10-3 17 0 9 0 17-8 17s-9-8-8-17c0-7-3-10-3-17 0-9 3-18 11-18z"
      fill="#a4531e"
    />
    <path
      d="M61 32v8M51 53c1-8 6-11 10-13 4 2 9 5 9 13"
      stroke="#17130a"
      strokeWidth="4.5"
      strokeLinecap="round"
      fill="none"
    />
    <rect x="46" y="82" width="30" height="11" rx="5.5" fill="#1c46e8" />
  </svg>
)

export const Books = ({ saved, written }: { saved: boolean; written: boolean }) => (
  <svg viewBox="0 0 120 120" aria-hidden="true">
    <path d="M8 24q26-9 52 3v78q-26-12-52-3z" fill="#fffdf5" />
    <path d="M112 24q-26-9-52 3v78q26-12 52-3z" fill="#f3ead0" />
    <path d="M8 102q26-9 52 3 26-12 52-3v7q-26-9-52 3-26-12-52-3z" fill="#1c46e8" />
    <path
      d="M16 38q18-5 36 2M16 50q18-5 36 2M16 62q18-5 36 2M68 40q18-7 36-2M68 52q18-7 36-2"
      stroke="#17130a"
      strokeOpacity=".28"
      strokeWidth="2.5"
      fill="none"
    />
    {saved && <path d="M16 76q18-5 36 2" stroke="#17130a" strokeWidth="6" fill="none" />}
    {written && <path d="M70 76l10 10 20-25" stroke="#1c46e8" strokeWidth="8" fill="none" />}
  </svg>
)

export const Servers = ({ first, second }: { first: boolean; second: boolean }) => (
  <svg className="servers" viewBox="0 0 120 120" aria-hidden="true">
    <g className={second ? '' : 'off'}>
      <rect x="26" y="4" width="84" height="46" rx="5" fill="#5a5344" />
      <rect x="26" y="4" width="84" height="13" rx="5" fill="#756c58" />
      <circle className="lamp" cx="98" cy="35" r="5" />
      <path d="M36 28h40M36 36h40" stroke="#17130a" strokeWidth="4" />
    </g>
    <g className={first ? '' : 'off'}>
      <rect x="10" y="56" width="96" height="58" rx="5" fill="#17130a" />
      <rect x="10" y="56" width="96" height="14" rx="5" fill="#3d3524" />
      <circle className="lamp" cx="93" cy="94" r="6" />
      <path d="M22 84h46M22 94h46M22 104h46" stroke="#5a5344" strokeWidth="4" />
    </g>
  </svg>
)

export const Bank = () => (
  <svg viewBox="0 0 120 120" aria-hidden="true">
    <path d="M60 6l52 30H8z" fill="#d8261c" />
    <path d="M60 6l52 30H60z" fill="#a91a12" />
    <rect x="12" y="36" width="96" height="10" fill="#fffdf5" />
    <g fill="#fffdf5">
      <rect x="18" y="50" width="14" height="46" />
      <rect x="42" y="50" width="14" height="46" />
      <rect x="66" y="50" width="14" height="46" />
      <rect x="90" y="50" width="14" height="46" />
    </g>
    <g fill="#17130a" opacity=".22">
      <rect x="26" y="50" width="6" height="46" />
      <rect x="50" y="50" width="6" height="46" />
      <rect x="74" y="50" width="6" height="46" />
      <rect x="98" y="50" width="6" height="46" />
    </g>
    <rect x="6" y="96" width="108" height="14" fill="#fffdf5" />
  </svg>
)

export const Socket = () => (
  <svg viewBox="0 0 150 150" aria-hidden="true">
    <rect x="8" y="4" width="134" height="106" rx="14" fill="#fffdf5" />
    <path d="M8 96h134a14 14 0 0 1-14 14H22a14 14 0 0 1-14-14z" fill="#17130a" opacity=".13" />
    <g fill="#17130a">
      <rect x="69" y="18" width="12" height="20" rx="2" />
      <rect x="40" y="56" width="20" height="11" rx="2" />
      <rect x="90" y="56" width="20" height="11" rx="2" />
    </g>
    <g className="pin">
      <path d="M32 26q0-10 10-10h66q10 0 10 10v42q0 22-22 22H54q-22 0-22-22z" fill="#17130a" />
      <path d="M32 26q0-10 10-10h66q10 0 10 10v7H32z" fill="#4a412d" />
      <rect x="66" y="88" width="18" height="24" rx="4" fill="#17130a" />
      <path d="M52 50h46M52 60h46" stroke="#5a5344" strokeWidth="5" strokeLinecap="round" />
    </g>
  </svg>
)
