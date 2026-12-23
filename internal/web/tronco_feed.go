package web

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// El feed Atom del tronco: `/{org}/{proj}/tronco.atom`, los últimos cambios de principal, o solo los de un agente con
// `?agente=`, los que tocaron un archivo o carpeta con `?ruta=` (tronco_feed_ruta.go) y, con `?verificado=1`, solo la actividad
// verificada: los que cubre @verde y siguen en pie (ni revertidos ni reversiones). Lo lee quien puede ver la página del Tronco (un proyecto privado, con un token en Authorization) y dice lo
// mismo que ella: el motivo de cada @N, ya con las ediciones de su título aplicadas (loadTrunkOnly).

// verifiedFeedPages es cuántas páginas del tronco mira como mucho el feed de lo verificado.
const verifiedFeedPages = 5

func (s *Server) trunkAtom(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	pg, err := s.projectPage(ctx, ref, u, "tronco", "Tronco")
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	agent := strings.TrimSpace(r.URL.Query().Get("agente"))
	rel, err := cleanPath(strings.Trim(r.URL.Query().Get("ruta"), "/"))
	if err != nil || len(rel) > maxFeedRuta || strings.ContainsRune(rel, 0) || !utf8.ValidString(rel) {
		s.notFound(w, r)
		return
	}
	var only []int64 // nil: sin filtro de ruta
	if rel != "" {
		if only, err = s.pathTxs(ctx, ref.Project, rel, pg.Status.Tip); err != nil {
			s.logErr(r, err)
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el índice de rutas", err.Error())
			return
		}
	}
	var tp vbase.TrunkPage
	verified := r.URL.Query().Get("verificado") == "1"
	start, pages := uint64(0), 0
	if verified {
		if start = max(pg.Status.Green, pg.Status.GreenFull); start == 0 {
			pages = verifiedFeedPages // nada probado todavía: el feed va vacío
		}
	}
	// Sin filtro las páginas van en bloques alineados (la última puede traer un solo cambio): el feed junta las dos primeras.
	for to := start; len(tp.Rows) < atomEntries && pages < verifiedFeedPages; {
		if verified {
			pages++ // con muchos revertidos no se recorre la historia entera
		}
		page, err := s.loadTrunkOnly(ctx, ref.Project, *pg.Status, to, agent, only)
		if err != nil {
			s.logErr(r, err)
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el índice del tronco", err.Error())
			return
		}
		for _, row := range page.Rows {
			if verified && row.State.Kind != "probado" {
				continue
			}
			if only == nil || agent == "" || row.Agent == agent { // con `only`, el índice no filtra además por agente
				tp.Rows = append(tp.Rows, row)
			}
		}
		if page.NextTo == 0 || len(page.Rows) == 0 || only != nil { // `only` cabe entero en una página
			break
		}
		to = page.NextTo
	}
	rows := tp.Rows[:min(len(tp.Rows), atomEntries)]

	base := strings.TrimRight(s.cfg.BaseURL, "/") + ref.Base()
	self, alt, title := base+"/tronco.atom", base+"/tronco", "Cambios de "+ref.Org.Slug+"/"+ref.Project.Slug
	q := url.Values{}
	subtitle := "Cada @N que entra al tronco, con su motivo."
	if verified {
		q.Set("verificado", "1")
		title = "Actividad verificada de " + ref.Org.Slug + "/" + ref.Project.Slug
		subtitle = "Cada @N que ya cubre @verde y sigue en pie, con su motivo."
	}
	if agent != "" {
		q.Set("agente", agent)
		alt, title = alt+"?agente="+url.QueryEscape(agent), title+" por "+agent
	}
	if rel != "" {
		q.Set("ruta", rel)
		alt, title = base+"/historia/"+vbase.EscPath(rel), title+" en "+rel
	}
	if len(q) > 0 {
		self += "?" + q.Encode()
	}
	feed := atomFeed{Lang: "es", ID: self, Title: title, Subtitle: subtitle,
		Links: []atomLink{{Rel: "self", Type: "application/atom+xml", Href: self}, {Rel: "alternate", Type: "text/html", Href: alt}}}
	// La fecha del feed es la del cambio más nuevo: las filas vienen por @N, no por fecha.
	newest := ref.Project.CreatedAt.Time
	for _, row := range rows {
		if row.At.After(newest) {
			newest = row.At
		}
		tx := "@" + strconv.FormatUint(row.Tx, 10)
		href := base + "/cambio/" + strconv.FormatUint(row.Tx, 10)
		head, _, _ := strings.Cut(row.Motive, "\n")
		sum := vbase.CountLabel(row.Files, "archivo", "archivos")
		if row.Task != "" {
			sum += ". Tarea: " + row.Task
		}
		feed.Entries = append(feed.Entries, atomEntry{
			ID: href, Title: tx + " " + head, Updated: atomTime(row.At), Published: atomTime(row.At), Author: atomName{Name: row.Agent},
			Link: atomLink{Rel: "alternate", Type: "text/html", Href: href}, Summary: sum, Content: atomText{Type: "text", Body: row.Motive},
		})
	}
	w.Header().Set("Vary", "Authorization, Cookie")
	writeAtom(w, r, feed, newest, ref.Project.Visibility != "public")
}
