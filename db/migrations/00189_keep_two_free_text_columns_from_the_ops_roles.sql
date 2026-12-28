-- 00189 -- Q13, Parti 28: the RED step's skeleton. ADR 0048's two human ops roles must not read transaction_voids.reason
-- or business_deletion_requests.confirm_to; this skeleton does not narrow anything yet, so
-- internal/db/opscolumns00189_test.go must fail at (d). The next commit is the narrowing.

-- +goose Up
SET LOCAL lock_timeout = '1s';

-- +goose Down
SELECT 1;
