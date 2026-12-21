// Package fonts carries the brand's two typefaces as TrueType files for the server's PDF writer (M17-18, Q87): Space
// Grotesk (words) and IBM Plex Mono (every number), Regular and Bold. Both are SIL OFL 1.1; the licence texts are
// beside the files and embedded with them (Licences). Provenance and checksums: README.md.
//
// Why TrueType and not the web's woff2 (web/static/fonts): a woff2 file is Brotli-compressed and the standard library
// has no Brotli decoder, so it cannot be embedded in a PDF without a dependency (CLAUDE.md §1). Why a font at all:
// Maltese names (ċ ġ ħ ż) are outside PDF's built-in WinAnsi encoding.
//
// The files are the upstream releases, unmodified. internal/pdf embeds a subset of each in a document (only the glyphs
// the document draws); that is document embedding, which the OFL leaves outside its conditions (OFL §5: "does not apply
// to any document created using the Font Software").
//
// Every function returns the embedded bytes themselves: a caller reads them and never writes to them.
package fonts

import _ "embed"

var (
	//go:embed SpaceGrotesk-Regular.ttf
	spaceGroteskRegular []byte
	//go:embed SpaceGrotesk-Bold.ttf
	spaceGroteskBold []byte
	//go:embed IBMPlexMono-Regular.ttf
	plexMonoRegular []byte
	//go:embed IBMPlexMono-Bold.ttf
	plexMonoBold []byte
	//go:embed OFL-SpaceGrotesk.txt
	oflSpaceGrotesk string
	//go:embed OFL-IBMPlexMono.txt
	oflPlexMono string
)

// SpaceGroteskRegular is Space Grotesk 2.000, Regular.
func SpaceGroteskRegular() []byte { return spaceGroteskRegular }

// SpaceGroteskBold is Space Grotesk 2.000, Bold.
func SpaceGroteskBold() []byte { return spaceGroteskBold }

// PlexMonoRegular is IBM Plex Mono 2.005, Regular.
func PlexMonoRegular() []byte { return plexMonoRegular }

// PlexMonoBold is IBM Plex Mono 2.005, Bold.
func PlexMonoBold() []byte { return plexMonoBold }

// Licences are the two OFL texts, Space Grotesk's first.
func Licences() []string { return []string{oflSpaceGrotesk, oflPlexMono} }
