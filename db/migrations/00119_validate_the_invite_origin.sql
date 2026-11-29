-- 00119 -- M16-51: validate employee_invites_origin_known, the CHECK 00118 added NOT VALID.
--
-- WHY A FILE OF ITS OWN (00044's, 00066's, 00110's and 00113's pattern and reasoning): goose runs each
-- file in its own transaction, and a lock is held to the end of the transaction that took it. Inside
-- 00118 this VALIDATE would scan employee_invites under the ACCESS EXCLUSIVE its ALTER took -- no
-- invitation issued or spent for as long as it scans. Here it takes SHARE UPDATE EXCLUSIVE, which an
-- invitation's INSERT or UPDATE (ROW EXCLUSIVE) does not wait for.
--
-- lock_timeout FIRST, in both sections (the hot-table rule): the Up waits only behind another SHARE
-- UPDATE EXCLUSIVE or stronger holder and gives up with 55P03 rather than sit in the queue; the Down drops
-- and adds the CHECK again under ACCESS EXCLUSIVE, briefly.
--
-- WHAT IT CANNOT FIND: every row older than 00118 took the column's DEFAULT ('employer'), and every row
-- since was checked on its INSERT. A failure here would mean a row was written past a NOT VALID
-- constraint -- which PostgreSQL does not do -- or by a hand that disabled one; it stops the migration,
-- which is the right answer to either.

-- +goose Up
SET LOCAL lock_timeout = '1s';

ALTER TABLE employee_invites VALIDATE CONSTRAINT employee_invites_origin_known;

-- +goose Down
-- VALIDATE has no inverse statement, so the inverse is the state 00118 left: the same CHECK, by the same
-- text, NOT VALID (a NOT VALID add scans nothing). Nothing is dropped that holds data, so this Down needs
-- no refusal (00118's Down is the one that refuses).
SET LOCAL lock_timeout = '1s';

LOCK TABLE public.employee_invites IN ACCESS EXCLUSIVE MODE;

ALTER TABLE employee_invites
    DROP CONSTRAINT employee_invites_origin_known,
    ADD CONSTRAINT employee_invites_origin_known CHECK (origin IN ('employer', 'password')) NOT VALID;
