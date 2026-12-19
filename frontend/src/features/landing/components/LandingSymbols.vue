<template>
  <svg
    xmlns="http://www.w3.org/2000/svg"
    width="0"
    height="0"
    aria-hidden="true"
    style="position: absolute; overflow: hidden"
  >
    <defs>
      <symbol id="i-arrow" viewBox="0 0 24 24">
        <path d="M5 12h14m-5-5 5 5-5 5" />
      </symbol>
      <symbol id="i-arrow-up" viewBox="0 0 24 24">
        <path d="M6 18 18 6M6 6h12v12" />
      </symbol>
      <symbol id="i-check" viewBox="0 0 24 24">
        <path d="m5 12 4 4L19 6" />
      </symbol>
      <symbol id="i-devices" viewBox="0 0 24 24">
        <rect x="3" y="4" width="14" height="11" rx="2" />
        <path d="M7 20h7M10 15v5" />
        <rect x="16" y="10" width="5" height="10" rx="1.3" />
      </symbol>
      <symbol id="i-smartphone" viewBox="0 0 24 24">
        <rect x="6" y="2.5" width="12" height="19" rx="2.2" />
        <path d="M10 5h4m-2 13.3v.1" />
      </symbol>
      <symbol id="i-laptop" viewBox="0 0 24 24">
        <rect x="4" y="4" width="16" height="12" rx="1.8" />
        <path d="m2 20 1.4-3.3h17.2L22 20H2Z" />
      </symbol>
      <symbol id="i-tablet" viewBox="0 0 24 24">
        <rect x="4.5" y="2.5" width="15" height="19" rx="2" />
        <path d="M10 5h4m-2 13.3v.1" />
      </symbol>
      <symbol id="i-monitor" viewBox="0 0 24 24">
        <rect x="3" y="3" width="18" height="13" rx="2" />
        <path d="M8 21h8m-4-5v5" />
      </symbol>
      <symbol id="i-terminal" viewBox="0 0 24 24">
        <rect x="3" y="4" width="18" height="16" rx="2" />
        <path d="m7 9 3 3-3 3m6 0h4" />
      </symbol>
      <symbol id="i-wifi" viewBox="0 0 24 24">
        <path
          d="M2 8.5a15 15 0 0 1 20 0M5.5 12a10 10 0 0 1 13 0M9 15.5a5 5 0 0 1 6 0M12 19h.01"
        />
      </symbol>
      <symbol id="i-shield" viewBox="0 0 24 24">
        <path d="M12 3 20 6v5c0 5.1-3.3 8.5-8 10-4.7-1.5-8-4.9-8-10V6l8-3Z" />
        <path d="m9 12 2 2 4-4" />
      </symbol>
      <symbol id="i-book" viewBox="0 0 24 24">
        <path
          d="M12 7v14m0-14C9.9 4.5 6.8 3.8 3 4.5v14c3.8-.7 6.9 0 9 2.5m0-14c2.1-2.5 5.2-3.2 9-2.5v14c-3.8-.7-6.9 0-9 2.5"
        />
      </symbol>
      <symbol id="i-link" viewBox="0 0 24 24">
        <path
          d="m10 13 4-4m-6 6-1 1a4.24 4.24 0 0 1-6-6l4-4a4.24 4.24 0 0 1 6 0m2 0 1-1a4.24 4.24 0 0 1 6 6l-4 4a4.24 4.24 0 0 1-6 0"
          transform="translate(1 2) scale(.95)"
        />
      </symbol>
      <symbol id="i-route" viewBox="0 0 24 24">
        <circle cx="5" cy="6" r="2" />
        <circle cx="19" cy="18" r="2" />
        <path
          d="M7 6h9a4 4 0 0 1 0 8H8a4 4 0 0 0 0 8h6M5 8v10m-2-2 2 2 2-2M19 3v9m-2-2 2 2 2-2"
        />
      </symbol>
      <symbol id="i-globe" viewBox="0 0 24 24">
        <circle cx="12" cy="12" r="9" />
        <ellipse cx="12" cy="12" rx="4" ry="9" />
        <path d="M3 12h18" />
      </symbol>
      <symbol id="i-home" viewBox="0 0 24 24">
        <path d="m3 10 9-7 9 7M5 9v11h5v-6h4v6h5V9" />
      </symbol>
      <symbol id="i-sliders" viewBox="0 0 24 24">
        <path d="M4 6h4m4 0h8M4 12h10m4 0h2M4 18h2m4 0h10" />
        <circle cx="10" cy="6" r="2" />
        <circle cx="16" cy="12" r="2" />
        <circle cx="8" cy="18" r="2" />
      </symbol>
      <symbol id="i-chat" viewBox="0 0 24 24">
        <path
          d="M20 11.5a8 8 0 0 1-8.5 8 9 9 0 0 1-3.5-.8L3 20l1.3-5a8 8 0 1 1 15.7-3.5Z"
        />
        <path d="M8 11h8m-8 4h4" />
      </symbol>
      <symbol id="i-lock" viewBox="0 0 24 24">
        <rect x="5" y="10" width="14" height="11" rx="2" />
        <path d="M8 10V7a4 4 0 0 1 8 0v3m-4 5v2" />
      </symbol>
      <symbol id="i-telegram" viewBox="0 0 24 24">
        <path d="m21 4-3.4 16-5.4-4-3.2 3 .6-5.2L19 6.5l-11.6 6L3 11 21 4Z" />
      </symbol>
      <symbol id="i-mail" viewBox="0 0 24 24">
        <rect x="3" y="5" width="18" height="14" rx="3" />
        <path d="m4 7 8 6 8-6" />
      </symbol>
      <symbol id="i-info" viewBox="0 0 24 24">
        <circle cx="12" cy="12" r="9" />
        <path d="M12 11v6m0-10v.1" />
      </symbol>
      <symbol id="i-menu" viewBox="0 0 24 24">
        <path d="M5 8h14M5 16h14" />
      </symbol>
      <symbol id="i-close" viewBox="0 0 24 24">
        <path d="m6 6 12 12M6 18 18 6" />
      </symbol>
    </defs>
  </svg>
</template>
