package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// Lo que pasa con el navegador cuando alguien pierde el permiso de un proyecto: no le queda copia de lo que no es público
// (sinGuardar) y la pestaña abierta se vacía (web/src/js/acceso.js pregunta en /acceso cuando se corta el flujo en vivo).

// sinGuardar pone `no-store` en todo lo que sale de un proyecto no público, diga lo que diga la ruta.
type sinGuardar struct {
	http.ResponseWriter
	sent bool
}

func (w *sinGuardar) prepare() {
	if w.sent {
		return
	}
	w.sent = true
	if h := w.Header(); !strings.Contains(h.Get("Cache-Control"), "no-store") {
		h.Set("Cache-Control", "no-store")
	}
}

func (w *sinGuardar) WriteHeader(code int) { w.prepare(); w.ResponseWriter.WriteHeader(code) }
func (w *sinGuardar) Write(b []byte) (int, error) {
	w.prepare()
	return w.ResponseWriter.Write(b)
}
func (w *sinGuardar) Flush() {
	w.prepare()
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
func (w *sinGuardar) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// accessHeader dice en /acceso por qué no se puede ver. Sin ella el navegador no toca nada: un 404 de un proxy o de una
// versión sin esta ruta no es una pérdida de permiso.
const accessHeader = "Jighub-Acceso"

const (
	accessGone  = "perdido" // con sesión válida, ya no puede verlo: se borra lo guardado
	accessLogin = "entrar"  // sin sesión, o la organización pide SSO o segundo factor: se tapa y se recarga, sin borrar
)

// projectAccess responde 204 a quien sigue viendo el proyecto y, a quien no, 404 con el motivo en accessHeader. No pasa por
// s.project, que responde igual a una sesión vencida que a un permiso quitado. Lo que no existe responde como lo ajeno.
// Un fallo de la base es 503 sin cabecera: no saber no es «perdido» (con ella el navegador borra lo guardado).
func (s *Server) projectAccess(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	allowed, why, err := s.accessOf(r)
	switch {
	case err != nil && clientGone(r.Context()):
		w.WriteHeader(statusClientGone)
	case err != nil:
		slog.ErrorContext(r.Context(), "no se pudo comprobar el acceso", "ruta", r.URL.Path, "error", err)
		w.WriteHeader(http.StatusServiceUnavailable)
	case allowed:
		w.WriteHeader(http.StatusNoContent)
	default:
		w.Header().Set(accessHeader, why)
		w.WriteHeader(http.StatusNotFound)
	}
}

// accessOf decide lo de /acceso sin confundir un error con un «no» (como hacen currentUser y canView).
func (s *Server) accessOf(r *http.Request) (allowed bool, why string, err error) {
	ctx := r.Context()
	var up *store.User
	if c, cerr := r.Cookie(auth.CookieName); cerr == nil {
		u, err := s.auth.UserFor(ctx, c.Value)
		switch {
		case err == nil:
			up = &u
		case !errors.Is(err, pgx.ErrNoRows):
			return false, "", err
		}
	}
	why = accessGone
	if up == nil {
		why = accessLogin
	}
	org, err := s.q.GetOrgBySlug(ctx, r.PathValue("org"))
	if errors.Is(err, pgx.ErrNoRows) {
		return false, why, nil
	}
	if err != nil {
		return false, "", err
	}
	ctx = rls.WithOrg(ctx, org.ID)
	blocked, err := s.needsLogin(ctx, org, actorOf(up))
	if err != nil {
		return false, "", err
	}
	if blocked {
		return false, accessLogin, nil
	}
	p, err := s.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: r.PathValue("proj")})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, why, nil
	}
	if err != nil {
		return false, "", err
	}
	d, err := s.authz.Decide(ctx, actorOf(up), authz.ProjectRead, authz.ProjectRes(p))
	if d.Reason == authz.NetworkBlocked {
		why = accessLogin // no se perdió el acceso: desde otra red vuelve, y no se borra lo guardado
	}
	return d.Allowed, why, err
}

// needsLogin dice si las políticas «exigir SSO» y «exigir 2FA o passkey» frenan a quien pide (las mismas que strongAuthWall).
func (s *Server) needsLogin(ctx context.Context, org store.Organization, actor authz.Actor) (bool, error) {
	if actor.IsAnonymous() {
		return false, nil
	}
	if org.RequireSso {
		if blocked, err := s.authz.SSOBlocked(ctx, actor, org.ID); err != nil || blocked {
			return blocked, err
		}
	}
	if org.SessionMaxHours > 0 {
		if blocked, err := s.authz.SessionTooOld(ctx, actor, org.ID); err != nil || blocked {
			return blocked, err
		}
	}
	if org.RequireStrongAuth {
		return s.authz.StrongAuthBlocked(ctx, actor, org.ID)
	}
	return false, nil
}

// accessLost es adonde va la pestaña que se quedó sin permiso. No nombra el proyecto: la puede abrir cualquiera.
func (s *Server) accessLost(w http.ResponseWriter, r *http.Request) {
	vm := s.errorVM(r, http.StatusForbidden, "Ya no tienes acceso a este proyecto",
		"Cambió el permiso o se cerró tu sesión, así que quitamos la página. Si no lo esperabas, habla con quien administra el proyecto.", "")
	if vm.User != nil {
		vm.Detail += " " + vbase.SignedInAs(vm.User.Handle)
	}
	s.renderError(w, r, vm)
}
