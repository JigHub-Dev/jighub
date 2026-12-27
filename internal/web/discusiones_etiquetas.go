package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/labels"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// Etiquetas en las discusiones (docs/COMUNIDAD-WEB.md): las mismas del proyecto que llevan los issues. Las pone y quita quien
// puede etiquetar issues (project.land); las ve quien puede ver la discusión.

// currentLabelName es el nombre de hoy de la etiqueta que name nombra: el suyo o, si se fusionó en otra, el de esa. Uno que
// ninguna lleva se devuelve como está y el filtro no encuentra nada.
func currentLabelName(all []labels.Label, name string) string {
	for _, l := range all {
		if strings.EqualFold(l.Name, name) {
			return l.Name
		}
	}
	for _, l := range all {
		if l.Is(name) {
			return l.Name
		}
	}
	return name
}

// loadDiscussionLabels completa la ficha con las etiquetas puestas y, para quien puede etiquetar, las que faltan por poner.
func (s *Server) loadDiscussionLabels(ctx context.Context, vm *vbase.DiscussionVM, u *store.User) error {
	p := convProject(vm.Ref)
	key := strconv.Itoa(int(vm.D.Number))
	canLabel := u != nil && s.can(ctx, u, authz.ProjectLand, vm.Ref)
	var applied map[string][]labels.Label
	var all []labels.Label
	if err := db.Juntas(ctx,
		func(ctx context.Context) (err error) {
			applied, err = s.labels.ForSubjects(ctx, p, "discussion", []string{key})
			return err
		},
		func(ctx context.Context) (err error) {
			if canLabel {
				all, err = s.labels.Effective(ctx, p)
			}
			return err
		},
	); err != nil {
		return err
	}
	vm.Labels, vm.CanLabel = applied[key], canLabel
	if !canLabel {
		return nil
	}
	have := map[uuid.UUID]bool{}
	for _, l := range vm.Labels {
		have[l.ID] = true
	}
	for _, l := range all {
		if !have[l.ID] {
			vm.Available = append(vm.Available, l)
		}
	}
	return nil
}

// usableDiscussionLabels son las etiquetas puestas a la discusión que el proyecto puede poner hoy: las que se le pasan al
// issue al convertirla. Una de la organización tapada por otra del proyecto no se puede volver a poner.
func (s *Server) usableDiscussionLabels(ctx context.Context, ref vbase.ProjectRef, number int32) ([]uuid.UUID, error) {
	p := convProject(ref)
	key := strconv.Itoa(int(number))
	applied, err := s.labels.ForSubjects(ctx, p, "discussion", []string{key})
	if err != nil || len(applied[key]) == 0 {
		return nil, err
	}
	all, err := s.labels.Effective(ctx, p)
	if err != nil {
		return nil, err
	}
	usable := map[uuid.UUID]bool{}
	for _, l := range all {
		usable[l.ID] = true
	}
	var out []uuid.UUID
	for _, l := range applied[key] {
		if usable[l.ID] {
			out = append(out, l.ID)
		}
	}
	return out, nil
}

func (s *Server) discussionLabel(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	d, _, ok := s.discussionOf(w, r, ref, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	to := ref.Base() + "/discusiones/" + strconv.Itoa(int(d.Number)) + "#etiquetas"
	id, err := uuid.Parse(r.PostFormValue("etiqueta"))
	if err != nil {
		s.finish(w, r, to, errString(textos.IssuesDDiscEligeEtiqueta.T(r.Context())), "")
		return
	}
	sub := discussionSubject(ref, d.Number)
	if r.PostFormValue("accion") == "quitar" {
		_, err = s.labels.Remove(r.Context(), sub, id, convActor(u))
	} else {
		_, err = s.labels.Apply(r.Context(), sub, id, convActor(u))
	}
	if s.overLimit(w, r, err) {
		return
	}
	if errors.Is(err, labels.ErrNotFound) {
		err = errString(vbase.Capitalize(idioma.Mensaje(r.Context(), err)) + ".")
	}
	s.finish(w, r, to, err, "")
}
