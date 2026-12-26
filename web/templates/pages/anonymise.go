package pages

// anonymise.go -- Q13 step S6: the owner's "anonymise this person" on the person card. EVERY NEW ENGLISH SENTENCE OF THE
// STEP IS IN THIS FILE (the coordinator's S6 brief, item 6): the placeholder name the row takes, the card's marker, the
// card's button, the confirmation page and its refusals. internal/handler reads them from here and writes no sentence
// of its own for this step.
//
// WHY GO AND NOT A .templ FILE: the step adds no template source, so `make gen` regenerates nothing it did not before.
// The markup below is the card's own vocabulary -- every class it names is already written in a .templ file (Tailwind
// reads only those, so a class that appeared here alone would compile to nothing). Every value is escaped with templ's
// own escaper; no script, no inline style (the panel's CSP), one h1 (the shell's title).
//
// BRAND (skill tappa-brand): the palette only; the destructive press is the panel's danger button (tomato frame, ink
// word); the marker is the card's archived pill, the word carrying the state.

import (
	"context"
	"io"
	"strings"

	"github.com/a-h/templ"

	"github.com/atknatk/tappa/web/templates/components"
)

// The step's words. AnonymisedName is the name an anonymised row carries on every screen; it holds the marker's word
// itself, so a list that draws only the name still says what happened.
const (
	AnonymisedName        = "Anonymised person"
	AnonymisedMarker      = "Anonymised"
	AnonymiseButton       = "Anonymise"
	AnonymiseKicker       = "Person card"
	AnonymiseTitle        = "Anonymise this person"
	AnonymiseSubmit       = "Anonymise this person"
	AnonymiseBack         = "Back to the card"
	AnonymiseConfirmLabel = "Type their name to confirm"
	AnonymiseDoneHeading  = "Person anonymised"
)

// AnonymiseExplanation is the confirmation page's text, in order: what goes, what stays, that it is final.
var AnonymiseExplanation = []string{
	"This removes the person's name, email, staff code, integration reference and every personal detail on the card " +
		"(nickname, gender, date of birth, nationality, ID card and passport numbers, address, phone numbers and greeting " +
		"settings). Their phone sign-ins, open invitations and approval requests end, and the card stops being linked to " +
		"a panel sign-in.",
	"Their time records and leave records stay, as the legal record of the hours worked and the leave taken. They will " +
		"show as \"" + AnonymisedName + "\".",
	"This cannot be undone. The person cannot be brought back from the archive afterwards; if they return, add them " +
		"again as a new person.",
}

// The refusals, each a sentence that says what to do.
const (
	AnonymiseNameMismatch = "That is not the name on the card. Type it exactly as it is shown above. Nothing was changed."
	AnonymiseActiveTitle  = "Archive them first"
	AnonymiseActive       = "Only an archived person can be anonymised. Archive them from their card, then come back. Nothing was changed."
	AnonymiseAlreadyTitle = "Already anonymised"
	AnonymiseAlready      = "This person has already been anonymised. Nothing was changed."
	AnonymiseOwnerTitle   = "Only an owner can do this"
	AnonymiseOwnerOnly    = "Anonymising a person is an owner's decision. Ask an owner of the business. Nothing was changed."
	AnonymiseOwnRowTitle  = "Not your own card"
	AnonymiseOwnRow       = "This card is linked to your own sign-in. Ask an owner of the business. Nothing was changed."
	UnarchiveAnonTitle    = "This person was anonymised"
	UnarchiveAnonymised   = "An anonymised person cannot be brought back from the archive. If they return, add them again as a new person. Nothing was changed."
)

// AnonymiseView is the confirmation page.
type AnonymiseView struct {
	PanelChrome
	// ID is the person's id; Name is the card's name -- what the owner types.
	ID   string
	Name string
	// Action is the POST's href (the binding is added at render); BackHref is the card.
	Action   string
	BackHref string
	// Mismatch is set when the last press typed another name.
	Mismatch bool
}

// AdminEmployeeAnonymise is the confirmation page: the shell, then the explanation and the typed-name form.
func AdminEmployeeAnonymise(v AnonymiseView) templ.Component {
	body := templ.ComponentFunc(func(ctx context.Context, w io.Writer) error {
		var b strings.Builder
		b.WriteString(`<div class="panel-measure flex flex-col gap-5">`)
		if v.Mismatch {
			// The notice is the panel's own component; its words are this file's.
			var n strings.Builder
			msg := templ.ComponentFunc(func(_ context.Context, w io.Writer) error {
				_, err := io.WriteString(w, `<p>`+templ.EscapeString(AnonymiseNameMismatch)+`</p>`)
				return err
			})
			if err := components.PanelNotice(components.ToneAlert, "Nothing was changed").
				Render(templ.WithChildren(ctx, msg), &n); err != nil {
				return err
			}
			b.WriteString(n.String())
		}
		b.WriteString(`<p><a class="btn btn--line" href="` + templ.EscapeString(v.BackHref) + `">` +
			templ.EscapeString(AnonymiseBack) + `</a></p>`)
		b.WriteString(`<section class="panel-card min-w-0 flex flex-col gap-4" aria-labelledby="anonymise-person">`)
		b.WriteString(`<h2 id="anonymise-person" class="font-display text-lg font-bold tracking-tight text-ink">` +
			templ.EscapeString(v.Name) + `</h2>`)
		for _, p := range AnonymiseExplanation {
			b.WriteString(`<p class="text-sm leading-normal text-ink/85">` + templ.EscapeString(p) + `</p>`)
		}
		b.WriteString(`<form method="post" action="` + templ.EscapeString(components.Bound(ctx, v.Action)) +
			`" class="flex flex-col gap-3">`)
		b.WriteString(`<input type="hidden" name="id" value="` + templ.EscapeString(v.ID) + `"/>`)
		b.WriteString(`<div class="field-stack"><label class="lbl" for="anonymise-confirm">` +
			templ.EscapeString(AnonymiseConfirmLabel) + `</label>`)
		invalid := ""
		if v.Mismatch {
			invalid = ` aria-invalid="true"`
		}
		b.WriteString(`<input class="field-input" id="anonymise-confirm" type="text" name="confirm_name" required` +
			` autocomplete="off" spellcheck="false"` + invalid + `/></div>`)
		b.WriteString(`<button type="submit" class="btn btn--danger self-start">` + templ.EscapeString(AnonymiseSubmit) +
			`</button>`)
		b.WriteString(`</form></section></div>`)
		_, err := io.WriteString(w, b.String())
		return err
	})
	return templ.ComponentFunc(func(ctx context.Context, w io.Writer) error {
		return PanelShell(v.PanelChrome).Render(templ.WithChildren(ctx, body), w)
	})
}

// AnonymiseCardActions is the card's heading actions for the step: the marker on an anonymised person, else the
// owner's button on an archived one (href ""), else nothing (nil -- the shell draws as before).
func AnonymiseCardActions(anonymised bool, href string) templ.Component {
	switch {
	case anonymised:
		return templ.ComponentFunc(func(_ context.Context, w io.Writer) error {
			_, err := io.WriteString(w, `<span class="inline-flex items-center rounded-full border border-ink/50 px-2.5 py-0.5 `+
				`font-mono text-[11px] font-bold uppercase tracking-wide text-ink/70">`+
				templ.EscapeString(AnonymisedMarker)+`</span>`)
			return err
		})
	case href != "":
		return templ.ComponentFunc(func(_ context.Context, w io.Writer) error {
			_, err := io.WriteString(w, `<a class="btn btn--danger" href="`+templ.EscapeString(href)+`">`+
				templ.EscapeString(AnonymiseButton)+`</a>`)
			return err
		})
	}
	return nil
}

// WithPanelActions is PanelActions for a handler: ctx carrying actions for the shell rendered with it (nil leaves ctx
// as it is). The card's page is a template this step does not edit, so its heading actions travel on the request.
func WithPanelActions(ctx context.Context, actions templ.Component) context.Context {
	if actions == nil {
		return ctx
	}
	return context.WithValue(ctx, panelActionsKey{}, actions)
}
