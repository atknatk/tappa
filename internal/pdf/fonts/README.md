# TrueType brand typefaces for the server's PDF writer

Space Grotesk (words) and IBM Plex Mono (every number) — the same two families the
web pages self-host as woff2 in `web/static/fonts/` (skill `tappa-brand`).

**Why TrueType files beside the woff2 ones.** A PDF embeds a TrueType (or CFF)
program; a woff2 file is Brotli-compressed and the standard library has no Brotli
decoder (CLAUDE.md §1: no new dependency). Maltese names (ċ ġ ħ ż) are outside
PDF's built-in WinAnsi encoding, so a PDF that prints a name needs an embedded
Unicode font. User decisions Q63 (b) — a hand-written writer, stdlib only — and
Q87 — these two families, OFL TTF, with the licence text (2026-12-20; M17-18).

## Provenance

Fetched once on 2026-12-21 from the upstream projects' own GitHub releases and
committed unmodified. Nothing at runtime reaches these origins.

| File | Bytes | Version | Source |
|---|---|---|---|
| `SpaceGrotesk-Regular.ttf` | 114428 | 2.000 | `https://github.com/floriankarsten/space-grotesk/releases/download/2.0.0/SpaceGrotesk-2.0.0.zip` → `ttf/static/` |
| `SpaceGrotesk-Bold.ttf` | 116056 | 2.000 | same archive |
| `OFL-SpaceGrotesk.txt` | 4495 | — | same archive, `OFL.txt` |
| `IBMPlexMono-Regular.ttf` | 173052 | 2.005 | `https://github.com/IBM/plex/releases/download/%40ibm/plex-mono%402.5.0/ibm-plex-mono.zip` (release `@ibm/plex-mono@2.5.0`) → `fonts/complete/ttf/` |
| `IBMPlexMono-Bold.ttf` | 175096 | 2.005 | same archive |
| `OFL-IBMPlexMono.txt` | 4456 | — | same archive, `LICENSE.txt` |

The two licence texts are byte-identical to `web/static/fonts/OFL-*.txt`.

SHA-256, so a reviewer can confirm the bytes were not altered after download:

```
5ede28c4425f3fe4830c8f4754b39e9a87a93d0c3baa5e0a9924532aaa8a98bd  SpaceGrotesk-Regular.ttf
7209bbb75fc0f5c546a5f5773b0db74ffc6abf04c2148c1105cace5765a96bdb  SpaceGrotesk-Bold.ttf
7c6fbddca4b700be918f5f6183d9bd4464fa427fe435f0b480d77fe2bb8c5a43  IBMPlexMono-Regular.ttf
74e5eedcfa4596497d34e19023cabdabd3a8c852b903007a5654a59591a72ffb  IBMPlexMono-Bold.ttf
564ce565c371c5e5bbf286006565a7c9aa55a9f56e7ca58d56e05d649dd61a72  OFL-SpaceGrotesk.txt
7e6b2818edbd8f6a01ae80641cc8f16a51080d08fb4e532be3a0b6f74adb07da  OFL-IBMPlexMono.txt
```

## Cost

The four files add **578 632 bytes** to the binary (`go:embed`). A PDF carries
far less: `internal/pdf` embeds a **subset** of each font — only the glyphs the
document draws, glyph ids unchanged, the rest of `glyf` emptied — compressed with
`compress/zlib`. Italic is drawn as an oblique of the regular face (Space Grotesk
has no italic), so no italic file is embedded.

## Licence

Both families are **SIL Open Font License 1.1**; the full texts are here, next to
the fonts they cover, and are embedded with them (`fonts.Licences`):

- `OFL-SpaceGrotesk.txt` — Copyright 2020 The Space Grotesk Project Authors
  (<https://github.com/floriankarsten/space-grotesk>)
- `OFL-IBMPlexMono.txt` — Copyright © 2017 IBM Corp. with Reserved Font Name
  "Plex"

The files in this directory are not renamed or modified. The subset a PDF
carries is document embedding, which the OFL's conditions exclude (§5: *"does
not apply to any document created using the Font Software"*); the subset keeps
the font's own PostScript name behind the PDF's six-letter subset tag, as PDF
requires (ISO 32000-1 §9.6.4).
