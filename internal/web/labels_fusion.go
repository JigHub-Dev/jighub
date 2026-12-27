package web

// Fusionar etiquetas y añadir las que falten del juego de la organización (docs/diseno/etiquetas-de-organizacion-y-fusion.md).
// Las reglas están en internal/labels/merge.go y defaults.go.

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/labels"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vtrabajo"
)

func init() { issuesImportarAudit(audit.LabelMerged, textos.IssuesIEtqAud) }

// orgLabelSet es el juego por omisión de la organización del proyecto (vacío si no tiene uno propio).
func (s *Server) orgLabelSet(ctx context.Context, ref vbase.ProjectRef) ([]labels.Input, error) {
	d, err := accounts.NewProjectDefaultsOfOrg(ctx, s.q, ref.Org.ID)
	return d.Labels, err
}

func (s *Server) labelAddDefaults(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	ctx := r.Context()
	set, err := s.orgLabelSet(ctx, ref)
	var added []string
	if err == nil {
		added, err = s.labels.AddMissing(ctx, convProject(ref), set)
	}
	switch {
	case err != nil:
		s.logErr(r, err)
		s.avisoSet(w, "peligro", textos.IssuesIEtqNoAnadidas.T(ctx))
	case len(added) == 0:
		s.avisoSet(w, "aviso", textos.IssuesIEtqNoFaltaba.T(ctx))
	default:
		s.avisoSet(w, "ok", textos.IssuesIEtqAnadidas.T(ctx, strings.Join(added, ", ")))
	}
	http.Redirect(w, r, ref.Base()+"/etiquetas", http.StatusSeeOther)
}

// mergeVM carga la página de fusión de la etiqueta {id}. Si no puede, ya respondió.
func (s *Server) mergeVM(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) (vtrabajo.LabelMergeVM, bool) {
	ctx := r.Context()
	var vm vtrabajo.LabelMergeVM
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return vm, false
	}
	list, err := s.labels.Effective(ctx, convProject(ref))
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.IssuesIEtqNoLeer.T(ctx), idioma.Mensaje(ctx, err))
		return vm, false
	}
	for _, l := range list {
		if l.ID == id {
			vm.From = l
		} else {
			vm.Targets = append(vm.Targets, l)
		}
	}
	if vm.From.ID == uuid.Nil || vm.From.Inherited {
		s.notFound(w, r)
		return vm, false
	}
	vm.Page, err = s.dbPage(ctx, ref, u, "etiquetas", textos.IssuesIEtqFusionarEtiqueta.T(ctx), vbase.Crumb{Label: textos.ComunEtiquetas.T(ctx), Href: ref.Base() + "/etiquetas"}, vbase.Crumb{Label: textos.IssuesIEtqFusionar.T(ctx)})
	if err != nil {
		s.jigdFail(w, r, err)
		return vm, false
	}
	return vm, true
}

func (s *Server) labelMergePage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	if !s.can(r.Context(), u, authz.ProjectSettings, ref) {
		s.deny(w, r, ref)
		return
	}
	vm, ok := s.mergeVM(w, r, ref, u)
	if !ok {
		return
	}
	if v := r.URL.Query().Get("en"); v != "" {
		into, err := uuid.Parse(v)
		if err != nil {
			s.notFound(w, r)
			return
		}
		plan, err := s.labels.PlanMerge(r.Context(), convProject(ref), vm.From.ID, into)
		if err != nil {
			s.mergeFail(w, r, ref, err)
			return
		}
		vm.Plan = &plan
	}
	s.render(w, r, http.StatusOK, vtrabajo.LabelMergeView(vm))
}

func (s *Server) labelMerge(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	into, err := uuid.Parse(r.FormValue("en"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	vm, ok := s.mergeVM(w, r, ref, &u)
	if !ok {
		return
	}
	ctx := r.Context()
	p := convProject(ref)
	seen, err := strconv.Atoi(r.FormValue("usos"))
	if err != nil || r.FormValue("confirmo") != "1" {
		plan, err := s.labels.PlanMerge(ctx, p, vm.From.ID, into)
		if err != nil {
			s.mergeFail(w, r, ref, err)
			return
		}
		vm.Plan, vm.Error = &plan, textos.IssuesIEtqMarca.T(ctx)
		s.render(w, r, http.StatusUnprocessableEntity, vtrabajo.LabelMergeView(vm))
		return
	}
	m, err := s.labels.Merge(ctx, p, vm.From.ID, into, seen, actorOf(&u), clientIP(r))
	if errors.Is(err, labels.ErrMergeConfirm) {
		vm.Plan, vm.Error = &m, textos.IssuesIEtqUsosCambiaron.T(ctx)
		s.render(w, r, http.StatusConflict, vtrabajo.LabelMergeView(vm))
		return
	}
	if err != nil {
		s.mergeFail(w, r, ref, err)
		return
	}
	s.avisoSet(w, "ok", textos.IssuesIEtqFusionada.T(ctx, m.From.Name, m.Into.Name, textos.IssuesIEtqIssuesCifra.T(ctx, m.Issues)))
	to := ref.Base() + "/etiquetas"
	if m.Doubles.Issues > 0 {
		to += "?fusion=1&dobles=" + m.Into.ID.String()
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

func (s *Server) mergeFail(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, err error) {
	switch {
	case errors.Is(err, labels.ErrNotFound):
		s.notFound(w, r)
	case errors.Is(err, labels.ErrMergeSame), errors.Is(err, labels.ErrMergeInherited), errors.Is(err, labels.ErrMergePeople):
		s.avisoSet(w, "peligro", textos.IssuesIEtqNoCambio.T(r.Context(), idioma.Mensaje(r.Context(), err)))
		http.Redirect(w, r, ref.Base()+"/etiquetas", http.StatusSeeOther)
	default:
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.IssuesIEtqNoFusionar.T(r.Context()), textos.IssuesIEtqNoCambioReintenta.T(r.Context()))
	}
}
