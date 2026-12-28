package handler

import (
	"context"
	"net/http"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/xlsx"
	"github.com/atknatk/tappa/web/templates/pages"
)

// panelConnection is the business's connection mark as the panel reads it (M17-55, U9; tenant.Staff.Connected): a
// business the operator marked connected keeps its official hours and overtime in its connected system, so the panel's
// figures are for information there.
type panelConnection interface {
	Connected(ctx context.Context, tenantID uuid.UUID) (bool, error)
}

// Connection wires the mark's reader (M17-55). Unwired, no business is connected: every page and file is drawn as
// before the card.
func Connection(c panelConnection) AdminAuthOption {
	return func(a *AdminAuth) {
		if !isNil(c) {
			a.connection = c
		}
	}
}

// businessConnected reads the mark for the request's business. ok false: the read failed (logged by its class) and
// the caller answers its own failure -- the page's "Try again", the card section's notice, a file's 503 -- so the
// sentence is never drawn, or left out, by a guess (the card's choice 1).
func (a *AdminAuth) businessConnected(r *http.Request, tenantID uuid.UUID) (connected, ok bool) {
	if a.connection == nil {
		return false, true
	}
	connected, err := a.connection.Connected(r.Context(), tenantID)
	if err != nil {
		a.log.Error("panel: could not read the business's connection mark", "class", logErrClass(err))
		return false, false
	}
	return connected, true
}

// connectedFileNote is the files' sentence (U9-b): pages.ConnectedFiguresNote on a connected business, "" otherwise.
// ok false: the read failed and the answer (503) is written -- no file is made without knowing which it is.
func (a *AdminAuth) connectedFileNote(w http.ResponseWriter, r *http.Request, tenantID uuid.UUID) (string, bool) {
	connected, ok := a.businessConnected(r, tenantID)
	if !ok {
		a.renderProblem(w, r, http.StatusServiceUnavailable, problemPanelUnavailable)
		return "", false
	}
	if !connected {
		return "", true
	}
	return pages.ConnectedFiguresNote, true
}

// unitSheetNoted is the unit file with the connected business's sentence as a new first row (U9-b, the card's choice
// 6): the frozen pane moves down with it, so the header row stays frozen. "" is the sheet as it was.
func unitSheetNoted(s xlsx.Sheet, note string) xlsx.Sheet {
	if note == "" {
		return s
	}
	s.Rows = append([][]xlsx.Cell{{{Text: note, Look: xlsx.Plain}}}, s.Rows...)
	s.FreezeRows++
	return s
}

// personSheetNoted is the person file with the connected business's sentence in place of the empty row under the
// title (U9-b, the card's choice 6): the header row is still the third, and the frozen pane (three rows) is unchanged.
// "" is the sheet as it was.
func personSheetNoted(s xlsx.Sheet, note string) xlsx.Sheet {
	if note == "" {
		return s
	}
	rows := make([][]xlsx.Cell, len(s.Rows))
	copy(rows, s.Rows)
	rows[1] = []xlsx.Cell{{Text: note, Look: xlsx.Plain}}
	s.Rows = rows
	return s
}
