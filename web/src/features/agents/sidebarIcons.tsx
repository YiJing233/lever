import { useId, type SVGProps } from "react";

export function EraserFillIcon(props: SVGProps<SVGSVGElement>) {
  return (
    <svg viewBox="0 0 24 24" fill="currentColor" aria-hidden="true" {...props}>
      <path d="M6.736 9.436 12.586 3.586a2.3 2.3 0 0 1 3.253 0l5.575 5.575a2.3 2.3 0 0 1 0 3.253l-5.85 5.85Z" />
      <path d="M4.836 11.336 2.586 13.586a2.3 2.3 0 0 0 0 3.253l3.67 3.67A2.2 2.2 0 0 0 7.81 21.15h4.868l.986-.986Z" />
      <rect x="14.6" y="19.15" width="7.4" height="2" rx="1" />
    </svg>
  );
}

export function MessageCircleFillIcon(props: SVGProps<SVGSVGElement>) {
  return (
    <svg viewBox="0 0 24 24" fill="currentColor" aria-hidden="true" {...props}>
      <g transform="translate(12 12) scale(0.93) translate(-12 -12)">
        <path d="M2.992 16.342a2 2 0 0 1 .094 1.167l-1.065 3.29a1 1 0 0 0 1.236 1.168l3.413-.998a2 2 0 0 1 1.099.092 10 10 0 1 0-4.777-4.719Z" />
      </g>
    </svg>
  );
}

export function TerminalFillIcon(props: SVGProps<SVGSVGElement>) {
  const maskId = useId();
  return (
    <svg viewBox="0 0 24 24" aria-hidden="true" {...props}>
      <defs>
        <mask id={maskId}>
          <rect width="24" height="24" fill="white" />
          <path
            d="m7.2 11.4 2.4-2.4-2.4-2.4"
            fill="none"
            stroke="black"
            strokeWidth="2.2"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
          <path
            d="M11.6 13.8h5"
            fill="none"
            stroke="black"
            strokeWidth="2.2"
            strokeLinecap="round"
          />
        </mask>
      </defs>
      <rect
        x="2.6"
        y="2.6"
        width="18.8"
        height="18.8"
        rx="3.2"
        fill="currentColor"
        mask={`url(#${maskId})`}
      />
    </svg>
  );
}
