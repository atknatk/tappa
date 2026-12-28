-- M17-51 (ADR 0037 §4, §6, §9 question 3 (a), §10 T148-4): the link between a panel login and the employee row of the
-- same person (employees.admin_user_id, 00129) -- the owner's link screen, its reads and its one writer.
--
-- 🔴 THE LINK HAS EXACTLY TWO WRITERS (ADR 0037 §4): SetEmployeeManagerLink below (the owner's screen) and the carry in
-- employees.sql's CreateEmployee. A third statement only CLEARS it: anonymise.sql's AnonymiseEmployee (Q13 S6), on an
-- archived row, under the owner's mark. internal/db TestManagerLink_TheTwoWritersAreTheOnlyOnes refuses a fourth
-- statement in db/queries and any Go string that writes the column; 00135 refuses a change whose transaction names no
-- owner who can sign in; 00132 trails every change.
--
-- TENANT SCOPE (§4.5, belt + braces on RLS): every table reference below binds its tenant_id to @tenant_id.

-- name: LockEmployeeForLink :one
-- The employee row the owner links or unlinks, locked FOR NO KEY UPDATE -- the lock the UPDATE below takes anyway,
-- taken FIRST (ADR 0052's M17-50 note (c)): 00134's review trigger locks the record's person FOR SHARE and only then
-- the owners' rows, so a link writer that holds the employee row first and never an owner row cannot close a cycle
-- with it. A tap's FOR KEY SHARE (the transactions key) is not blocked by this mode. No row: not this business's.
SELECT e.id, e.full_name, e.email, e.status, e.admin_user_id
FROM employees e
WHERE e.tenant_id = @tenant_id
  AND e.id = @id
FOR NO KEY UPDATE OF e;

-- name: SetEmployeeManagerLink :one
-- THE OWNER'S LINK STATEMENT -- one of the link's two writers. admin_user_id NULL is the unlink. The composite key
-- (00129) refuses a login of another business; 00135 refuses a transaction whose actor is no owner of this business
-- who can sign in (the domain marks the verified actor first); 00132 writes the trail row.
UPDATE employees
SET admin_user_id = sqlc.narg('admin_user_id')::uuid
WHERE tenant_id = @tenant_id
  AND id = @id
RETURNING id;

-- name: GetLinkMember :one
-- One membership of this business as the link screen shows it: its name, address, role and status. No row: no
-- membership here.
SELECT a.id, a.full_name, a.email, a.role, a.status
FROM admin_users a
WHERE a.tenant_id = @tenant_id
  AND a.id = @id;

-- name: ListLinkedEmployees :many
-- Every employee row linked to a login, with its status: the Managers page's "linked to" / "not linked" (computed in
-- the domain over the rows that are NOT deactivated -- a login linked to a deactivated row alone is not shown as
-- linked, ADR 0037 §10 T148-4). Bounded: a business's panel people are a handful, and a login has few rows.
SELECT e.admin_user_id, e.id, e.full_name, e.status
FROM employees e
WHERE e.tenant_id = @tenant_id
  AND e.admin_user_id IS NOT NULL
ORDER BY e.admin_user_id, e.full_name, e.id
LIMIT 500;

-- name: ListLinkCandidates :many
-- The employee rows the owner may pick for a link: every row that is not deactivated, by name, with its address
-- (the owner's own page; the confirmation shows both sides' address, ADR 0037 §4) and its current link. same_address
-- marks a row whose address is the login's own (ADR 0037 §3: a suggestion, never an automatic link).
SELECT e.id, e.full_name, e.email, e.admin_user_id,
       coalesce(e.email = sqlc.narg('member_email')::citext, false)::boolean AS same_address
FROM employees e
WHERE e.tenant_id = @tenant_id
  AND e.status <> 'deactivated'
ORDER BY e.full_name, e.id
LIMIT 500;

-- name: CountSelfDecisions :one
-- How many times the login decided a record of the employee row in the past (ADR 0037 §4's confirmation screen: "if
-- this link is right, they have decided their own record N times"): the flagged records it reviewed and the claims it
-- decided whose person is this row. Read only to say it; nothing is relabelled (ADR 0037 §4: no report label).
SELECT
  (SELECT count(*) FROM transaction_reviews r
     JOIN transactions t ON t.tenant_id = r.tenant_id AND t.id = r.transaction_id
    WHERE r.tenant_id = @tenant_id AND t.tenant_id = @tenant_id
      AND r.reviewer_id = @admin_user_id AND t.employee_id = sqlc.arg('employee_id')::uuid)::int
  + (SELECT count(*) FROM punch_claim_decisions d
       JOIN punch_claims c ON c.tenant_id = d.tenant_id AND c.id = d.claim_id
      WHERE d.tenant_id = @tenant_id AND c.tenant_id = @tenant_id
        AND d.decided_by = @admin_user_id AND c.employee_id = sqlc.arg('employee_id')::uuid)::int AS decided;

-- name: CountAwaitingAnotherDecider :one
-- The band "N records you must decide" (ADR 0037 §4): flagged records nobody has decided and claims with no decision
-- whose person's row is linked to a MANAGER login other than the reader -- that manager cannot decide them (00133), so
-- they wait for an owner or another head-office manager. Practice rows excluded.
SELECT
  (SELECT count(*) FROM transactions t
     JOIN employees e ON e.tenant_id = t.tenant_id AND e.id = t.employee_id
     JOIN admin_users a ON a.tenant_id = e.tenant_id AND a.id = e.admin_user_id
    WHERE t.tenant_id = @tenant_id AND e.tenant_id = @tenant_id AND a.tenant_id = @tenant_id
      AND NOT t.practice AND t.verdict = 'flag'
      AND a.role <> 'owner' AND a.id <> @reader_id
      AND NOT EXISTS (SELECT 1 FROM transaction_reviews rv
                       WHERE rv.tenant_id = @tenant_id AND rv.transaction_id = t.id)
      -- M17-29 (choice 6): a voided record waits for nobody.
      AND NOT EXISTS (SELECT 1 FROM transaction_voids vd
                       WHERE vd.tenant_id = @tenant_id AND vd.transaction_id = t.id))::int AS records,
  (SELECT count(*) FROM punch_claims c
     JOIN employees e ON e.tenant_id = c.tenant_id AND e.id = c.employee_id
     JOIN admin_users a ON a.tenant_id = e.tenant_id AND a.id = e.admin_user_id
    WHERE c.tenant_id = @tenant_id AND e.tenant_id = @tenant_id AND a.tenant_id = @tenant_id
      AND a.role <> 'owner' AND a.id <> @reader_id
      AND NOT EXISTS (SELECT 1 FROM punch_claim_decisions cd
                       WHERE cd.tenant_id = @tenant_id AND cd.claim_id = c.id))::int AS claims;

-- name: GetLinkRow :one
-- One employee row as the Managers page reads it for "Invite as manager" (ADR 0037 §10 T148-4: the URL carries the
-- employee's id, never an address -- the server reads the name and the address here). No row: not this business's.
SELECT e.id, e.full_name, e.email, e.status, e.admin_user_id
FROM employees e
WHERE e.tenant_id = @tenant_id
  AND e.id = @id;
