package overtime

import "github.com/atknatk/tappa/internal/domain/workweek"

// Book is what the credit source reads in ONE call for a set of people over a window (card choice 7): the
// business's leave divisor and holiday credit setting, its live paid holidays in the window, and each person's
// approved leave days in the window, keyed by the person's uuid bytes. The reader asks once and takes every
// person's Credits from it; it never reads the settings a second time.
type Book struct {
	Divisor       int
	HolidayCredit bool
	Holidays      []workweek.Date
	Leave         map[[16]byte][]LeaveDay
}

// For is person's Credits: the book's holidays and setting, the person's leave days, and punched -- the days whose
// leave was punched, from the parity run (Q92 (a)). A person the book does not hold has no leave days.
func (b Book) For(person [16]byte, punched []workweek.Date) Credits {
	return Credits{Leave: b.Leave[person], Punched: punched, HolidayCredit: b.HolidayCredit, Holidays: b.Holidays}
}
