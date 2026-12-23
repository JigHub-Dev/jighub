package issues

import (
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

// Varios valores (`a,b`) y rangos de fechas de la búsqueda (docs/diseno/CALIFICADORES-DE-BUSQUEDA.md).

// MaxValues es cuántos valores admite cada calificador de lista. Con más la búsqueda no se hace: recortarla la ensancharía.
const MaxValues = 20

// splitList parte un valor por las comas que van fuera de comillas. `"Pérez, Ana"` es uno solo.
func splitList(raw string) []string {
	var out []string
	var cur strings.Builder
	inq := false
	flush := func() {
		if v := unquote(cur.String()); v != "" {
			out = append(out, v)
		}
		cur.Reset()
	}
	for _, r := range raw {
		if r == '"' {
			inq = !inq
		}
		if r == ',' && !inq {
			flush()
			continue
		}
		cur.WriteRune(r)
	}
	flush()
	return out
}

// names es splitList para nombres de persona o de agente: la arroba de delante sobra.
func names(raw string) []string {
	var out []string
	for _, v := range splitList(raw) {
		if v = strings.TrimPrefix(v, "@"); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// writeList vuelve a escribir una lista con comas.
func writeList(vs []string) string {
	q := make([]string, len(vs))
	for i, v := range vs {
		q[i] = quote(v)
	}
	return strings.Join(q, ",")
}

// lowered es una copia en minúsculas, nunca nil: en SQL, `= ANY(NULL)` no deja pasar nada.
func lowered(vs []string) []string {
	out := make([]string, len(vs))
	for i, v := range vs {
		out[i] = strings.ToLower(v)
	}
	return out
}

// DateRange es un intervalo de días en UTC: desde From, incluido, hasta To, excluido. Un extremo en cero no limita.
type DateRange struct{ From, To time.Time }

// IsZero dice si el intervalo no limita nada.
func (d DateRange) IsZero() bool { return d.From.IsZero() && d.To.IsZero() }

// Has dice si t cae dentro. Sin intervalo vale cualquiera, también el cero.
func (d DateRange) Has(t time.Time) bool {
	if d.IsZero() {
		return true
	}
	return !t.IsZero() && (d.From.IsZero() || !t.Before(d.From)) && (d.To.IsZero() || t.Before(d.To))
}

func day(s string) (time.Time, bool) {
	t, err := time.Parse(time.DateOnly, s)
	return t, err == nil && t.Year() >= 1900 && t.Year() < 9999
}

// narrow lee `AAAA-MM-DD`, `>D`, `>=D`, `<D`, `<=D` o `A..B` (un extremo puede ser `*`) y estrecha d: dos calificadores de
// la misma fecha se cumplen a la vez. false = no es una fecha y d queda como estaba.
func (d *DateRange) narrow(v string) bool {
	var from, to time.Time
	ok := true
	if a, b, isRange := strings.Cut(v, ".."); isRange {
		if a != "" && a != "*" {
			from, ok = day(a)
		}
		if ok && b != "" && b != "*" {
			var last time.Time
			last, ok = day(b)
			to = last.AddDate(0, 0, 1)
		}
		ok = ok && !(from.IsZero() && to.IsZero())
	} else {
		var t time.Time
		switch {
		case strings.HasPrefix(v, ">="):
			from, ok = day(v[2:])
		case strings.HasPrefix(v, "<="):
			t, ok = day(v[2:])
			to = t.AddDate(0, 0, 1)
		case strings.HasPrefix(v, ">"):
			t, ok = day(v[1:])
			from = t.AddDate(0, 0, 1)
		case strings.HasPrefix(v, "<"):
			to, ok = day(v[1:])
		default:
			from, ok = day(v)
			to = from.AddDate(0, 0, 1)
		}
	}
	if !ok {
		return false
	}
	if !from.IsZero() && from.After(d.From) {
		d.From = from
	}
	if !to.IsZero() && (d.To.IsZero() || to.Before(d.To)) {
		d.To = to
	}
	return true
}

// value es el rango escrito como lo lee narrow; "" sin límites.
func (d DateRange) value() string {
	last := func() string { return d.To.AddDate(0, 0, -1).Format(time.DateOnly) }
	switch {
	case !d.From.IsZero() && !d.To.IsZero():
		if d.To.Equal(d.From.AddDate(0, 0, 1)) {
			return d.From.Format(time.DateOnly)
		}
		return d.From.Format(time.DateOnly) + ".." + last()
	case !d.From.IsZero():
		return ">=" + d.From.Format(time.DateOnly)
	case !d.To.IsZero():
		return "<=" + last()
	}
	return ""
}

func stamp(t time.Time) pgtype.Timestamptz {
	return pgtype.Timestamptz{Time: t, Valid: !t.IsZero()}
}

func dayStamp(t time.Time) pgtype.Date {
	return pgtype.Date{Time: t, Valid: !t.IsZero()}
}
