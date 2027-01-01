package web

import (
	"context"
	"net/http"
	"slices"
	"strconv"

	"jighub/internal/audit"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
	"jighub/internal/zoom"
)

func init() {
	vbase.AuditText(audit.ChapterTitleSet, textos.ZoomAudTitulo)
	vbase.AuditText(audit.ChapterTitleRemoved, textos.ZoomAudTituloQuitado)
}

// codeHistoryZoom es la historia del proyecto por niveles (internal/zoom): el mapa de capítulos, ?capitulo= y ?grupo=. Comparte
// dirección, permisos e índice con la lista de codeHistory, que es quien la llama con h ya agrupada hasta upTo.
func (s *Server) codeHistoryZoom(ctx context.Context, w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, vm vcodigo.CodeHistoryVM, st vbase.Status, upTo uint64, h *zoom.Historia) {
	q := r.URL.Query()
	z := &vcodigo.ZoomVM{Base: ref.Base(), Nivel: 1, H: h, Caliente: q.Get("calientes") == "1", Todos: q.Get("todos") == "1"}
	if h.Hasta < upTo {
		z.Atrasado = h.Hasta
	}
	vm.Zoom, vm.IsDir = z, true // las filas son las de la historia de una carpeta: la del proyecto
	history := vbase.Crumb{Label: textos.ZoomHistoria.T(ctx), Href: z.Href("", "")}
	if id := q.Get("capitulo"); id != "" {
		c, ok := h.Capitulo(id)
		if !ok {
			s.notFound(w, r)
			return
		}
		z.Nivel, z.Cap = 2, c
		// Los capítulos van del más nuevo al más viejo.
		if i := slices.IndexFunc(h.Capitulos, func(o zoom.Capitulo) bool { return o.ID == c.ID }); i >= 0 {
			if i > 0 {
				z.Siguiente = h.Capitulos[i-1].ID
			}
			if i+1 < len(h.Capitulos) {
				z.Anterior = h.Capitulos[i+1].ID
			}
		}
		name := vcodigo.ZoomNombre(ctx, c)
		history.Href += "#" + c.ID
		vm.Title = name + " · " + ref.Project.Name
		vm.Crumbs = append(vm.Crumbs, history)
		if gid := q.Get("grupo"); gid != "" {
			txs := c.Sueltos
			label := textos.ZoomSueltos.T(ctx)
			anchor := gid
			if gid != "sueltos" {
				g, ok := c.Grupo(gid)
				if !ok {
					s.notFound(w, r)
					return
				}
				z.Grupo, txs, label = g, g.Cambios, vcodigo.ZoomGrupoTitulo(ctx, g)
			} else if len(txs) == 0 {
				s.notFound(w, r)
				return
			}
			z.Nivel, z.Sueltos = 3, gid == "sueltos"
			vm.Title = label + " · " + ref.Project.Name
			vm.Crumbs = append(vm.Crumbs, vbase.Crumb{Label: name, Href: z.Href(c.ID, "") + "#" + anchor}, vbase.Crumb{Label: label})
			var err error
			if vm.Rows, z.Pagina, z.Paginas, err = s.zoomRows(ctx, ref, st, txs, q.Get("p")); err != nil {
				s.fail(w, r, http.StatusInternalServerError, textos.CodigoVerNoHistoria.T(ctx), err.Error())
				return
			}
			vm.De = titleListed(ctx, s, ref.Project.ID, vm.Rows, histTx, histMotive)
		} else {
			vm.Crumbs = append(vm.Crumbs, vbase.Crumb{Label: name})
		}
	}
	s.render(w, r, http.StatusOK, vcodigo.HistoryPageView(vm))
}

// zoomRows son las filas de siempre de una página de txs, que van del más nuevo al más viejo.
func (s *Server) zoomRows(ctx context.Context, ref vbase.ProjectRef, st vbase.Status, txs []uint64, page string) ([]vcodigo.HistRow, int, int, error) {
	pages := max(1, (len(txs)+historyPage-1)/historyPage)
	n, err := strconv.Atoi(page)
	if err != nil {
		n = 1
	}
	n = min(max(n, 1), pages)
	part := txs[min((n-1)*historyPage, len(txs)):min(n*historyPage, len(txs))]
	wanted := make([]int64, len(part))
	for i, tx := range part {
		wanted[i] = int64(tx)
	}
	recs, err := s.records(ctx, ref.Project, wanted)
	if err != nil {
		return nil, 0, 0, err
	}
	rows := make([]vcodigo.HistRow, 0, len(wanted))
	for _, tx := range wanted {
		d, ok := recs[tx]
		if !ok {
			continue
		}
		row := vcodigo.HistRow{
			Tx: uint64(d.Tx), Agent: d.Agent, Motive: d.Motive, Task: d.Task, At: d.LandedAt.Time, Files: int(d.Files), GitAuthor: d.GitAuthor,
			State: st.StateOfCtx(ctx, indexRecord(d.Tx, d.Kind, d.OfTx, d.DeclaredAt)),
		}
		if d.OfTx != nil {
			row.RevertOf = uint64(*d.OfTx)
		}
		if d.Human != nil {
			row.Human = *d.Human
		}
		rows = append(rows, row)
	}
	s.signHist(ctx, ref.Project.ID, rows)
	s.fillGit(ctx, ref.Project, rows)
	return rows, n, pages, nil
}
