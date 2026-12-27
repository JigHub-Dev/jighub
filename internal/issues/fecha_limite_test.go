package issues

import (
	"testing"
	"time"
)

func TestFechaLimite(t *testing.T) {
	for _, mal := range []string{"mañana", "2026-13-01", "2026-02-30", "31/01/2026", "2026-1-1"} {
		if _, err := ParseDue(mal); err != ErrDue {
			t.Errorf("%q: %v", mal, err)
		}
	}
	if v, err := ParseDue("  "); err != nil || v.Valid {
		t.Errorf("vacío es sin fecha: %v %v", v, err)
	}
	if v, err := ParseDue(" 2026-12-31 "); err != nil || dueText(v) != "2026-12-31" {
		t.Errorf("%v %v", v, err)
	}
	today := time.Date(2026, 12, 23, 15, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		issue Issue
		want  bool
	}{
		{Issue{State: "open", Due: "2026-12-22"}, true},
		{Issue{State: "open", Due: "2026-12-23"}, false}, // el día de la fecha todavía no está vencido
		{Issue{State: "closed", Due: "2026-12-01"}, false},
		{Issue{State: "open"}, false},
	} {
		if got := c.issue.Overdue(today); got != c.want {
			t.Errorf("%+v: %v", c.issue, got)
		}
	}
}

func TestBusquedaPorFechaLimite(t *testing.T) {
	for _, c := range []struct {
		query, escrita string
	}{
		{"vence:2026-12-31", "vence:2026-12-31"},
		{"vence:<2027-01-01", "vence:<=2026-12-31"},
		{"due:2026-12-01..2026-12-31", "vence:2026-12-01..2026-12-31"},
		{"vence:*", "vence:*"},
		{"sin:vencimiento", "sin:vencimiento"},
		{"is:vencido", "is:vencido"},
	} {
		q := ParseQuery(c.query)
		if q.Text != "" || !q.UsesDue() {
			t.Errorf("%q: texto %q, usa fecha %v", c.query, q.Text, q.UsesDue())
		}
		if got := q.String(); got != c.escrita {
			t.Errorf("%q se escribe %q", c.query, got)
		}
	}
	if q := ParseQuery("vence:pronto"); q.Text != "vence:pronto" || q.UsesDue() {
		t.Errorf("lo que no es una fecha queda como texto: %+v", q)
	}
	if q := ParseQuery("orden:vence"); q.Sort != "vence" || q.UsesDue() {
		t.Errorf("orden: %+v", q)
	}
}
