const paths = {
  flag: <path fill="currentColor" stroke="none" d="M2 2h2v20H2zm3 2C11-2 14 10 22 4v11c-8 6-11-6-17 0Z" />,
  layers: <path d="m1 7 11-5 11 5-11 5zM1 12l11 5 11-5M1 17l11 5 11-5" />,
  copy: <path d="M16 7V3H2v13h4M6 7h16v14H6z" />,
  panel: (
    <>
      <rect x="2" y="4" width="20" height="16" rx="1" />
      <path d="M12 4v16M5 7h.5M18 7h.5" />
    </>
  ),
  cross: (
    <>
      <circle cx="12" cy="12" r="8" />
      <circle cx="12" cy="12" r="1" />
      <path d="M12 1v5m0 12v5M1 12h5m12 0h5" />
    </>
  ),
  fit: <path d="M9 4H4v5m11-5h5v5M4 15v5h5m11-5v5h-5" />,
  plus: <path d="M3 12h18M12 3v18" />,
  minus: <path d="M3 12h18" />,
  close: <path d="m5 5 14 14m0-14L5 19" />,
  down: <path d="m4 8 8 8 8-8" />,
  next: <path d="m9 4 8 8-8 8" />,
  out: <path d="M6 18 18 6M7 6h11v11" />,
  rotate: <path d="M21 11a9 9 0 1 0-2 7M21 4v7h-7" />,
  flip: <path d="M12 2v3m0 6v2m0 6v3M8 5v14H2zm8 0v14h6z" />,
  boss: (
    <path
      stroke="none"
      fillRule="evenodd"
      fill="currentColor"
      d="M12 1C6 1 2 5 2 10c0 4.4 1.8 6.3 5 7.5L8 23h2v-4h1v4h2v-4h1v4h2l1-5.5c3.2-1.2 5-3.1 5-7.5 0-5-4-9-10-9ZM5 10q4 0 6 3.5Q5 17 5 10zm14 0q-4 0-6 3.5Q19 17 19 10zm-7 4-1.6 3.4h3.2Z"
    />
  ),
  chest: (
    <path fill="currentColor" stroke="none" d="M10 2h2l1 2 1-2h2l-2 4 8 13h2v2H0v-2h2L11 6zm2 9-4 8h8z" />
  ),
  exit: (
    <path
      fill="currentColor"
      stroke="none"
      d="M3 19V10a9 9 0 1 1 18 0v9h-4v-9a5 5 0 0 0-10 0v9zm-2 1h22v3H1z"
    />
  ),
  start: <path d="M2 12 12 3l10 9m-17-2v11h5v-7h4v7h5V10" />,
  event: <path d="m12 1 9 11-9 11-9-11zM12 7v5m0 4v.1" />,
  waypoint: (
    <>
      <ellipse cx="12" cy="12" rx="10" ry="7" />
      <path d="M12 7l-5 8h10z" />
    </>
  ),
  beacon: (
    <>
      <ellipse cx="12" cy="18" rx="10" ry="4" />
      <path d="m12 1-3 8 3 9 3-9z" />
    </>
  ),
}
export function Icon({ name, size = 22 }: { name: keyof typeof paths; size?: number }) {
  return (
    <svg
      aria-hidden="true"
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.55"
      strokeLinecap="round"
      strokeLinejoin="round"
    >
      {paths[name]}
    </svg>
  )
}
export function Rose() {
  return (
    <svg viewBox="-26 -26 52 52" className="rose" aria-hidden="true">
      {[0, 90, 180, 270].map((angle) => (
        <g
          key={angle}
          transform={'rotate(' + angle + ')'}
          fill="none"
          stroke="currentColor"
          strokeWidth="1.15"
        >
          <path d="M0-1 14-14 4 0" />
          <path fill="#0b1118" d="M0-25 4-4 0 0-4-4Z" />
          <path fill="currentColor" stroke="none" d="M0-25 0 0-4-4Z" />
        </g>
      ))}
    </svg>
  )
}
