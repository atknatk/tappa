package operator

import (
	"net/http"

	"github.com/a-h/templ"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/web/templates/operatorpages"
)

// Doors into this package for its external tests. This file is a _test.go file, so the
// go tool compiles it into this package's test build and not into the product.

// RenderForTest is the surface's render, so a test can drive a component that refuses
// to render (operatorpages.TenantScreen without a name) through the real path.
func RenderForTest(s *Surface, w http.ResponseWriter, r *http.Request, c templ.Component) {
	s.render(w, r, http.StatusOK, c)
}

// FormValueForTest wraps v as the handlers wrap a form field.
func FormValueForTest(v string) formValue { return formValue{v: &v} }

// ProblemPagesForTest is problemPages() (render.go).
func ProblemPagesForTest() []operatorpages.ProblemView { return problemPages() }

// BreaksIsolationForTest is tenants.go's breaksIsolation.
func BreaksIsolationForTest(r rune) bool { return breaksIsolation(r) }

// VisibleTextForTest is legal.go's visibleText.
func VisibleTextForTest(body string) bool { return visibleText(body) }

// MaxLegalBodyForTest is legal.go's maxLegalBody; LegalVersionsLimitForTest its page;
// LegalWriteTimeoutForTest the bound of a publication and its refresh.
const (
	MaxLegalBodyForTest       = maxLegalBody
	LegalVersionsLimitForTest = legalVersionsLimit
	LegalWriteTimeoutForTest  = legalWriteTimeout
)

// TenantPageSizeForTest is tenants.go's tenantPageSize; MaxTenantPageForTest its
// maxTenantPage.
const (
	TenantPageSizeForTest = tenantPageSize
	MaxTenantPageForTest  = maxTenantPage
)

// PlaqueWordForTest is one entry of plaques.go's dictionary, exported field by field.
type PlaqueWordForTest struct {
	Label, Sentence string
	Tone            operatorpages.PlaqueTone
}

// PlaqueWordsForTest is plaques.go's plaqueWords, copied.
func PlaqueWordsForTest() map[db.PlaqueShape]PlaqueWordForTest {
	out := map[db.PlaqueShape]PlaqueWordForTest{}
	for k, w := range plaqueWords {
		out[k] = PlaqueWordForTest{w.label, w.sentence, w.tone}
	}
	return out
}

// PlaqueWordForShapeForTest is plaques.go's plaqueWordFor.
func PlaqueWordForShapeForTest(shape db.PlaqueShape) PlaqueWordForTest {
	w := plaqueWordFor(shape)
	return PlaqueWordForTest{w.label, w.sentence, w.tone}
}

// AuditPageSizeForTest is audit.go's auditPageSize.
const AuditPageSizeForTest = auditPageSize

// AuditKindWordsForTest is audit.go's auditKindWords, copied.
func AuditKindWordsForTest() map[db.OperatorAuditKind]string {
	out := map[db.OperatorAuditKind]string{}
	for k, w := range auditKindWords {
		out[k] = w
	}
	return out
}

// AuditScopeWordsForTest and AuditSearchWordsForTest are audit.go's auditScopeWords and
// auditSearchWords, copied.
func AuditScopeWordsForTest() map[string]string  { return copyWords(auditScopeWords) }
func AuditSearchWordsForTest() map[string]string { return copyWords(auditSearchWords) }

func copyWords(m map[string]string) map[string]string {
	out := map[string]string{}
	for k, w := range m {
		out[k] = w
	}
	return out
}

// AuditKindWordForTest is audit.go's auditKindWord.
func AuditKindWordForTest(raw string) operatorpages.AuditWord { return auditKindWord(raw) }

// MaxBillingPageForTest is billing.go's maxBillingPage.
const MaxBillingPageForTest = maxBillingPage

// MoneyTextForTest is billing.go's moneyText.
func MoneyTextForTest(n pgtype.Numeric, currency string) (string, error) {
	return moneyText(n, currency)
}

// VATReadTimeoutForTest, VATAskTimeoutForTest and VATWriteTimeoutForTest are vat.go's three
// bounds; VIESLimitForTest is surface.go's viesLimit.
const (
	VATReadTimeoutForTest  = vatReadTimeout
	VATAskTimeoutForTest   = vatAskTimeout
	VATWriteTimeoutForTest = vatWriteTimeout
	VIESLimitForTest       = viesLimit
)

// vatStateTokens are vat.go's four states by internal/domain/tenant's VATState tokens -- the
// customer's account screen's -- so a test compares the two partitions value for value.
var vatStateTokens = map[vatState]string{
	vatNotChecked: "never-checked", vatNoAnswer: "no-answer", vatConfirmed: "valid", vatNotFound: "invalid",
}

// VATStateForTest is vat.go's reading of st, as its tenant.VATState token.
func VATStateForTest(st db.TenantVATStatus) string { return vatStateTokens[vatStateOf(st)] }

// VATWordForTest is one entry of vat.go's vatWords, exported field by field.
type VATWordForTest struct {
	Label, Sentence string
	Tone            operatorpages.VATTone
}

// VATWordsForTest is vat.go's vatWords by tenant.VATState token, copied.
func VATWordsForTest() map[string]VATWordForTest {
	out := map[string]VATWordForTest{}
	for k, w := range vatWords {
		out[vatStateTokens[k]] = VATWordForTest{w.label, w.sentence, w.tone}
	}
	return out
}

// MaxHoldingPageForTest is holdings.go's maxHoldingPage; HoldingsReadTimeoutForTest and
// HoldingWriteTimeoutForTest are its two bounds.
const (
	MaxHoldingPageForTest      = maxHoldingPage
	HoldingsReadTimeoutForTest = holdingsReadTimeout
	HoldingWriteTimeoutForTest = holdingWriteTimeout
)

// HoldingNameForTest is holdings.go's holdingName.
func HoldingNameForTest(raw string) (string, bool) { return holdingName(raw) }

// SuspensionWriteTimeoutForTest is suspension.go's write bound; SuspensionConfirmedForTest the
// confirm box's value.
const (
	SuspensionWriteTimeoutForTest = suspensionWriteTimeout
	SuspensionConfirmedForTest    = suspensionConfirmed
)

// SuspensionWordsForTest is suspension.go's suspensionReasonWords, copied.
func SuspensionWordsForTest() map[db.SuspensionReason]string {
	out := map[db.SuspensionReason]string{}
	for k, w := range suspensionReasonWords {
		out[k] = w
	}
	return out
}

// AppScopesUnlessForTest is apps.go's appScopesUnless with a check of the caller's (O1's seam): the scopes, whether the
// pending notice refused the form, and whether nothing did.
func AppScopesUnlessForTest(vs []string, pending func(string) bool) (scopes []string, refusedPending, accepted bool) {
	scopes, notice := appScopesUnless(vs, pending)
	return scopes, notice == appNoticeScopePending, notice == appNoticeNone
}

// AppScopeOptionsUnlessForTest is apps.go's appScopeOptionsUnless.
func AppScopeOptionsUnlessForTest(pending func(string) bool) []operatorpages.AppScopeOption {
	return appScopeOptionsUnless(pending)
}

// AppPendingNoticeForTest is the sentence a form refused for a pending scope renders (appNoticeText).
func AppPendingNoticeForTest() operatorpages.AppNotice {
	return appNoticeText(appsNotice{kind: appNoticeScopePending}, nil)
}

// ErasureOrNoneForTest is deletions.go's erasureOrNone (M16-55): nil becomes the no-op notice.
func ErasureOrNoneForTest(e ErasureNotice) ErasureNotice { return erasureOrNone(e) }
