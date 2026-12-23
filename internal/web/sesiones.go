package web

import (
	"context"
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
)

// Ajustes → Sesiones y aviso de acceso nuevo (docs/CUENTAS-Y-PERMISOS.md, «Sesiones y accesos nuevos»).

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("GET /ajustes/sesiones", s.acct(s.sessionsView))
		g.HandleFunc("POST /ajustes/sesiones/cerrar-otras", s.acct(s.sessionsRevokeOthers))
		g.HandleFunc("POST /ajustes/sesiones/{id}/cerrar", s.acct(s.sessionRevoke))
	})
}

// clientOf es lo que jighub sabe de quien hace la petición: su user agent y su IP.
func clientOf(r *http.Request) auth.Client {
	return auth.Client{UserAgent: r.UserAgent(), IP: clientIP(r)}
}

// sessionToken es el token de la sesión de esta petición ("" si no hay cookie).
func sessionToken(r *http.Request) string {
	if c, err := r.Cookie(auth.CookieName); err == nil {
		return c.Value
	}
	return ""
}

func (s *Server) sessionsView(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	ctx := r.Context()
	vm := vcuentas.SessionsVM{Page: s.pageFor(w, r, u, "Sesiones", "ajustes", vbase.Crumb{Label: "Ajustes", Href: "/ajustes/perfil"}, vbase.Crumb{Label: "Sesiones"})}
	list, err := s.auth.ListSessions(ctx, u.ID, sessionToken(r))
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus sesiones", err.Error())
		return
	}
	for _, x := range list {
		vm.Sessions = append(vm.Sessions, vcuentas.SessionRow{
			ID: x.ID.String(), Device: x.Device, IP: x.IP, LastIP: x.LastIP, Created: x.Created, LastSeen: x.LastSeen,
			Current: x.Current, New: x.NewDevice,
		})
		if !x.Current {
			vm.Others++
		}
		if x.NewDevice {
			vm.NewCount++
		}
	}
	if vm.Owned, err = s.auth.Revocable(ctx, u.ID); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus tokens y máquinas", err.Error())
		return
	}
	if vm.Devices, err = s.deviceGroups(ctx, s.devicesViewer(r, c)); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus máquinas y tokens", err.Error())
		return
	}
	// Al abrir esta pantalla desde jighub los accesos nuevos quedan vistos y el aviso del shell deja de salir. Por un enlace de
	// fuera, no: ese aviso es de seguridad.
	if clickedInside(r) {
		if err := s.auth.MarkAlertsSeen(ctx, u.ID); err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos marcar los avisos como vistos", err.Error())
			return
		}
	}
	noStore(w)
	s.render(w, r, http.StatusOK, vcuentas.SessionsPage(vm))
}

func (s *Server) sessionRevoke(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.finish(w, r, "/ajustes/sesiones", auth.ErrSessionNotFound, "")
		return
	}
	token := sessionToken(r)
	wasCurrent, err := s.auth.RevokeSession(r.Context(), u.ID, id, token, c.IP)
	switch {
	case err != nil:
		s.finish(w, r, "/ajustes/sesiones", err, "")
	case wasCurrent: // cerrar la propia sesión es salir
		s.auth.SetCookie(w, auth.CookieName, "", -1)
		http.Redirect(w, r, "/entrar", http.StatusSeeOther)
	default:
		s.finish(w, r, "/ajustes/sesiones", nil, "Sesión cerrada.")
	}
}

func (s *Server) sessionsRevokeOthers(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	s.secureAccountAndReport(w, r, u, c, "/ajustes/sesiones", nil)
}

// secureAccount es «Asegurar la cuenta» de Ajustes → Seguridad: lo de cerrar las demás sesiones y, si se elige, quitar una passkey.
func (s *Server) secureAccount(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	var passkey []byte
	if v := formVal(r, "passkey"); v != "" {
		raw, err := base64.RawURLEncoding.DecodeString(v)
		if err != nil {
			s.notFound(w, r)
			return
		}
		passkey = raw
	}
	s.secureAccountAndReport(w, r, u, c, "/ajustes/seguridad", passkey)
}

func (s *Server) secureAccountAndReport(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, back string, passkey []byte) {
	revoke := formVal(r, "revocar") != ""
	res, err := s.auth.SecureAccount(r.Context(), u.ID, auth.Securing{Current: sessionToken(r), IP: c.IP, Revoke: revoke, Passkey: passkey})
	if err == nil {
		s.accounts.NotifyRevokedRunners(r.Context(), res.Gone, "revocado en jighub por su dueña")
	}
	s.finish(w, r, back, err, securedText(res, revoke, passkey != nil))
}

// securedText dice qué se cortó.
func securedText(res auth.Secured, revoke, passkey bool) string {
	var parts []string
	if passkey {
		parts = append(parts, "Passkey quitada.")
	}
	switch {
	case res.Sessions == 0:
		parts = append(parts, "No había otras sesiones abiertas.")
	case res.Sessions == 1:
		parts = append(parts, "Se cerró 1 sesión.")
	default:
		parts = append(parts, "Se cerraron "+strconv.FormatInt(res.Sessions, 10)+" sesiones.")
	}
	switch {
	case !revoke:
	case res.Total() == 0:
		parts = append(parts, "No había tokens, máquinas ni aplicaciones que revocar.")
	default:
		parts = append(parts, "Revocado: "+vcuentas.OwnedText(res.Owned)+".")
	}
	return strings.Join(parts, " ")
}

// ---- aviso de acceso nuevo en el shell ----

// withLoginAlerts pone en el contexto los avisos de acceso nuevo que la persona no ha visto, para el banner del shell. No sale
// en la sesión que originó el aviso: quien acaba de entrar desde el dispositivo nuevo no necesita que se lo digan.
func (s *Server) withLoginAlerts(r *http.Request) *http.Request {
	u, ok := s.currentUser(r)
	if !ok || authz.Narrowed(r.Context(), u.ID) { // los accesos a la cuenta no se cuentan a una sesión de una organización
		return r
	}
	alerts, err := s.auth.PendingAlerts(r.Context(), u.ID, sessionToken(r))
	if err != nil || len(alerts) == 0 {
		return r
	}
	return r.WithContext(context.WithValue(r.Context(), vbase.CtxLoginAlerts{}, alerts))
}
