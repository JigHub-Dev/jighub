package web

import (
	"context"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"jighub/internal/autoria"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vcodigo"
)

// Los filtros de la historia de una ruta (docs/diseno/FILTRAR-LA-HISTORIA.md): `agente`, `persona`, `desde` y `hasta_dia`.
// `hasta` ya es el @N desde el que se mira, así que la fecha final lleva otro nombre.

// Los topes de jig para el nombre de un agente (con sus subagentes) y el de una persona.
const (
	maxFiltroAgente  = 256
	maxFiltroPersona = 128
)

// parseHistFilter lee los filtros de la dirección; el segundo valor dice qué no se entendió.
func parseHistFilter(q url.Values) (vcodigo.HistFilter, string) {
	f := vcodigo.HistFilter{Agente: strings.TrimSpace(q.Get("agente")), Persona: strings.TrimSpace(q.Get("persona")),
		Desde: strings.TrimSpace(q.Get("desde")), HastaDia: strings.TrimSpace(q.Get("hasta_dia"))}
	for _, v := range []struct {
		name, value string
		max         int
	}{{"agente", f.Agente, maxFiltroAgente}, {"persona", f.Persona, maxFiltroPersona}} {
		if !utf8.ValidString(v.value) || strings.ContainsRune(v.value, 0) || utf8.RuneCountInString(v.value) > v.max {
			return vcodigo.HistFilter{}, "El nombre del filtro «" + v.name + "» es demasiado largo o lleva caracteres que no valen."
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
	if f.Since, ok = day(f.Desde); !ok {
		return vcodigo.HistFilter{}, "Escribe la fecha «desde» así: 2026-12-31."
	}
	if f.Until, ok = day(f.HastaDia); !ok {
		return vcodigo.HistFilter{}, "Escribe la fecha «hasta» así: 2026-12-31."
	}
	if !f.Until.IsZero() {
		f.Until = f.Until.AddDate(0, 0, 1) // el día entero
		if !f.Since.IsZero() && !f.Since.Before(f.Until) {
			return vcodigo.HistFilter{}, "La fecha «desde» va después de la fecha «hasta»."
		}
	}
	return f, ""
}

// filteredFileHistory es FileHistory con los filtros puestos.
func (s *Server) filteredFileHistory(ctx context.Context, p store.Project, rel string, upTo uint64, f vcodigo.HistFilter) ([]store.FileHistoryRow, error) {
	since, until := f.Bounds()
	rows, err := s.q.FileHistoryFiltered(ctx, store.FileHistoryFilteredParams{ProjectID: p.ID, Path: rel, Tx: int64(upTo),
		Agent: f.Agente, Human: f.Persona, Since: since, Until: until, Lim: historyPage + 1,
		Proposed: autoria.EnLista(s.proposedBy(ctx, p, f.Agente))})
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
func (s *Server) filteredDirHistory(ctx context.Context, p store.Project, prefix string, upTo uint64, f vcodigo.HistFilter) ([]store.DirHistoryRow, error) {
	since, until := f.Bounds()
	rows, err := s.q.DirHistoryFiltered(ctx, store.DirHistoryFilteredParams{ProjectID: p.ID, Prefix: prefix, Tx: int64(upTo),
		Agent: f.Agente, Human: f.Persona, Since: since, Until: until, Lim: historyPage + 1,
		Proposed: autoria.EnLista(s.proposedBy(ctx, p, f.Agente))})
	if err != nil {
		return nil, err
	}
	out := make([]store.DirHistoryRow, len(rows))
	for i, r := range rows {
		out[i] = store.DirHistoryRow(r)
	}
	return out, nil
}
