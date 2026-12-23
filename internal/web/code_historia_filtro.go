package web

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Los filtros de la historia de una ruta (docs/diseno/FILTRAR-LA-HISTORIA.md): `agente`, `persona`, `desde` y `hasta_dia`.
// `hasta` ya es el @N desde el que se mira, así que la fecha final lleva otro nombre.

// Los topes de jig para el nombre de un agente (con sus subagentes) y el de una persona.
const (
	maxFiltroAgente  = 256
	maxFiltroPersona = 128
)

type histFilter struct {
	Agente, Persona string // enteros; en principal da igual la mayúscula, en otro tronco jig los quiere tal cual
	Desde, HastaDia string // AAAA-MM-DD, en UTC; los dos días entran
	since, until    time.Time
}

// parseHistFilter lee los filtros de la dirección; el segundo valor dice qué no se entendió.
func parseHistFilter(q url.Values) (histFilter, string) {
	f := histFilter{Agente: strings.TrimSpace(q.Get("agente")), Persona: strings.TrimSpace(q.Get("persona")),
		Desde: strings.TrimSpace(q.Get("desde")), HastaDia: strings.TrimSpace(q.Get("hasta_dia"))}
	for _, v := range []struct {
		name, value string
		max         int
	}{{"agente", f.Agente, maxFiltroAgente}, {"persona", f.Persona, maxFiltroPersona}} {
		if !utf8.ValidString(v.value) || strings.ContainsRune(v.value, 0) || utf8.RuneCountInString(v.value) > v.max {
			return histFilter{}, "El nombre del filtro «" + v.name + "» es demasiado largo o lleva caracteres que no valen."
		}
	}
	day := func(s string) (time.Time, bool) {
		if s == "" {
			return time.Time{}, true
		}
		d, err := time.Parse(time.DateOnly, s)
		return d, err == nil && d.Year() >= 1970
	}
	var ok bool
	if f.since, ok = day(f.Desde); !ok {
		return histFilter{}, "Escribe la fecha «desde» así: 2026-12-31."
	}
	if f.until, ok = day(f.HastaDia); !ok {
		return histFilter{}, "Escribe la fecha «hasta» así: 2026-12-31."
	}
	if !f.until.IsZero() {
		f.until = f.until.AddDate(0, 0, 1) // el día entero
		if !f.since.IsZero() && !f.since.Before(f.until) {
			return histFilter{}, "La fecha «desde» va después de la fecha «hasta»."
		}
	}
	return f, ""
}

// Active dice si hay algo que filtrar.
func (f histFilter) Active() bool {
	return f.Agente != "" || f.Persona != "" || f.Desde != "" || f.HastaDia != ""
}

// encode escribe los filtros puestos como consulta de una dirección, sin el «?».
func (f histFilter) encode() string {
	q := url.Values{}
	for k, v := range map[string]string{"agente": f.Agente, "persona": f.Persona, "desde": f.Desde, "hasta_dia": f.HastaDia} {
		if v != "" {
			q.Set(k, v)
		}
	}
	return q.Encode()
}

// keep añade los filtros a una dirección de la historia, que puede traer ya `?hasta=`.
func (f histFilter) keep(href string) string {
	if !f.Active() {
		return href
	}
	sep := "?"
	if strings.Contains(href, "?") {
		sep = "&"
	}
	return href + sep + f.encode()
}

// bounds son las fechas como las pide la consulta: sin filtro, un intervalo que lo abarca todo.
func (f histFilter) bounds() (since, until pgtype.Timestamptz) {
	a, b := f.since, f.until
	if a.IsZero() {
		a = time.Unix(0, 0)
	}
	if b.IsZero() {
		b = time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC)
	}
	return pgtype.Timestamptz{Time: a, Valid: true}, pgtype.Timestamptz{Time: b, Valid: true}
}

// logQuery pone los filtros en una consulta a `log` de jig (los otros troncos, que no están en el índice).
func (f histFilter) logQuery(q jigd.LogQuery) jigd.LogQuery {
	q.Agent, q.Human = f.Agente, f.Persona
	q.Since, q.Until = jigMillis(f.since, 0), jigMillis(f.until, -1) // en jig los dos extremos entran
	return q
}

// jigMillis escribe un momento como lo entienden `since` y `until` de jig; "" es sin límite.
func jigMillis(t time.Time, delta int64) string {
	if t.IsZero() {
		return ""
	}
	return strconv.FormatInt(t.UnixMilli()+delta, 10)
}

// filteredFileHistory es FileHistory con los filtros puestos.
func (s *Server) filteredFileHistory(ctx context.Context, p store.Project, rel string, upTo uint64, f histFilter) ([]store.FileHistoryRow, error) {
	since, until := f.bounds()
	rows, err := s.q.FileHistoryFiltered(ctx, store.FileHistoryFilteredParams{ProjectID: p.ID, Path: rel, Tx: int64(upTo),
		Agent: f.Agente, Human: f.Persona, Since: since, Until: until, Lim: historyPage + 1})
	if err != nil {
		return nil, err
	}
	out := make([]store.FileHistoryRow, len(rows))
	for i, r := range rows {
		out[i] = store.FileHistoryRow(r)
	}
	return out, nil
}

// filteredDirHistory es DirHistory con los filtros puestos.
func (s *Server) filteredDirHistory(ctx context.Context, p store.Project, prefix string, upTo uint64, f histFilter) ([]store.DirHistoryRow, error) {
	since, until := f.bounds()
	rows, err := s.q.DirHistoryFiltered(ctx, store.DirHistoryFilteredParams{ProjectID: p.ID, Prefix: prefix, Tx: int64(upTo),
		Agent: f.Agente, Human: f.Persona, Since: since, Until: until, Lim: historyPage + 1})
	if err != nil {
		return nil, err
	}
	out := make([]store.DirHistoryRow, len(rows))
	for i, r := range rows {
		out[i] = store.DirHistoryRow(r)
	}
	return out, nil
}
