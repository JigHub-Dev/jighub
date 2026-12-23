package boards

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestRolloverTarget(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2027, 1, d, 0, 0, 0, 0, time.UTC) }
	a := Iteration{ID: uuid.New(), Title: "Uno", Start: day(1), Days: 7}
	b := Iteration{ID: uuid.New(), Title: "Dos", Start: day(8), Days: 7}
	c := Iteration{ID: uuid.New(), Title: "Tres", Start: day(15), Days: 7}
	field := uuid.New()
	fields := []Field{{ID: field, Iterations: []Iteration{c, a, b}}}
	for _, x := range []struct {
		from uuid.UUID
		to   string
		want uuid.UUID
		err  error
	}{
		{a.ID, "", b.ID, nil},
		{a.ID, "tres", c.ID, nil},
		{c.ID, a.ID.String(), a.ID, nil},
		{c.ID, "", uuid.Nil, ErrNoNextIteration},
		{a.ID, "Uno", uuid.Nil, ErrSameIteration},
		{a.ID, "Cuatro", uuid.Nil, ErrIteration},
		{uuid.New(), "", uuid.Nil, ErrIteration},
	} {
		f, got, err := rolloverTarget(fields, x.from, x.to)
		if err != x.err || got.ID != x.want || (err == nil && f != field) {
			t.Errorf("%v %q: %v %v %v", x.from, x.to, f, got, err)
		}
	}
}
