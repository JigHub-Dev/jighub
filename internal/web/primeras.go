package web

// Web de la cola de primera contribución retenida (conv/retencion.go; /ayuda/comunidad): la opción en la moderación
// del proyecto y la página «En espera», donde quien escribió ve lo suyo y quien mantiene (una persona) aprueba o rechaza.

import (
	"context"
	"errors"
	"net/http"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/primeras"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcomunidad"
)

func (s *Server) registerPrimeras(p *http.ServeMux) {
	p.HandleFunc("GET /{org}/{proj}/en-espera", s.project(s.heldList))
	p.HandleFunc("POST /{org}/{proj}/en-espera/{id}/aprobar", s.project(s.heldApprove))
	p.HandleFunc("POST /{org}/{proj}/en-espera/{id}/rechazar", s.project(s.heldReject))
	p.HandleFunc("POST /{org}/{proj}/moderacion/primera-contribucion", s.project(s.heldSetting))
}

func (s *Server) heldQueue() primeras.Queue {
	return primeras.Queue{Conv: s.conv, Issues: s.issues, Props: s.props, Com: s.com, Q: s.q}
}

func (s *Server) heldList(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	if u == nil {
		s.fail(w, r, http.StatusForbidden, textos.ComunidadPortalEsperaEntra.T(ctx), textos.ComunidadPortalEsperaSoloVen.T(ctx))
		return
	}
	vm := vcomunidad.FirstPostsVM{Base: ref.Base(), Moderator: s.canModerate(ctx, u, ref)}
	var authors []uuid.UUID // nil: todos
	if !vm.Moderator {
		_, family, _, err := s.conv.HeldFamily(ctx, u.ID)
		if err != nil || len(family) == 0 {
			s.logErr(r, err)
			s.fail(w, r, http.StatusInternalServerError, textos.ComunidadPortalEsperaNoCola.T(ctx), textos.ComunidadPortalEsperaRecarga.T(ctx))
			return
		}
		authors = family
	}
	items, err := s.conv.HeldList(ctx, ref.Project.ID, authors, "")
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.ComunidadPortalEsperaNoCola.T(ctx), textos.ComunidadPortalEsperaRecarga.T(ctx))
		return
	}
	q := s.heldQueue()
	for _, h := range items {
		row := vcomunidad.HeldRow{ID: h.ID.String(), Author: h.Author, Where: q.Where(h), Title: h.Title, Body: h.Body, State: h.State, Note: h.Note,
			DecidedBy: h.DecidedBy, At: h.CreatedAt}
		if hp := h.Extra.Proposal; hp != nil {
			row.Changes = hp.Changes
		}
		if path := q.Path(h); path != "" {
			row.Subject = ref.Base() + path
		}
		if h.State == conv.HeldPending {
			vm.Waiting = append(vm.Waiting, row)
			continue
		}
		vm.Done = append(vm.Done, row)
	}
	vm.Page = s.lite(w, r, ref, u, "comunidad", textos.ComunidadPortalEsperaTitulo.T(ctx), vbase.Crumb{Label: textos.ComunidadPortalEsperaTitulo.T(ctx)})
	w.Header().Set("Cache-Control", "no-store")
	s.render(w, r, http.StatusOK, vcomunidad.FirstPostsPage(vm))
}

// heldAction lee el proyecto y el id de una decisión: solo una persona que mantiene.
func (s *Server) heldAction(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) (uuid.UUID, bool) {
	if !s.modOnly(w, r, ref, u) || !s.formOrFail(w, r) {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return uuid.Nil, false
	}
	return id, true
}

func (s *Server) heldAudit(ctx context.Context, r *http.Request, ref vbase.ProjectRef, u *store.User, action string, detail map[string]any) {
	s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: action, ResourceKind: "project", ResourceID: ref.Project.ID.String(),
		Detail: detail, IP: clientIP(r)}.By(authz.ActorOf(*u)))
}

// heldErr deja pasar lo que quien modera puede entender; el resto es un fallo nuestro.
func heldErr(ctx context.Context, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, conv.ErrNotFound):
		return errString(textos.ComunidadPortalEsperaYaNoExiste.T(ctx))
	case errors.Is(err, community.ErrBlocked):
		return errString(textos.ComunidadPortalEsperaBloqueado.T(ctx))
	case errors.Is(err, conv.ErrBadThread), errors.Is(err, conv.ErrBadAnchor):
		return errString(textos.ComunidadPortalEsperaSinHilo.T(ctx))
	}
	if proposals.IsUserError(err) { // abrirla se comprueba otra vez: cupos, límites, rutas
		return errString(idioma.Mensaje(ctx, err))
	}
	return comErr(err)
}

func (s *Server) heldApprove(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	id, ok := s.heldAction(w, r, ref, u)
	if !ok {
		return
	}
	ctx := r.Context()
	_, err := s.heldQueue().Approve(ctx, ref.Project, ref.Org.Slug, id, u.ID)
	if err == nil {
		s.heldAudit(ctx, r, ref, u, "moderation.held.approve", map[string]any{"id": id.String()})
	}
	if conv.IsHeld(err) { // ya decidido: se cuenta y se queda en la cola
		err = errString(idioma.Mensaje(ctx, err))
	}
	s.finish(w, r, ref.Base()+"/en-espera", heldErr(ctx, err), textos.ComunidadPortalEsperaPublicado.T(ctx))
}

func (s *Server) heldReject(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	id, ok := s.heldAction(w, r, ref, u)
	if !ok {
		return
	}
	ctx := r.Context()
	err := s.conv.RejectHeld(ctx, ref.Project.ID, id, u.ID, formVal(r, "nota"))
	if err == nil {
		s.heldAudit(ctx, r, ref, u, "moderation.held.reject", map[string]any{"id": id.String()})
	}
	if conv.IsHeld(err) {
		err = errString(idioma.Mensaje(ctx, err))
	}
	s.finish(w, r, ref.Base()+"/en-espera", err, textos.ComunidadPortalEsperaRechazado.T(ctx))
}

func (s *Server) heldSetting(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if !s.modOnly(w, r, ref, u) || !s.formOrFail(w, r) {
		return
	}
	ctx := r.Context()
	on := formVal(r, "estado") == "encender"
	err := s.conv.SetHold(ctx, ref.Project.ID, u.ID, on)
	done := textos.ComunidadPortalEsperaNoRetiene.T(ctx)
	if _, org, oerr := s.conv.HoldEnabled(ctx, ref.Project.ID); oerr == nil && org {
		done = textos.ComunidadPortalEsperaQuitadoProyecto.T(ctx)
	}
	if on {
		done = textos.ComunidadPortalEsperaDesde.T(ctx)
	}
	if err == nil {
		s.heldAudit(ctx, r, ref, u, "moderation.held.setting", map[string]any{"puesto": on})
	}
	s.finish(w, r, ref.Base()+"/moderacion", err, done)
}

// orgHeldSetting pone o quita la retención en todos los proyectos de la organización: solo una persona que la dirige.
func (s *Server) orgHeldSetting(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, _, ok := s.loadOrg(w, r, c)
	if !ok || !s.orgModerator(w, r, c, org) || !s.formOrFail(w, r) {
		return
	}
	ctx := r.Context()
	on := formVal(r, "estado") == "encender"
	err := s.conv.SetOrgHold(ctx, org.ID, u.ID, on)
	done := textos.ComunidadPortalEsperaOrgNoRetiene.T(ctx)
	if on {
		done = textos.ComunidadPortalEsperaOrgDesde.T(ctx, org.Name)
	}
	if err == nil {
		s.audit.Log(ctx, audit.Event{OrgID: &org.ID, Action: "moderation.org.held.setting", ResourceKind: "organization", ResourceID: org.ID.String(),
			Detail: map[string]any{"puesto": on}, IP: clientIP(r)}.By(authz.ActorOf(u)))
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/moderacion", err, done)
}

// heldMessage es lo que se le dice a quien escribe cuando la cola dejó lo suyo en espera o no lo admitió.
func heldMessage(err error) string {
	return heldMessageIn(idioma.Con(context.Background(), string(idioma.ES)), err)
}

// heldMessageIn es heldMessage en el idioma de ctx.
func heldMessageIn(ctx context.Context, err error) string {
	msg := idioma.Mensaje(ctx, err)
	first, n := utf8.DecodeRuneInString(msg)
	return string(unicode.ToUpper(first)) + msg[n:] + "."
}

// answerHeld responde a una escritura que la cola dejó en espera o no admitió (conv.IsHeld).
func (s *Server) answerHeld(w http.ResponseWriter, r *http.Request, err error) {
	msg := heldMessageIn(r.Context(), err)
	if wantsJSON(r) {
		s.writeJSON(w, http.StatusConflict, map[string]string{"error": msg})
		return
	}
	var held *conv.HeldError
	if errors.As(err, &held) {
		s.avisoSet(w, "ok", msg)
		http.Redirect(w, r, held.Base+"/en-espera", http.StatusSeeOther)
		return
	}
	s.fail(w, r, http.StatusUnprocessableEntity, textos.ComunidadPortalEsperaNoSePublico.T(r.Context()), msg)
}
