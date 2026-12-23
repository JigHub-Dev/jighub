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
	"jighub/internal/labels"
	"jighub/internal/store"
)

func init() { auditLabels[audit.LabelMerged] = "Fusionó una etiqueta en otra" }

// LabelMergeVM es la página de fusión: sin Plan, se elige el destino; con Plan, se confirma.
type LabelMergeVM struct {
	Page
	From    labels.Label
	Targets []labels.Label
	Plan    *labels.Merge
	Error   string
}

// orgLabelSet es el juego por omisión de la organización del proyecto (vacío si no tiene uno propio).
func (s *Server) orgLabelSet(ctx context.Context, ref ProjectRef) ([]labels.Input, error) {
	d, err := accounts.NewProjectDefaultsOfOrg(ctx, s.q, ref.Org.ID)
	return d.Labels, err
}

func (s *Server) labelAddDefaults(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	set, err := s.orgLabelSet(ctx, ref)
	var added []string
	if err == nil {
		added, err = s.labels.AddMissing(ctx, convProject(ref), set)
	}
	switch {
	case err != nil:
		s.logErr(r, err)
		s.avisoSet(w, "peligro", "No se pudieron añadir todas las etiquetas. Vuelve a intentarlo.")
	case len(added) == 0:
		s.avisoSet(w, "aviso", "No faltaba ninguna etiqueta.")
	default:
		s.avisoSet(w, "ok", "Etiquetas añadidas: "+strings.Join(added, ", ")+".")
	}
	http.Redirect(w, r, ref.Base()+"/etiquetas", http.StatusSeeOther)
}

// mergeVM carga la página de fusión de la etiqueta {id}. Si no puede, ya respondió.
func (s *Server) mergeVM(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) (LabelMergeVM, bool) {
	ctx := r.Context()
	var vm LabelMergeVM
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return vm, false
	}
	list, err := s.labels.Effective(ctx, convProject(ref))
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las etiquetas", err.Error())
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
	vm.Page, err = s.dbPage(ctx, ref, u, "etiquetas", "Fusionar etiqueta", Crumb{Label: "Etiquetas", Href: ref.Base() + "/etiquetas"}, Crumb{Label: "Fusionar"})
	if err != nil {
		s.jigdFail(w, r, err)
		return vm, false
	}
	return vm, true
}

func (s *Server) labelMergePage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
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
	s.render(w, r, http.StatusOK, labelMergeView(vm))
}

func (s *Server) labelMerge(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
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
		vm.Plan, vm.Error = &plan, "No se cambió nada: marca la casilla para confirmar la fusión."
		s.render(w, r, http.StatusUnprocessableEntity, labelMergeView(vm))
		return
	}
	m, err := s.labels.Merge(ctx, p, vm.From.ID, into, seen, actorOf(&u), clientIP(r))
	if errors.Is(err, labels.ErrMergeConfirm) {
		vm.Plan, vm.Error = &m, "No se cambió nada: los usos cambiaron mientras confirmabas. Revisa el recuento de ahora."
		s.render(w, r, http.StatusConflict, labelMergeView(vm))
		return
	}
	if err != nil {
		s.mergeFail(w, r, ref, err)
		return
	}
	s.avisoSet(w, "ok", "«"+m.From.Name+"» se fusionó en «"+m.Into.Name+"» y ya no existe. "+countLabel(m.Issues, "issue", "issues")+" cambiaron de etiqueta.")
	to := ref.Base() + "/etiquetas"
	if m.Doubles.Issues > 0 {
		to += "?fusion=1&dobles=" + m.Into.ID.String()
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

func (s *Server) mergeFail(w http.ResponseWriter, r *http.Request, ref ProjectRef, err error) {
	switch {
	case errors.Is(err, labels.ErrNotFound):
		s.notFound(w, r)
	case errors.Is(err, labels.ErrMergeSame), errors.Is(err, labels.ErrMergeInherited), errors.Is(err, labels.ErrMergePeople):
		s.avisoSet(w, "peligro", "No se cambió nada: "+err.Error()+".")
		http.Redirect(w, r, ref.Base()+"/etiquetas", http.StatusSeeOther)
	default:
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos fusionar las etiquetas", "No se cambió nada. Vuelve a intentarlo.")
	}
}
