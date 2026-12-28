-- 00162 -- M17-31 (ADR 0053 §2.4, §2.5; docs/plan/m17-ik.md M17-31 choice 8): the week lock's belt on transactions, in its
-- OWN file (the hot table rule, CLAUDE.md §6): CREATE TRIGGER takes SHARE ROW EXCLUSIVE on transactions, which every tap
-- writes, so the first statement bounds the wait and a busy table fails this migration instead of queueing taps behind it.
--
-- WHEN (NEW.channel = 'manual'): the tap path never enters the function (§4.6 -- a tap waits on no unit lock and is never
-- refused by a locked week; the lock's late counter sees it instead, ADR 0053 §2.3). A manual record is a manager's
-- write: 00161's tappa_hr_punch_week_is_open asks whether the record's candidate weeks are open for the person's home
-- unit, the writer's Hold having declared what it checked. The function refuses a binding without the WHEN.

-- +goose Up
SET LOCAL lock_timeout = '1s';

CREATE TRIGGER transactions_hr_week_is_open
    BEFORE INSERT ON transactions
    FOR EACH ROW
    WHEN (NEW.channel = 'manual')
    EXECUTE FUNCTION public.tappa_hr_punch_week_is_open();

-- +goose Down
SET LOCAL lock_timeout = '1s';

DROP TRIGGER transactions_hr_week_is_open ON public.transactions;
