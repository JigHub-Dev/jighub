package vcodigo

import (
	"github.com/jackc/pgx/v5/pgtype"
	"jighub/internal/jigd"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type HistFilter struct {
	Agente, Persona string    // enteros; en principal da igual la mayúscula, en otro tronco jig los quiere tal cual
	Desde, HastaDia string    // AAAA-MM-DD, en UTC; los dos días entran
	Since, Until    time.Time `json:"-"`
}

// Active dice si hay algo que filtrar.
func (f HistFilter) Active() bool {
	return f.Agente != "" || f.Persona != "" || f.Desde != "" || f.HastaDia != ""
}

// encode escribe los filtros puestos como consulta de una dirección, sin el «?».
func (f HistFilter) Encode() string {
	q := url.Values{}
	for k, v := range map[string]string{"agente": f.Agente, "persona": f.Persona, "desde": f.Desde, "hasta_dia": f.HastaDia} {
		if v != "" {
			q.Set(k, v)
		}
	}
	return q.Encode()
}

// keep añade los filtros a una dirección de la historia, que puede traer ya `?hasta=`.
func (f HistFilter) keep(href string) string {
	if !f.Active() {
		return href
	}
	sep := "?"
	if strings.Contains(href, "?") {
		sep = "&"
	}
	return href + sep + f.Encode()
}

// bounds son las fechas como las pide la consulta: sin filtro, un intervalo que lo abarca todo.
func (f HistFilter) Bounds() (since, until pgtype.Timestamptz) {
	a, b := f.Since, f.Until
	if a.IsZero() {
		a = time.Unix(0, 0)
	}
	if b.IsZero() {
		b = time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC)
	}
	return pgtype.Timestamptz{Time: a, Valid: true}, pgtype.Timestamptz{Time: b, Valid: true}
}

// logQuery pone los filtros en una consulta a `log` de jig (los otros troncos, que no están en el índice).
func (f HistFilter) LogQuery(q jigd.LogQuery) jigd.LogQuery {
	q.Agent, q.Human = f.Agente, f.Persona
	q.Since, q.Until = jigMillis(f.Since, 0), jigMillis(f.Until, -1) // en jig los dos extremos entran
	return q
}

// jigMillis escribe un momento como lo entienden `since` y `until` de jig; "" es sin límite.
func jigMillis(t time.Time, delta int64) string {
	if t.IsZero() {
		return ""
	}
	return strconv.FormatInt(t.UnixMilli()+delta, 10)
}
