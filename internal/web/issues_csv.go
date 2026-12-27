package web

// La lista de issues en CSV: /{org}/{proj}/issues/csv, con la misma búsqueda que la pantalla y lo que enseñan sus filas.

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vtrabajo"
)

const issueCSVChunk = 500 // de cuántos en cuántos se leen: las descripciones vienen con las filas

// issueListQuery es la búsqueda de la lista: q como se escribe y lq con «yo» cambiado por quien mira.
func issueListQuery(r *http.Request, u *store.User) (q, lq issues.Query) {
	qs := r.URL.Query().Get("q")
	if !r.URL.Query().Has("q") {
		qs = "is:open"
	}
	q = issues.ParseQuery(qs)
	q.Page, _ = strconv.Atoi(r.URL.Query().Get("pagina"))
	lq = q
	if u != nil && q.UsesMe() {
		lq = q.Resolve(u.Handle) // `yo` es quien mira: un filtro compartido «asignado:yo» sirve a cada persona
	}
	return q, lq.WithFactoryNames()
}

var issueCSVHeader = []string{"numero", "titulo", "estado", "clase", "tipo", "columna", "fijado", "conversacion_bloqueada",
	"bloqueadores_abiertos", "sub_issue_de", "sub_issues_cerrados", "sub_issues", "autor", "autor_es_agente", "etiquetas",
	"asignados", "hito", "comentarios", "creado_utc", "cerrado_utc", "direccion", "estimacion", "vence", "bloqueado_por"}

func (s *Server) issueCSVRow(ref vbase.ProjectRef, i issues.Issue, blockers []int) []string {
	yes := func(b bool) string {
		if b {
			return "sí"
		}
		return ""
	}
	labels := make([]string, 0, len(i.Labels))
	for _, l := range i.Labels {
		labels = append(labels, l.Name)
	}
	people := make([]string, 0, len(i.Assignees))
	for _, a := range i.Assignees {
		if a.Kind == "agent" {
			people = append(people, a.Name+" (agente)")
		} else {
			people = append(people, a.Name)
		}
	}
	column, parent, closed := "", "", ""
	if i.Open() {
		column = vtrabajo.StatusLabel(i.Status)
	} else {
		closed = vtrabajo.ClosedAt(i).UTC().Format(time.RFC3339)
	}
	if i.Parent > 0 {
		parent = strconv.Itoa(i.Parent)
	}
	by := make([]string, len(blockers))
	for k, b := range blockers {
		by[k] = strconv.Itoa(b)
	}
	n := strconv.Itoa(i.Number)
	return []string{n, csvText(i.Title), vtrabajo.StateText(i), vtrabajo.KindLabelEs(i.Kind), csvText(i.Type), column, yes(i.Pinned()), yes(i.Locked),
		strconv.Itoa(i.OpenBlockers), parent, strconv.Itoa(i.SubClosed), strconv.Itoa(i.SubTotal), csvText(i.Author.Name),
		yes(i.Author.Kind == "agent"), csvText(strings.Join(labels, "; ")), csvText(strings.Join(people, "; ")),
		csvText(i.MilestoneTitle), strconv.Itoa(i.Comments), i.CreatedAt.UTC().Format(time.RFC3339), closed,
		strings.TrimRight(s.cfg.BaseURL, "/") + ref.Base() + "/issues/" + n, i.EstimateLabel, i.Due, strings.Join(by, "; ")}
}

// issueCSV es la descarga. El proyecto ya lo abrió s.project (lo privado, la sección apagada y las políticas de la
// organización); además pide sesión.
func (s *Server) issueCSV(lim *windowLimiter) func(http.ResponseWriter, *http.Request, vbase.ProjectRef, *store.User) {
	return func(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
		if u == nil {
			s.toLogin(w, r)
			return
		}
		if s.csvThrottled(w, r, lim, *u) {
			return
		}
		ctx := r.Context()
		_, q := issueListQuery(r, u)
		if q.TooBig {
			s.fail(w, r, http.StatusBadRequest, textos.IssuesNBusquedaLarga.T(ctx), idioma.Mensaje(ctx, issues.ErrFilterTerms))
			return
		}
		p := convProject(ref)
		// La primera tanda se lee antes de mandar nada: si falla, se puede decir con una página de error.
		items, total, err := s.issues.ProjectPage(ctx, p, q, 0, issueCSVChunk)
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, textos.IssuesNNoLeerIssues.T(ctx), textos.IssuesNFalloReintenta.T(ctx))
			return
		}
		out := startCSV(w, "issues-"+ref.Org.Slug+"-"+ref.Project.Slug, issueCSVHeader, total)
		seen := map[uuid.UUID]bool{} // la lista puede moverse entre una tanda y la siguiente
		for skip := 0; len(items) > 0; {
			ids := make([]uuid.UUID, len(items))
			for k, i := range items {
				ids[k] = i.ID
			}
			blockers, err := s.issues.BlockerNumbers(ctx, ids)
			if err != nil {
				out.broken(r, err)
				return
			}
			for _, i := range items {
				if !seen[i.ID] {
					seen[i.ID] = true
					out.write(s.issueCSVRow(ref, i, blockers[i.ID]))
				}
			}
			if skip += issueCSVChunk; skip >= min(total, vbase.CsvRowCap) {
				break
			}
			if items, _, err = s.issues.ProjectPage(ctx, p, q, skip, issueCSVChunk); err != nil {
				out.broken(r, err)
				return
			}
		}
		out.finish(r)
	}
}
