package web

// Seguir las discusiones de una categoría o de una etiqueta, desde la lista o desde una discusión (conv/discusiones_temas.go).

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"jighub/internal/conv"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	// Es de quien llama y no cambia el proyecto: vale también archivado.
	archivedWrites = append(archivedWrites, "POST /{org}/{proj}/discusiones-seguir")
}

// discussionFollowTopic: campos categoria (su dirección) o etiqueta (su nombre), accion = seguir | dejar y discusion (para
// volver a ella).
func (s *Server) discussionFollowTopic(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	if !ref.Project.DiscussionsOn {
		s.notFound(w, r)
		return
	}
	if !s.formOrFail(w, r) {
		return
	}
	slug, on := r.PostFormValue("categoria"), r.PostFormValue("accion") != "dejar"
	if label := r.PostFormValue("etiqueta"); label != "" {
		s.discussionFollowLabel(w, r, ref, u, label, on)
		return
	}
	name, err := s.conv.FollowCategory(r.Context(), ref.Project.ID, slug, u.ID, on)
	if errors.Is(err, conv.ErrNoTopic) {
		s.notFound(w, r)
		return
	}
	msg := textos.IssuesDDiscFlashSigueCat.T(r.Context(), name)
	if !on {
		msg = textos.IssuesDDiscFlashDejaCat.T(r.Context(), name)
	}
	s.finish(w, r, followBack(r, ref, "categoria", slug), err, msg)
}

func (s *Server) discussionFollowLabel(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User, name string, on bool) {
	ctx := r.Context()
	to := followBack(r, ref, "etiqueta", name)
	if !on {
		s.finish(w, r, to, s.conv.UnfollowLabel(ctx, ref.Project.ID, u.ID, name), textos.IssuesDDiscFlashDejaEtq.T(ctx, name))
		return
	}
	all, err := s.labels.Effective(ctx, convProject(ref))
	if err != nil {
		s.finish(w, r, to, err, "")
		return
	}
	for _, l := range all {
		if strings.EqualFold(l.Name, name) {
			s.finish(w, r, to, s.conv.FollowLabel(ctx, ref.Project.ID, l.ID, u.ID), textos.IssuesDDiscFlashSigueEtq.T(ctx, l.Name))
			return
		}
	}
	s.notFound(w, r)
}

// followBack es a dónde se vuelve: a la discusión desde la que se pidió o a la lista filtrada por eso.
func followBack(r *http.Request, ref vbase.ProjectRef, param, value string) string {
	if n, err := strconv.Atoi(r.PostFormValue("discusion")); err == nil && n > 0 {
		return ref.Base() + "/discusiones/" + strconv.Itoa(n) + "#avisos"
	}
	return ref.Base() + "/discusiones?" + param + "=" + url.QueryEscape(value)
}
