// Tailwind — standalone CLI ile derlenir (.tools/tailwindcss). Node YOK.
// Palet ve tipografi kaynagı: .claude/skills/tappa-brand/SKILL.md
/** @type {import('tailwindcss').Config} */
module.exports = {
  // 🔴 VENDORED CODE LIVES OUTSIDE THESE GLOBS, and that is structural rather than
  // a filter. Tailwind scans every content file as RAW TEXT, so a minified library
  // is 51 KB of identifiers that look like utility names: dropping
  // web/static/js/htmx.min.js in grew app.css by three rules nothing renders
  // (.ease-in, .resize, .transition) out of htmx's OWN internal strings. Proven by
  // building both ways.
  //
  // THE FIRST FIX WAS A '!*.min.js' EXCLUSION AND AN AUDIT DEFEATED IT TWICE: a
  // subdirectory (web/static/js/vendor/htmx.min.js -- '**/*.js' matches, a
  // single-level '*.min.js' does not) and a vendored file simply not named .min
  // both brought the three rules back. A pattern that has to predict how the next
  // library is filed is not a rule, it is a guess.
  //
  // SO THE DIRECTORY IS THE RULE: web/static/js/ is OURS and is scanned;
  // web/static/vendor/ is other people's and is not named here at all. Both are
  // still embedded and served (web/embed.go embeds all:static) -- this decides only
  // what Tailwind READS. Guarded by TestTailwind_ScansNoMinifiedSource, which holds
  // the property rather than the path: nothing these globs match may look minified.
  content: ['./web/templates/**/*.templ', './web/static/js/**/*.js'],
  theme: {
    extend: {
      // The panel shell's third width (design "The Pass", 2026-10-20): below md a
      // phone (top bar + bottom tab bar), md up to this a tablet (88px icon rail),
      // from here a desktop (248px sidebar). Tailwind's xl is 1280, which would
      // leave a 1200-1279 laptop on the rail, so the edge is named rather than borrowed.
      screens: { desk: '1200px' },
      colors: {
        ink: '#152219',
        porcelain: '#EDF0EA',
        paper: '#FFFDF4',
        'tappa-green': '#1F5C41',
        'green-lite': '#E1EDE6',
        saffron: '#D98E2B',
        'saffron-lite': '#F7EBD6',
        tomato: '#BE3D2A',
        line: '#C9D2C8',
      },
      fontFamily: {
        display: ['"Space Grotesk"', 'system-ui', 'sans-serif'],
        mono: ['"IBM Plex Mono"', 'ui-monospace', 'monospace'],
      },
      backgroundImage: {
        // Adisyon perforasyonu — gorsel dosya degil, saf CSS.
        'perf-top': 'radial-gradient(circle at 6px 0, transparent 5px, #FFFDF4 5px)',
        'perf-bottom': 'radial-gradient(circle at 6px 100%, transparent 5px, #FFFDF4 5px)',
      },
      backgroundSize: { perf: '12px 8px' },
      // THE TENANT ACCENT'S THREE TOKENS (ADR 0023 §3-§4, M10 WL-5), each declared
      // under the property ADR 0023 §3 allows it: the accent is a fill, its label a
      // text colour, its edge a box shadow. Measured (WL-5 card, S1): text-brand,
      // border-brand, bg-on-brand, ring-brand-edge and text-brand-edge in a template
      // compile to no rule. They live outside `colors` on purpose: that block is the
      // nine-token palette, and the Go copy's test reads it line by line as hexes.
      // The values are the variables input.css defaults on :root and the theme route
      // (GET /brand/theme/{HEX}.css) overrides.
      backgroundColor: { brand: 'rgb(var(--brand-accent) / <alpha-value>)' },
      textColor: { 'on-brand': 'rgb(var(--brand-on-accent) / <alpha-value>)' },
      boxShadowColor: { 'brand-edge': 'rgb(var(--brand-edge) / <alpha-value>)' },
      // 🔴 THE HR LABELS' NAMED EXCEPTION TO THE PALETTE (CLAUDE.md §9, ADR 0052 K4; the user's answer to Q86).
      // It is NOT part of `colors`: the nine-token palette above is unchanged, and this key is no Tailwind
      // namespace, so no bg-/text-/border- utility exists for any of these values. The Shifts page reads them
      // through theme() in input.css's label rules alone -- six light-ground/dark-text badge pairs and the
      // visitor tag's text -- and the brand scan (TestBrand_NoOffPaletteColourInAnySource) allows those rules'
      // classes only in the HR templates. Worked shifts, totals, buttons and the lock band stay in the palette.
      // Since M17-34 the Work Hours grid's marks read the block too (below).
      // The Go copy (internal/brand labels.go) is pinned to this block, and every pair to WCAG AA (4.5:1).
      hrLabel: {
        'weekly-off-bg': '#F1F5F9',
        'weekly-off-fg': '#1E293B',
        'annual-bg': '#D1FAE5',
        'annual-fg': '#065F46',
        'unpaid-bg': '#FFE4E6',
        'unpaid-fg': '#9F1239',
        'day-off-bg': '#E0F2FE',
        'day-off-fg': '#075985',
        'sick-bg': '#FFEDD5',
        'sick-fg': '#9A3412',
        'maternity-bg': '#FCE7F3',
        'maternity-fg': '#9D174D',
        visitor: '#B45309',
        // M17-34 (ADR 0052 K4, the user's decision of 2026-12-09; tones Q97's, approved by the coordinator 2026-12-22): the
        // Work Hours grid's marks. Non-text marks reach 3:1 on paper, the zebra and green-lite: the hollow review ring,
        // the pending corner badge's filled dot and the odd-count badge's 2 px frame (both the visitor tag's dark amber).
        // Texts reach 4.5:1: the pending dot's white numeral on the amber, and the elsewhere box's blue (its dashed frame
        // too), whose inside is always paper. Amber is a text colour on this grid only as the visitor tag, on paper or
        // the zebra -- never on the chip's green-lite (4.17:1). The chip and the normal badge stay in the palette.
        'review-ring': '#7C3AED',
        'pending-fill': '#B45309',
        'pending-text': '#FFFFFF',
        'odd-frame': '#B45309',
        elsewhere: '#1D4ED8',
      },
    },
  },
  plugins: [],
}
