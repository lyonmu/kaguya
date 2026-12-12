export function Moon(){
  return <svg viewBox="0 0 260 132" className="moon" aria-hidden="true">
    <defs>
      <radialGradient id="surface" cx=".34" cy=".31" r=".71">
        <stop stopColor="#fffff8"/><stop offset=".64" stopColor="#eff5ff"/><stop offset=".9" stopColor="#c4d7fc"/><stop offset="1" stopColor="#fff"/>
      </radialGradient>
      <linearGradient id="arc"><stop stopColor="#e8f6ff" stopOpacity=".06"/><stop offset=".23" stopColor="#e8f6ff" stopOpacity=".84"/><stop offset=".68" stopColor="#d4e4ff"/><stop offset="1" stopColor="#eff5ff" stopOpacity=".2"/></linearGradient>
      <clipPath id="limb"><circle cx="130" cy="66" r="44"/></clipPath>
      <filter id="dust" x="-20%" y="-20%" width="140%" height="140%">
        <feTurbulence baseFrequency=".095" numOctaves="6" seed="9" result="noise" type="fractalNoise"/>
        <feDisplacementMap in="SourceGraphic" in2="noise" scale="19" xChannelSelector="R" yChannelSelector="B"/>
      </filter>
      <filter id="maria"><feTurbulence baseFrequency=".23" seed="23" type="fractalNoise" numOctaves="6"/><feColorMatrix values="0 0 0 0 .21  0 0 0 0 .36  0 0 0 0 .71  0 1.3 0 0 -.47"/></filter>
      <path id="gleam" d="M0 -9 Q.7 -.6 6.5 0 Q.7 .6 0 9 Q-.7 .6 -6.5 0 Q-.7 -.6 0 -9" fill="currentColor"/>
    </defs>
    <g transform="rotate(-18 130 66)" fill="none" stroke="url(#arc)" strokeWidth=".8"><path d="M30 66a100 21 0 1 1 200 0" opacity=".6"/></g>
    <g clipPath="url(#limb)">
      <circle cx="130" cy="66" r="44" fill="url(#surface)" />
      <g filter="url(#dust)" fill="#97afe1" opacity=".50">
        <path d="M91 59L95 45 106 39 112 39Q124 33 131 43L140 38 148 45 144 53 136 51 133 56 139 63 134 69 127 62 122 66 120 73 111 70 109 80 106 86 96 83 96 73 88 67Z"/>
        <path d="M147 46Q155 44 156 54L160 62 167 70 160 75 151 73 148 68 141 68 138 63 143 59Z M158 43L165 38 171 50 165 54Z M122 77L129 80 126 87 121 85Z"/>
        <circle cx="110" cy="30" r="5"/><circle cx="146" cy="89" r="3"/><circle cx="158" cy="84" r="6" />
      </g>
      <rect x="85" y="20" width="92" height="93" filter="url(#maria)" opacity=".62"/>
      <g stroke="#ffffff" opacity=".55" fill="none" strokeWidth=".55"><path d="M112 74l11 18 13 11M118 102l5-10 1-25M103 90l20 2 23-11"/><circle cx="123" cy="92" r="2.3"/><circle cx="143" cy="40" r="3.1"/></g>
      <circle cx="130" cy="66" r="43.6" fill="none" stroke="#fff" strokeWidth="1.2"/>
    </g>
    <g transform="rotate(-18 130 66)">
      <path d="M30 66a100 21 0 1 0 200 0" fill="none" stroke="url(#arc)" strokeWidth="1.05"/>
      <circle cx="190" cy="82.8" r="2.1" fill="#fbfcff"/>
    </g>
    <use href="#gleam" x="63" y="53"/><use href="#gleam" transform="translate(194 34) scale(.66)"/>
    <use href="#gleam" transform="translate(183 89) scale(.86)"/>
    <circle cx="49" cy="69" r="1.4" fill="currentColor"/><circle cx="203" cy="75" r=".9" fill="currentColor"/>
  </svg>
}
