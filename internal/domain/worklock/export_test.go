package worklock

// HolderBoundedAt is the production Holder with its 5 s wait replaced by bound (a Postgres interval, e.g. "200ms"). It
// lives in a _test.go file, so only a test binary has it (M17-43, Kabul 16).
func HolderBoundedAt(bound string) Holder { return Holder{bound: bound} }
