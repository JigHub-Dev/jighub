package web

// La lista de propuestas en CSV: /{org}/{proj}/propuestas/csv, con la misma búsqueda que la pantalla.

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

const proposalCSVChunk = 100

var proposalCSVHeader = []string{"numero", "titulo", "estado", "borrador", "autor", "autor_es_agente", "version", "tronco", // idioma: no (cabecera de datos)
	"archivos", "lineas_de_mas", "lineas_de_menos", "creada_utc", "actualizada_utc", "unida_como", "unida_por", "unida_utc",
	"cerrada_por", "cerrada_utc", "motivo_de_cierre", "direccion"} // idioma: no (cabecera de datos)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		p.HandleFunc("GET /{org}/{proj}/propuestas/csv", s.project(s.proposalCSV(newWindowLimiter(vbase.CsvPerMinute, time.Minute))))
	})
}

var proposalStateEs = map[string]string{proposals.StateOpen: "abierta", proposals.StateMerged: "unida", proposals.StateClosed: "cerrada"} // idioma: no (valor de datos)

func (s *Server) proposalCSVRow(ref vbase.ProjectRef, x proposals.Proposal) []string {
	yes := func(b bool) string {
		if b {
			return "sí" // idioma: no (valor de datos)
		}
		return ""
	}
	when := func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return t.UTC().Format(time.RFC3339)
	}
	merged := ""
	if x.MergedTx > 0 {
		merged = "@" + strconv.FormatUint(x.MergedTx, 10)
	}
	n := strconv.Itoa(x.Number)
	return []string{n, csvText(x.Title), proposalStateEs[x.State], yes(x.Draft), csvText(x.Author.Handle), yes(x.Author.Kind == "agent"),
		strconv.Itoa(x.Rev), csvText(x.Trunk), strconv.Itoa(x.Files), strconv.Itoa(x.Added), strconv.Itoa(x.Removed), when(x.CreatedAt),
		when(x.UpdatedAt), merged, csvText(x.MergedBy), when(x.MergedAt), csvText(x.ClosedBy), when(x.ClosedAt), csvText(x.CloseReason),
		strings.TrimRight(s.cfg.BaseURL, "/") + ref.Base() + "/propuestas/" + n}
}

// proposalCSV es la descarga. El proyecto ya lo abrió s.project; además pide sesión, como la de issues.
func (s *Server) proposalCSV(lim *windowLimiter) func(http.ResponseWriter, *http.Request, vbase.ProjectRef, *store.User) {
	return func(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
		if u == nil {
			s.toLogin(w, r)
			return
		}
		if s.csvThrottled(w, r, lim, *u) {
			return
		}
		ctx := r.Context()
		q := propQuery(r)
		q.Me, q.Page, q.Limit = u.Handle, 1, proposalCSVChunk
		// La primera tanda se lee antes de mandar nada: si falla, se puede decir con una página de error.
		res, err := s.props.Search(ctx, ref.Project, q)
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, textos.RevisionPropuestasNoLeimosPropuestas.T(ctx), textos.RevisionPropuestasFalloNuestro.T(ctx))
			return
		}
		out := startCSV(w, "propuestas-"+ref.Org.Slug+"-"+ref.Project.Slug, proposalCSVHeader, res.Total)
		seen := map[uuid.UUID]bool{} // la lista puede moverse entre una tanda y la siguiente
		for written := 0; len(res.Items) > 0; {
			for _, x := range res.Items {
				if !seen[x.ID] {
					seen[x.ID] = true
					out.write(s.proposalCSVRow(ref, x))
				}
			}
			if written += len(res.Items); q.Page >= res.Pages || written >= vbase.CsvRowCap {
				break
			}
			q.Page++
			if res, err = s.props.Search(ctx, ref.Project, q); err != nil {
				out.broken(r, err)
				return
			}
		}
		out.finish(r)
	}
}
