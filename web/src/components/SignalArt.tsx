import { useId } from "react";

// Decorative identity used for onboarding. No simulated metrics or runtime state.
export function SignalArt() {
  const pattern = useId();
  return <svg className="signal-art" viewBox="0 0 360 216" aria-hidden="true" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" strokeLinejoin="round">
    <defs>
      <pattern id={pattern} width="14" height="14" patternUnits="userSpaceOnUse">
        <circle cx="7" cy="7" r="1.2" stroke="none" fill="currentColor" opacity=".15" />
      </pattern>
    </defs>
    <rect width="360" height="216" fill={`url(#${pattern})`} stroke="none" />
    <g opacity=".45">
      <ellipse cx="180" cy="115" rx="158" ry="60" transform="rotate(-18 180 115)" strokeDasharray="3 7" />
      <circle cx="180" cy="110" r="94" strokeWidth=".8" />
      <path d="M180 8v15m0 172v15M81 110h12m174 0h12M50 171h10m-5-5v10m248-75h12m-6-6v12" />
      <circle cx="262" cy="44" r="3" />
      <circle cx="103" cy="166" r="3" />
    </g>
    <path d="M62 59h31q10 0 10 10v23q0 10 10 10h25m101 15h21q10 0 10 10v24q0 10 10 10h24M182 63V42q0-10 10-10h22" />
    <g fill="var(--art-paper)">
      <rect x="28" y="36" width="48" height="44" rx="9" />
      <path d="M29 48h46" />
      <path d="M37 42h1m5 0h1m-3 15 5 5-5 5m10 0h10" strokeWidth="2.4" />
      <rect x="286" y="142" width="48" height="43" rx="9" />
      <path d="M298 155h15m-15 8h23m-23 8h12" />
      <circle cx="111" cy="102" r="4" />
      <circle cx="270" cy="135" r="4" />
      <circle cx="220" cy="32" r="6" fill="#ff783e" />
    </g>
    <path d="M130 140q-8-10-6-32l5-45q1-9 10-4l23 15q18-4 36 0l23-15q9-5 10 4l5 45q4 30-18 43t-58 8q-20-3-30-19Z"
      fill="#fa6932" strokeWidth="2.5" />
    <path d="M135 145q17 12 45 12t45-12" stroke="#ffab7a" strokeWidth="3" />
    <g stroke="white" strokeWidth="8">
      <path d="m155 99 13 13-13 13m30 0h21" />
    </g>
    <g fill="currentColor">
      <circle cx="142" cy="76" r="2.5" /><circle cx="218" cy="76" r="2.5" />
    </g>
    <g strokeWidth="2.6">
      <path d="m111 118 7 2m-8 11 8-3m132-10-7 2m8 11-8-3M219 184l5 7m6-17 8 4M126 36l4 8m-19 1 9 5" />
    </g>
  </svg>;
}
