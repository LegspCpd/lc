import type { SVGProps } from "react";

type P = SVGProps<SVGSVGElement> & { size?: number };

function Svg({ size = 18, children, ...rest }: P) {
  return (
    <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor"
      strokeWidth="1.7" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true" {...rest}>
      {children}
    </svg>
  );
}

export function LogoMark({ size = 34 }: { size?: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 40 40" fill="none" aria-hidden="true">
      <rect x="1" y="1" width="38" height="38" rx="11" fill="url(#lg)" stroke="rgba(160,244,207,.28)" />
      <path d="M11 10v20h8" stroke="#07130f" strokeWidth="4.2" strokeLinecap="round" strokeLinejoin="round" />
      <path d="M25.5 16.5a6.4 6.4 0 1 0 0 7" stroke="#07130f" strokeWidth="3.4" strokeLinecap="round" />
      <circle cx="29.3" cy="20" r="2.1" fill="#07130f" />
      <defs>
        <linearGradient id="lg" x1="4" y1="2" x2="35" y2="38" gradientUnits="userSpaceOnUse">
          <stop stopColor="#B9FFE0" /><stop offset="1" stopColor="#45D6B0" />
        </linearGradient>
      </defs>
    </svg>
  );
}

export const IconOverview = (p: P) => <Svg {...p}><rect x="3" y="3" width="7.5" height="7.5" rx="1.7" /><rect x="13.5" y="3" width="7.5" height="7.5" rx="1.7" /><rect x="3" y="13.5" width="7.5" height="7.5" rx="1.7" /><rect x="13.5" y="13.5" width="7.5" height="7.5" rx="1.7" /></Svg>;
export const IconUsers = (p: P) => <Svg {...p}><circle cx="9" cy="8" r="3.3" /><path d="M2.8 20v-1.4A4.6 4.6 0 0 1 7.4 14h3.2a4.6 4.6 0 0 1 4.6 4.6V20" /><path d="M16 5.1a3.2 3.2 0 0 1 0 6.1M18.2 14.4a4.2 4.2 0 0 1 3 4V20" /></Svg>;
export const IconBook = (p: P) => <Svg {...p}><path d="M4 4.8A1.8 1.8 0 0 1 5.8 3H11v17H5.8A1.8 1.8 0 0 0 4 21.8z" /><path d="M20 4.8A1.8 1.8 0 0 0 18.2 3H13v17h5.2a1.8 1.8 0 0 1 1.8 1.8z" /></Svg>;
export const IconLogout = (p: P) => <Svg {...p}><path d="M9 4H5.5A1.5 1.5 0 0 0 4 5.5v13A1.5 1.5 0 0 0 5.5 20H9" /><path d="M15 16.5 19.5 12 15 7.5M19.5 12H9" /></Svg>;
export const IconPlus = (p: P) => <Svg {...p}><path d="M12 5v14M5 12h14" /></Svg>;
export const IconSearch = (p: P) => <Svg {...p}><circle cx="10.8" cy="10.8" r="6.8" /><path d="m16 16 4.4 4.4" /></Svg>;
export const IconRefresh = (p: P) => <Svg {...p}><path d="M20 7v5h-5M4 17v-5h5" /><path d="M6.1 8.2A7 7 0 0 1 19 10M17.9 15.8A7 7 0 0 1 5 14" /></Svg>;
export const IconDownload = (p: P) => <Svg {...p}><path d="M12 3v12M7.5 10.5 12 15l4.5-4.5M4 20h16" /></Svg>;
export const IconUpload = (p: P) => <Svg {...p}><path d="M12 16V4M7.5 8.5 12 4l4.5 4.5M4 20h16" /></Svg>;
export const IconKey = (p: P) => <Svg {...p}><circle cx="8" cy="15.5" r="4" /><path d="m11 12.5 8.5-8.5M16 7.5l3 3M13.5 10l2.2 2.2" /></Svg>;
export const IconTrash = (p: P) => <Svg {...p}><path d="M4 7h16M9.5 7V4.5h5V7M6.5 7l.8 12a1.8 1.8 0 0 0 1.8 1.7h5.8a1.8 1.8 0 0 0 1.8-1.7l.8-12" /></Svg>;
export const IconCopy = (p: P) => <Svg {...p}><rect x="8.5" y="8.5" width="11.5" height="11.5" rx="2" /><path d="M15.5 8.5v-2A2 2 0 0 0 13.5 4.5h-7a2 2 0 0 0-2 2v9a2 2 0 0 0 2 2h2" /></Svg>;
export const IconCheck = (p: P) => <Svg {...p}><path d="m4.5 12.5 5 5 10-11" /></Svg>;
export const IconX = (p: P) => <Svg {...p}><path d="m6 6 12 12M18 6 6 18" /></Svg>;
export const IconShield = (p: P) => <Svg {...p}><path d="M12 2.8 20 6v5.7c0 4.8-3.2 8-8 9.5-4.8-1.5-8-4.7-8-9.5V6z" /><path d="m8.5 12 2.4 2.4 4.6-5" /></Svg>;
export const IconLock = (p: P) => <Svg {...p}><rect x="4.5" y="10.5" width="15" height="10.5" rx="2.2" /><path d="M8 10.5V7.8a4 4 0 0 1 8 0v2.7M12 14.8v2.4" /></Svg>;
export const IconEye = (p: P) => <Svg {...p}><path d="M2.5 12S6 5.8 12 5.8 21.5 12 21.5 12 18 18.2 12 18.2 2.5 12 2.5 12Z" /><circle cx="12" cy="12" r="3" /></Svg>;
export const IconEyeOff = (p: P) => <Svg {...p}><path d="M3 3l18 18M10.2 6.1A9.7 9.7 0 0 1 12 5.8c6 0 9.5 6.2 9.5 6.2a16.4 16.4 0 0 1-3.2 4.2M6.2 7.6A16.8 16.8 0 0 0 2.5 12S6 18.2 12 18.2a9.4 9.4 0 0 0 3.7-.75" /><path d="M9.8 9.8a3 3 0 0 0 4.3 4.3" /></Svg>;
export const IconArrow = (p: P) => <Svg {...p}><path d="M4 12h15.5M14 6.5 19.5 12 14 17.5" /></Svg>;
export const IconGlobe = (p: P) => <Svg {...p}><circle cx="12" cy="12" r="9" /><path d="M3 12h18M12 3c2.6 2.6 4 5.6 4 9s-1.4 6.4-4 9c-2.6-2.6-4-5.6-4-9s1.4-6.4 4-9Z" /></Svg>;
export const IconPulse = (p: P) => <Svg {...p}><path d="M2.5 12h4l2.2-6.5 4.3 13 2.6-6.5h5.9" /></Svg>;
export const IconServer = (p: P) => <Svg {...p}><rect x="3" y="4" width="18" height="6.5" rx="2" /><rect x="3" y="13.5" width="18" height="6.5" rx="2" /><path d="M7 7.25h.01M7 16.75h.01M11 7.25h5M11 16.75h5" /></Svg>;
export const IconChevron = (p: P) => <Svg {...p}><path d="m9 5 7 7-7 7" /></Svg>;
export const IconBell = (p: P) => <Svg {...p}><path d="M6 9a6 6 0 0 1 12 0c0 5 2 6 2 6H4s2-1 2-6" /><path d="M10 20a2.2 2.2 0 0 0 4 0" /></Svg>;
export const IconTune = (p: P) => <Svg {...p}><path d="M4 7h9M17 7h3M4 17h3M11 17h9" /><circle cx="15" cy="7" r="2" /><circle cx="9" cy="17" r="2" /></Svg>;
export const IconHistory = (p: P) => <Svg {...p}><path d="M3.5 12a8.5 8.5 0 1 0 2.5-6M3 3.5v4h4" /><path d="M12 7.5V12l3 2" /></Svg>;
