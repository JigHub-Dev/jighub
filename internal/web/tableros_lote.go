package web

import (
	"context"
	"net/http"
	"slices"
	"sort"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/boards"
	"jighub/internal/conv"
	"jighub/internal/store"
)

// Edición en bloque desde un tablero (docs/TABLEROS.md, «Cambiar varios a la vez»). El cambio lo hace boards.Service.BulkEdit,
// que comparte con la API.

// bulkOptionProjects son los proyectos de los que se leen sugerencias para los valores; con más, se escribe a mano.
const bulkOptionProjects = 20

// tbBulkVM es lo que la barra de «cambiar los marcados» necesita.
type tbBulkVM struct {
	Back string
	// Issues: entre los ítems a la vista hay issues de un proyecto donde quien mira puede cambiarlos.
	Issues     bool
	Labels     []string
	Milestones []string
	People     []string
}

// boardBulk arma la barra, o nil si no se puede marcar: sin permiso, tablero cerrado, sin ítems o en el cronograma.
func (s *Server) boardBulk(ctx context.Context, c *boardCtx, layout string, items []boards.Item, back string) *tbBulkVM {
	if !c.Edit || c.Board.Closed() || len(items) == 0 || layout == boards.LayoutRoadmap {
		return nil
	}
	vm := &tbBulkVM{Back: back}
	present := map[uuid.UUID]bool{}
	for _, it := range items {
		if !it.Draft {
			present[it.ProjectID] = true
		}
	}
	labels, miles, people := map[string]string{}, map[string]string{}, map[string]string{}
	add := func(m map[string]string, v string) { m[strings.ToLower(v)] = v }
	read := 0
	for _, p := range s.readableProjects(ctx, c) {
		if !present[p.ID] || p.ArchivedAt.Valid || !s.authz.Can(ctx, c.Actor, authz.ProjectLand, authz.ProjectRes(p)) {
			continue
		}
		vm.Issues = true
		if read++; read > bulkOptionProjects {
			break
		}
		// Las sugerencias son una ayuda: si algo no se lee, se escribe a mano.
		cp := conv.Project{ID: p.ID, OrgID: c.Org.ID, OrgSlug: c.Org.Slug, Slug: p.Slug}
		if ls, err := s.labels.Effective(ctx, cp); err == nil {
			for _, l := range ls {
				add(labels, l.Name)
			}
		}
		if ms, err := s.issues.Milestones(ctx, cp); err == nil {
			for _, m := range ms {
				if m.State == "open" {
					add(miles, m.Title)
				}
			}
		}
		if ps, err := s.issues.Candidates(ctx, cp); err == nil {
			for _, x := range ps {
				add(people, x.Name)
			}
		}
	}
	sorted := func(m map[string]string) []string {
		out := make([]string, 0, len(m))
		for _, v := range m {
			out = append(out, v)
		}
		sort.Slice(out, func(a, b int) bool { return strings.ToLower(out[a]) < strings.ToLower(out[b]) })
		return slices.Clip(out)
	}
	vm.Labels, vm.Milestones, vm.People = sorted(labels), sorted(miles), sorted(people)
	return vm
}

// itemsBulk aplica un cambio a los ítems marcados: i (id de ítem, repetido), accion y su valor.
func (s *Server) itemsBulk(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	_ = r.ParseForm()
	var ids []uuid.UUID
	for _, v := range r.PostForm["i"] {
		if id, err := uuid.Parse(v); err == nil {
			ids = append(ids, id)
		}
	}
	change := boards.BulkChange{Do: r.PostFormValue("accion")}
	if field, ok := strings.CutPrefix(change.Do, "campo-"); ok {
		change = boards.BulkChange{Do: boards.BulkField, Field: field, Value: r.PostFormValue("v-" + field)}
	} else {
		switch change.Do {
		case boards.BulkStatus:
			change.Value = r.PostFormValue("v-columna")
		case boards.BulkLabel, boards.BulkUnlabel:
			change.Value = r.PostFormValue("v-etiqueta")
		case boards.BulkMilestone:
			change.Value = r.PostFormValue("v-hito")
		case boards.BulkAssign, boards.BulkUnassign:
			change.Value = r.PostFormValue("v-persona")
		}
	}
	out, err := s.boards.svc.BulkEdit(r.Context(), c.Board, s.boardAccess(), c.Actor, c.conv(), ids, change)
	if err != nil {
		s.boardDone(w, r, c, err, "")
		return
	}
	for _, i := range out.Issues { // las páginas abiertas de esos issues se enteran
		s.pulse(ProjectRef{Org: c.Org, Project: store.Project{ID: i.ProjectID}}, "conversacion:issue", uint64(i.Number))
	}
	kind := "ok"
	if len(out.Failed) > 0 || out.Done == 0 {
		kind = "aviso"
	}
	s.avisoSet(w, kind, out.Summary())
	http.Redirect(w, r, s.boardBack(r, c), http.StatusSeeOther)
}
