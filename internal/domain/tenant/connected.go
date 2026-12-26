package tenant

// connected.go -- the panel's one name for the business's connected system (M17-47 choice 7; M17-44b's plan log). An
// event the connected system wrote through /v1 names no panel member (00176: a week lock's actor_id is NULL for
// source 'api'), so the panel names the system instead. It lives here, beside the connection's other readers
// (EmploymentOpen), because the two pages that draw it -- the Work Hours lock band (internal/handler, through
// internal/domain/workhours) and the shift plan's log (internal/domain/shifts) -- both import this package and neither
// is imported by it.

// ConnectedSystemLabel is the panel's name for the connected system where a member's name would stand. USER text,
// placeholder (M17-47 choice 7: the card's proposal, skill tappa-brand); the USER's wording replaces it here, once.
const ConnectedSystemLabel = "Connected system"
