<script lang="ts">
  const lights = Array.from({ length: 74 }, (_, i) => ({
    x: (i * 479 + 13) % 263,
    y: (i * i * 7 + i * 31) % 109,
    a: 0.15 + (i % 5) * 0.1,
  }));
  const schools = [
    [59, 51, 1],
    [70, 59, 0.7],
    [45, 63, 0.7],
    [92, 43, 0.65],
    [80, 38, 0.4],
    [119, 85, 0.5],
    [107, 93, 0.7],
    [204, 77, 0.65],
    [231, 65, 0.75],
  ];
  const reef = [
    [181, 102, 1],
    [200, 94, 0.6],
    [219, 91, 1.5],
    [240, 80, 0.7],
    [70, 111, 0.8],
    [90, 106, 0.55],
    [55, 98, 0.5],
    [23, 96, 0.8],
  ];
</script>

<svg
  class="sea"
  viewBox="0 0 270 120"
  fill="none"
  aria-hidden="true"
  preserveAspectRatio="xMaxYMid slice"
  shape-rendering="crispEdges"
>
  <defs>
    <radialGradient id="water" cx=".64" cy="0" r=".84">
      <stop stop-color="#155b71" /><stop offset="1" stop-color="#0c1e30" />
    </radialGradient>
    <linearGradient id="beam">
      <stop stop-color="#85fff2" stop-opacity="0" /><stop
        offset="1"
        stop-color="#85fff2"
        stop-opacity=".38"
      />
    </linearGradient>
    <linearGradient id="fade">
      <stop stop-color="#0c1e30" /><stop offset=".45" stop-color="#0c1e30" stop-opacity="0" />
    </linearGradient>
    <g id="fish" fill="#65bebd">
      <path d="M0 2H2V1H6V2H8V1H10V5H8V4H6V5H2V4H0Z" /><path fill="#113045" d="M2 2h1v1H2z" />
    </g>
    <path id="coral" d="M1 20v-8h-4v-2h-2V5h2v4h4V2h2v5h3V4h2v5H3v6h2v-3h2v5H3v3Z" />
  </defs>
  <path fill="url(#water)" d="M0 0h270v120H0z" />
  <path
    opacity=".12"
    fill="#58d4cf"
    d="M148 0h27L95 103H61zM182 0h6l-56 79h-13zM213 0h12l-42 77h-20zM233 0h4l-15 38h-8z"
  />
  <g opacity=".25" fill="#3c8599">
    <path d="M79 0h27v2H79zm37 4h25v2h-25zm71 1h30v2h-30zm-33-3h25v2h-25zM225 0h31v2h-31z" />
  </g>
  <path
    fill="#113d51"
    d="M0 53H21V47H38V62H44V69H55V82H71V87H88V94H100V99H136V91H149V87H164V92H179V86H191V70H202V59H217V49H230V44H241V32H259V20H270V120H0Z"
  />
  <path
    fill="#0d3047"
    d="M0 64H27V66H35V77H60V87H74V97H90V110H114V100H140V105H165V93H186V90H204V81H217V75H230V64H248V55H259V37H270V120H0Z"
  />
  {#each lights as l}<rect x={l.x} y={l.y} width="1" height="1" fill="#91ffec" opacity={l.a} />{/each}
  {#each schools as [x, y, s]}<use
      href="#fish"
      transform={'translate(' + x + ' ' + y + ') scale(' + s + ')'}
    />{/each}
  <path fill="url(#beam)" d="M37 65 119 58 119 63 37 106z" />
  <g transform="translate(113 21)">
    <g stroke="#65d6ce" stroke-width="1" opacity=".78">
      <path d="M67 15h4v4h-4zM75 8h2v2h-2zM69 3h2v2h-2zM79 -3h3v3h-3zM61 11h2v2h-2z" />
    </g>
    <path
      fill="#071b30"
      d="M14 26h5v-4h8v-6h5V6h12v6h-6v4h8v6h6v3h5v6h5v-7h6v22h-6v-6h-5v5h-6v4h-4v4h6v3H15v-3h6v-4h-7v-3H9V42H4v-9h5v-4h5z"
    />
    <path fill="#53a3ae" d="M33 17V7h9v3h-6v7M18 49h4v5h-4zm24 0h4v5h-4zm18-17h4v7h-4z" />
    <path
      fill="#ff9b65"
      d="M29 17h15v5H29zM40 7h3v4h-3zM11 32h4v-4h5v-3h30v3h4v13h-5v4H19v-3h-5v-3h-3zM64 25h3v7h-3zm0 14h3v6h-3z"
    />
    <path fill="#ffda98" d="M20 25h29v3H20zm9-8h12v2H29zM15 28h5v3h-5z" />
    <path fill="#ba5646" d="M14 39h40v3h-4v4H19v-3h-5z" />
    <path fill="#24617a" d="M19 42h32v4H19zm2 4h26v2H21z" />
    <path fill="#123b50" d="M18 30h3v-2h9v2h3v10h-3v2h-9v-2h-3zM37 30h9v9H37zM5 34h7v8H5z" />
    <path fill="#48cbbf" d="M20 32h2v-2h7v2h2v6h-2v2h-7v-2h-2zm19 0h5v5h-5z" />
    <path fill="#b9fff0" d="M22 32h5v2h-3v2h-2zm17 0h2v2h-2zM5 35h5v6H5z" />
    <path fill="#823947" d="M49 32h5v2h-5zm0 4h5v2h-5z" />
  </g>
  <path
    fill="#081c30"
    d="M0 73H31V81H43V93H55V102H71V106H90V111H110V117H152V111H171V106H190V101H207V92H229V82H247V71H257V63H270V120H0Z"
  />
  {#each reef as [x, y, s], i}<use
      href="#coral"
      fill={i % 2 ? '#1a6971' : '#167c80'}
      transform={'translate(' + x + ' ' + y + ') scale(' + s + ') translate(0 -15)'}
    />{/each}
  <path
    fill="#081624"
    d="M0 83H34V95H51V104H70V110H82V115H96V118H165V113H192V108H205V99H225V89H244V78H262V68H270V120H0Z"
  />
  <path fill="url(#fade)" d="M0 0h270v120H0z" />
</svg>
