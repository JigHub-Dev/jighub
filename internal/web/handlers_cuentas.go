package web

import (
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"jighub/internal/accounts"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/md"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
)

// Aviso de una sola vez tras un formulario: viaja en una cookie corta (kind|texto en base64) y se borra al leerlo.
const flashCookie = "jighub_aviso"

func (s *Server) avisoSet(w http.ResponseWriter, kind, msg string) {
	// avisoTake descarta los largos: se recorta el texto, nunca el enlace que lo cierra.
	if text, link, ok := strings.Cut(msg, ui.FlashLinkSep); ok {
		if over := len(msg) - 400; over > 0 && len(text) > over+3 {
			msg = strings.ToValidUTF8(text[:len(text)-over-3], "") + "…" + ui.FlashLinkSep + link
		}
	} else {
		msg = clipFlash(msg)
	}
	v := base64.RawURLEncoding.EncodeToString([]byte(kind + "|" + msg))
	http.SetCookie(w, &http.Cookie{Name: flashCookie, Value: v, Path: "/", MaxAge: 60, HttpOnly: true, Secure: s.cfg.Secure(), SameSite: http.SameSiteLaxMode})
}

func (s *Server) avisoTake(w http.ResponseWriter, r *http.Request) (kind, msg string) {
	c, err := r.Cookie(flashCookie)
	if err != nil {
		return "", ""
	}
	http.SetCookie(w, &http.Cookie{Name: flashCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: s.cfg.Secure(), SameSite: http.SameSiteLaxMode})
	b, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil {
		return "", ""
	}
	k, m, ok := strings.Cut(string(b), "|")
	if !ok || len(m) > 400 {
		return "", ""
	}
	switch k {
	case "ok", "aviso", "peligro", "info":
		return k, m
	}
	return "", ""
}

// acctFn es una ruta que necesita una cuenta que ya entró.
type acctFn func(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller)

func (s *Server) acct(h acctFn) http.HandlerFunc {
	return s.needUser(func(w http.ResponseWriter, r *http.Request, u store.User) {
		h(w, r, u, accounts.Caller{Actor: authz.ActorOf(u), IP: clientIP(r)})
	})
}

// pageFor arma el Page de una pantalla de cuenta y recoge el aviso pendiente.
func (s *Server) pageFor(w http.ResponseWriter, r *http.Request, u store.User, title, active string, crumbs ...vbase.Crumb) vbase.Page {
	pg := vbase.Page{Title: title, User: &u, Active: active, Crumbs: crumbs}
	pg.FlashKind, pg.Flash = s.avisoTake(w, r)
	return pg
}

// done termina un formulario: con error deja un aviso de peligro, y siempre vuelve a `to` con un redirect 303.
func (s *Server) finish(w http.ResponseWriter, r *http.Request, to string, err error, okMsg string) {
	switch {
	case conv.IsHeld(err): // primeras.go
		s.answerHeld(w, r, err)
		return
	case err == nil:
		if okMsg != "" {
			s.avisoSet(w, "ok", okMsg)
		}
	case accounts.KindOf(err) == accounts.KindQuota:
		link := "/orgs"
		var ae *accounts.Error
		if errors.As(err, &ae) && ae.Quota != nil && ae.Quota.Installation { // sin enlace: en su cuenta no hay nada que arreglar
			s.avisoSet(w, "aviso", vbase.Capitalize(auth.Mensaje(r.Context(), err)))
			break
		}
		if errors.As(err, &ae) && ae.Quota != nil && ae.Quota.OrgSlug != "" {
			link = ae.Quota.BillingPath()
		}
		s.avisoSet(w, "aviso", auth.Mensaje(r.Context(), err)+ui.FlashLinkSep+link)
	case tope.RetryIn(err) > 0:
		// Un tope por tiempo no redirige: 429 con Retry-After. htmx no cambia la página, y lo escrito sigue en el formulario.
		tope.SetRetryAfter(w.Header(), tope.RetryIn(err))
		if conservado(r) {
			entered(w, "no")
		}
		s.fail(w, r, http.StatusTooManyRequests, textos.CuentasEntrarLimiteAlcanzado.T(r.Context()), vbase.Capitalize(auth.Mensaje(r.Context(), err)))
		return
	case isUserFacing(err):
		s.avisoSet(w, "peligro", auth.Mensaje(r.Context(), err))
	default:
		slog.Error("error en un formulario de cuentas", "ruta", r.URL.Path, "error", err)
		s.avisoSet(w, "peligro", textos.CuentasEntrarSinCompletar.T(r.Context()))
	}
	if err != nil && (htmxWrite(r) || conservado(r)) {
		w.Header().Set(rejectHeader, "1") // también los avisos que no son de «peligro», como un cupo
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

func isUserFacing(err error) bool {
	if accounts.KindOf(err) != 0 || errors.Is(err, md.ErrUnavailable) {
		return true
	}
	var es errString
	if errors.As(err, &es) {
		return true
	}
	for _, e := range []error{auth.ErrIdentityTaken, auth.ErrLastSignInMethod, auth.ErrSignupClosed, auth.ErrDomainNotAllowed, auth.ErrAccountDisabled, auth.ErrHandleUnavailable, auth.ErrSessionNotFound, auth.ErrNeedOwner, auth.ErrThrottled, auth.ErrFull} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

// noStore marca una respuesta que lleva un secreto para que nadie la guarde.
func noStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
}

// trim recorta los valores de un formulario.
func formVal(r *http.Request, k string) string { return strings.TrimSpace(r.PostFormValue(k)) }

func (s *Server) formOrFail(w http.ResponseWriter, r *http.Request) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		var big *http.MaxBytesError
		if errors.As(err, &big) {
			s.tooLarge(w, r)
			return false
		}
		s.fail(w, r, http.StatusBadRequest, textos.CuentasEntrarFormularioNo.T(r.Context()), textos.CuentasEntrarRecargaPagina.T(r.Context()))
		return false
	}
	return true
}

// tooLarge contesta a un envío que pasa del tope. Con htmx lo escrito sigue en el formulario (envio.go).
func (s *Server) tooLarge(w http.ResponseWriter, r *http.Request) {
	head, detail := textos.FormulariosWebGrande.T(r.Context()), textos.FormulariosWebAcortalo.T(r.Context())
	if wantsJSON(r) {
		s.writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": head + ". " + detail})
		return
	}
	s.fail(w, r, http.StatusRequestEntityTooLarge, head, detail)
}

// cuentasRoutes son las rutas que añaden otros archivos del área de identidad, empresa y nube: cada uno registra la suya con
// init() (cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) { ... })) y así no se toca esta lista.
var cuentasRoutes []func(s *Server, g, p *http.ServeMux)

// registerCuentas añade las rutas de cuentas, organizaciones y ajustes de proyecto a los mux del servidor.
func (s *Server) registerCuentas(g, p *http.ServeMux) {
	for _, add := range cuentasRoutes {
		add(s, g, p)
	}
	// entrada social e invitaciones
	g.HandleFunc("GET /entrar/{provider}", s.socialAsk)
	g.HandleFunc("POST /entrar/{provider}", s.socialStart)
	g.HandleFunc("GET /entrar/{provider}/retorno", s.onceReturn(s.socialCallback))
	g.HandleFunc("GET /invitacion/{token}", secretPage(s.inviteView))
	g.HandleFunc("POST /invitacion/{token}/con/{provider}", secretPage(s.socialStart))
	g.HandleFunc("POST /invitacion/{token}/correo", secretPage(s.inviteEmail))
	g.HandleFunc("POST /invitacion/{token}/codigo", secretPage(s.inviteCode))
	g.HandleFunc("POST /invitacion/{token}/inicio", secretPage(s.inviteBegin))
	g.HandleFunc("POST /invitacion/{token}/fin", secretPage(s.inviteFinish))
	g.HandleFunc("POST /invitacion/{token}/aceptar", secretPage(s.acct(s.inviteAccept)))

	// ajustes de la cuenta
	g.HandleFunc("GET /ajustes", s.needUser(func(w http.ResponseWriter, r *http.Request, _ store.User) {
		http.Redirect(w, r, "/ajustes/perfil", http.StatusSeeOther)
	}))
	g.HandleFunc("GET /ajustes/buscar", s.acct(s.acctSettingsSearch))
	g.HandleFunc("GET /orgs/{org}/ajustes/buscar", s.acct(s.orgSettingsSearch))
	g.HandleFunc("GET /ajustes/perfil", s.acct(s.profileView))
	g.HandleFunc("POST /ajustes/perfil", s.acct(s.profileSave))
	g.HandleFunc("GET /ajustes/seguridad", s.acct(s.securityView))
	g.HandleFunc("POST /ajustes/seguridad/passkey/inicio", s.acct(s.fresh(s.passkeyBegin)))
	g.HandleFunc("POST /ajustes/seguridad/passkey/fin", s.acct(s.fresh(s.passkeyFinish)))
	g.HandleFunc("POST /ajustes/seguridad/passkey/{id}/quitar", s.acct(s.fresh(s.passkeyRemove)))
	g.HandleFunc("POST /ajustes/seguridad/asegurar", s.acct(s.fresh(s.secureAccount)))
	g.HandleFunc("POST /ajustes/seguridad/vincular/{provider}", s.acct(s.socialLink))
	g.HandleFunc("POST /ajustes/seguridad/identidad/{id}/quitar", s.acct(s.fresh(s.identityRemove)))
	g.HandleFunc("GET /ajustes/tokens", s.acct(s.tokensView))
	g.HandleFunc("POST /ajustes/tokens", s.acct(s.fresh(s.tokenCreate)))
	g.HandleFunc("POST /ajustes/tokens/{id}/revocar", s.acct(s.tokenRevoke))
	g.HandleFunc("POST /ajustes/tokens/{id}/rotar", s.acct(s.fresh(s.tokenRotate)))
	g.HandleFunc("GET /ajustes/agentes", s.acct(s.agentsView))
	g.HandleFunc("GET /ajustes/conectar", s.acct(s.connectView))
	g.HandleFunc("POST /ajustes/agentes", s.acct(s.agentCreate))
	g.HandleFunc("GET /ajustes/agentes/{handle}", s.acct(s.agentView))
	g.HandleFunc("POST /ajustes/agentes/{handle}/perfil", s.acct(s.agentSave))
	g.HandleFunc("POST /ajustes/agentes/{handle}/estado", s.acct(s.agentToggle))
	g.HandleFunc("POST /ajustes/agentes/{handle}/tokens", s.acct(s.fresh(s.agentTokenCreate)))
	g.HandleFunc("POST /ajustes/agentes/{handle}/tokens/{id}/revocar", s.acct(s.agentTokenRevoke))
	g.HandleFunc("POST /ajustes/agentes/{handle}/tokens/{id}/rotar", s.acct(s.fresh(s.agentTokenRotate)))

	// organizaciones
	g.HandleFunc("GET /orgs", s.acct(s.orgsView))
	g.HandleFunc("POST /orgs", s.acct(s.orgCreate))
	g.HandleFunc("GET /orgs/{org}", s.acct(s.orgHome))
	g.HandleFunc("GET /orgs/{org}/proyectos", s.acct(s.orgProjects))
	g.HandleFunc("POST /orgs/{org}/proyectos", s.acct(s.orgProjectCreate))
	g.HandleFunc("GET /orgs/{org}/miembros", s.acct(s.orgMembers))
	g.HandleFunc("POST /orgs/{org}/ser-duena", s.acct(s.orgAnswerOwnership))
	g.HandleFunc("POST /orgs/{org}/en-mi-perfil", s.acct(s.orgOnProfile))
	g.HandleFunc("POST /orgs/{org}/mostrarme", s.acct(s.orgListingSave))
	g.HandleFunc("GET /orgs/{org}/versiones.atom", s.orgReleasesAtom)
	g.HandleFunc("GET /orgs/{org}/anuncios.atom", s.orgAnnouncementsAtom)                              // canales.go
	g.HandleFunc("GET /orgs/{org}/actividad.atom", s.visitorTurn(http.HandlerFunc(s.orgActivityAtom))) // canales.go
	g.HandleFunc("POST /orgs/{org}/miembros", s.acct(s.orgMemberAdd))
	g.HandleFunc("POST /orgs/{org}/miembros/{uid}/rol", s.acct(s.orgMemberRole))
	g.HandleFunc("POST /orgs/{org}/miembros/{uid}/quitar", s.acct(s.orgMemberRemove))
	g.HandleFunc("POST /orgs/{org}/miembros/{uid}/externo", s.acct(s.orgMemberToOutside))
	g.HandleFunc("POST /orgs/{org}/miembros/{uid}/vetar", s.acct(s.orgMemberVeto))
	g.HandleFunc("POST /orgs/{org}/invitaciones", s.acct(s.orgInviteCreate))
	g.HandleFunc("POST /orgs/{org}/invitaciones/{id}/revocar", s.acct(s.orgInviteRevoke))
	g.HandleFunc("POST /orgs/{org}/invitaciones/{id}/renovar", s.acct(s.orgInviteRenew))
	g.HandleFunc("GET /orgs/{org}/equipos", s.acct(s.orgTeams))
	g.HandleFunc("POST /orgs/{org}/equipos", s.acct(s.orgTeamCreate))
	g.HandleFunc("GET /orgs/{org}/equipos/{team}", s.acct(s.orgTeam))
	g.HandleFunc("POST /orgs/{org}/equipos/{team}/miembros", s.acct(s.orgTeamMemberAdd))
	g.HandleFunc("POST /orgs/{org}/equipos/{team}/miembros/{uid}/quitar", s.acct(s.orgTeamMemberRemove))
	g.HandleFunc("POST /orgs/{org}/equipos/{team}/salir", s.acct(s.orgTeamLeave))
	g.HandleFunc("POST /orgs/{org}/equipos/{team}/miembros/{uid}/vetar", s.acct(s.orgTeamMemberVeto))
	g.HandleFunc("POST /orgs/{org}/equipos/{team}/miembros/{uid}/mantenedor", s.acct(s.orgTeamMaintainer))
	g.HandleFunc("POST /orgs/{org}/equipos/{team}/peticiones", s.acct(s.orgTeamAsk))
	g.HandleFunc("POST /orgs/{org}/equipos/{team}/peticiones/anular", s.acct(s.orgTeamAskCancel))
	g.HandleFunc("POST /orgs/{org}/equipos/{team}/peticiones/{rid}/aceptar", s.acct(s.orgTeamAskAccept))
	g.HandleFunc("POST /orgs/{org}/equipos/{team}/peticiones/{rid}/rechazar", s.acct(s.orgTeamAskReject))
	g.HandleFunc("POST /orgs/{org}/equipos/{team}/borrar", s.acct(s.orgTeamDelete))
	g.HandleFunc("POST /orgs/{org}/equipos/{team}/editar", s.acct(s.orgTeamEdit))
	g.HandleFunc("POST /orgs/{org}/equipos/{team}/padre", s.acct(s.orgTeamParent))
	g.HandleFunc("POST /orgs/{org}/equipos/{team}/proveedor", s.acct(s.orgTeamProvider))
	g.HandleFunc("POST /orgs/{org}/equipos/{team}/reparto", s.acct(s.orgTeamReviewRule))
	g.HandleFunc("GET /orgs/{org}/agentes", s.acct(s.orgAgents))
	g.HandleFunc("POST /orgs/{org}/agentes", s.acct(s.orgAgentCreate))
	g.HandleFunc("GET /orgs/{org}/agentes/{handle}", s.acct(s.agentView))
	g.HandleFunc("POST /orgs/{org}/agentes/{handle}/perfil", s.acct(s.agentSave))
	g.HandleFunc("POST /orgs/{org}/agentes/{handle}/estado", s.acct(s.agentToggle))
	g.HandleFunc("POST /orgs/{org}/agentes/{handle}/tokens", s.acct(s.fresh(s.agentTokenCreate)))
	g.HandleFunc("POST /orgs/{org}/agentes/{handle}/tokens/{id}/revocar", s.acct(s.agentTokenRevoke))
	g.HandleFunc("POST /orgs/{org}/agentes/{handle}/tokens/{id}/rotar", s.acct(s.fresh(s.agentTokenRotate)))

	// ajustes de proyecto
	p.HandleFunc("GET /{org}/{proj}/enlace", s.project(s.jigLinkPage))
	p.HandleFunc("POST /{org}/{proj}/enlace", s.project(s.jigLinkDecide))
	p.HandleFunc("GET /{org}/{proj}/ajustes", s.project(s.projSettings))
	p.HandleFunc("GET /{org}/{proj}/ajustes/buscar", s.project(s.projSettingsSearch))
	p.HandleFunc("POST /{org}/{proj}/ajustes", s.project(s.projSettingsSave))
	p.HandleFunc("POST /{org}/{proj}/ajustes/visibilidad", s.project(s.projVisibility))
	p.HandleFunc("GET /{org}/{proj}/ajustes/acceso", s.project(s.projAccess))
	p.HandleFunc("POST /{org}/{proj}/ajustes/acceso/usuario", s.project(s.projAccessUser))
	p.HandleFunc("POST /{org}/{proj}/ajustes/acceso/enlaces", s.project(s.projLinkCreate))
	p.HandleFunc("POST /{org}/{proj}/ajustes/acceso/enlaces/{id}/revocar", s.project(s.projLinkRevoke))
	p.HandleFunc("POST /{org}/{proj}/ajustes/acceso/enlaces/{id}/renovar", s.project(s.projLinkRenew))
	p.HandleFunc("POST /{org}/{proj}/ajustes/acceso/equipo", s.project(s.projAccessTeam))
	p.HandleFunc("POST /{org}/{proj}/ajustes/acceso/{id}/quitar", s.project(s.projAccessRemove))
	p.HandleFunc("POST /{org}/{proj}/ajustes/acceso/{id}/caduca", s.project(s.projAccessExpiry))
	p.HandleFunc("POST /{org}/{proj}/dejar", s.project(s.projLeave))
}
