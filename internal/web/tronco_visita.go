package web

// «N cambios desde tu última visita» en el Tronco (internal/visitas/tronco.go).

import (
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/store"
	"jighub/internal/visitas"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
)

// trunkNews apunta la visita y dice qué hay de nuevo; nil sin cuenta, con la lista filtrada o si no hay nada. Un fallo no
// tumba la página.
func (s *Server) trunkNews(r *http.Request, ref vbase.ProjectRef, u *store.User) *vbase.TrunkNewsVM {
	if u == nil || r.URL.RawQuery != "" { // filtrando o mirando atrás no se da nada por visto
		return nil
	}
	got, err := visitas.New(s.q).VisitTrunk(r.Context(), ref.Project.ID, u.ID, u.Handle)
	if err != nil {
		slog.WarnContext(r.Context(), "no se pudo apuntar la visita al tronco", "error", err)
		return nil
	}
	if len(got.Rows) == 0 {
		return nil
	}
	newest, oldest := got.Rows[0], got.Rows[len(got.Rows)-1]
	shown := slices.Clone(got.Rows)
	s.signIndex(r.Context(), ref.Project.ID, shown)
	return &vbase.TrunkNewsVM{Text: trunkNewsText(shown, got.More),
		CompareHref: ref.Base() + "/comparar/" + vbase.RangeSeg("", uint64(oldest.Parent), uint64(newest.Tx))}
}

// trunkNewsText resume los cambios nuevos: cuántos, de quién (los tres que más) y cuántas reversiones.
func trunkNewsText(rows []store.TrunkIndex, more bool) string {
	by := map[string]int{}
	var who []string
	reverts := 0
	for _, r := range rows {
		if r.Kind == "revert" {
			reverts++
			continue
		}
		if by[r.Agent] == 0 {
			who = append(who, r.Agent)
		}
		by[r.Agent]++
	}
	slices.SortStableFunc(who, func(a, b string) int { return by[b] - by[a] })
	rest := 0
	if len(who) > 3 {
		who, rest = who[:3], len(who)-3
	}
	for i, n := range who {
		who[i] = ui.NombreVisible(n)
	}
	text := vbase.Plural(len(rows), "cambio", "cambios")
	if more {
		text = "más de " + text
	}
	if len(who) > 0 {
		names := strings.Join(who, ", ")
		if rest > 0 {
			names += " y " + strconv.Itoa(rest) + " más"
		}
		text += " de " + names
	}
	if reverts > 0 {
		text += ", " + vbase.Plural(reverts, "reversión", "reversiones")
	}
	return text
}
