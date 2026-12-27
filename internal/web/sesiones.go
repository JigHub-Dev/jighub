package web

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/aparatos"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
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
	vm := vcuentas.SessionsVM{Page: s.pageFor(w, r, u, textos.CuentasEntrarSesiones.T(ctx), "ajustes", vbase.Crumb{Label: textos.ComunAjustes.T(ctx), Href: "/ajustes/perfil"}, vbase.Crumb{Label: textos.CuentasEntrarSesiones.T(ctx)})}
	list, err := s.auth.ListSessions(ctx, u.ID, sessionToken(r))
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasEntrarSinLeerSesiones.T(ctx), auth.Mensaje(ctx, err))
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
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasEntrarSinLeerTokensMaq.T(ctx), auth.Mensaje(ctx, err))
		return
	}
	if vm.Devices, err = s.deviceGroups(ctx, s.devicesViewer(r, c)); err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasEntrarSinLeerMaqTokens.T(ctx), auth.Mensaje(ctx, err))
		return
	}
	if err := s.sessionsExtras(r, c, u, &vm); err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasEntrarSinLeerMaqTokens.T(ctx), auth.Mensaje(ctx, err))
		return
	}
	// Al abrir esta pantalla desde jighub los accesos nuevos quedan vistos y el aviso del shell deja de salir. Por un enlace de
	// fuera, no: ese aviso es de seguridad.
	if clickedInside(r) {
		if err := s.auth.MarkAlertsSeen(ctx, u.ID); err != nil {
			s.fail(w, r, http.StatusInternalServerError, textos.CuentasEntrarSinMarcarAvisos.T(ctx), auth.Mensaje(ctx, err))
			return
		}
	}
	noStore(w)
	s.render(w, r, http.StatusOK, vcuentas.SessionsPage(vm))
}

// sessionsExtras es lo que se puede quitar además de las sesiones y lo cerrado hace poco.
func (s *Server) sessionsExtras(r *http.Request, c accounts.Caller, u store.User, vm *vcuentas.SessionsVM) error {
	ctx := r.Context()
	creds, err := s.q.ListCredentials(ctx, u.ID)
	if err != nil {
		return err
	}
	ids, err := s.q.ListIdentities(ctx, u.ID)
	if err != nil {
		return err
	}
	if len(creds) > 0 && len(creds)+len(ids) > 1 {
		for _, cr := range creds {
			vm.Passkeys = append(vm.Passkeys, vcuentas.PasskeyRow{ID: base64.RawURLEncoding.EncodeToString(cr.CredentialID), Name: cr.Name, Created: cr.CreatedAt.Time, LastUsed: cr.LastUsedAt.Time})
		}
	}
	vm.OnlyPasskey = len(creds) == 1 && len(ids) == 0
	vm.Closed, err = aparatos.New(s.pool, s.authz).Past(ctx, s.devicesViewer(r, c), nil)
	if errors.Is(err, aparatos.ErrForbidden) {
		return nil
	}
	return err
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
		s.finish(w, r, "/ajustes/sesiones", nil, textos.CuentasEntrarSesionCerrada.T(r.Context()))
	}
}

func (s *Server) sessionsRevokeOthers(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	passkey, ok := s.passkeyToRemove(w, r)
	// Quitar una forma de entrar pide confirmar la identidad, como en Ajustes → Seguridad; solo cerrar, no.
	if !ok || passkey != nil && !s.requireConfirmed(w, r, u) {
		return
	}
	s.secureAccountAndReport(w, r, u, c, "/ajustes/sesiones", passkey)
}

// secureAccount es «Asegurar la cuenta» de Ajustes → Seguridad: lo de cerrar las demás sesiones y, si se elige, quitar una passkey.
func (s *Server) secureAccount(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	passkey, ok := s.passkeyToRemove(w, r)
	if !ok {
		return
	}
	s.secureAccountAndReport(w, r, u, c, "/ajustes/seguridad", passkey)
}

// passkeyToRemove lee la passkey elegida en el formulario; nil, ninguna. false: ya respondió.
func (s *Server) passkeyToRemove(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	v := formVal(r, "passkey")
	if v == "" {
		return nil, true
	}
	raw, err := base64.RawURLEncoding.DecodeString(v)
	if err != nil {
		s.notFound(w, r)
		return nil, false
	}
	return raw, true
}

func (s *Server) secureAccountAndReport(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, back string, passkey []byte) {
	revoke := formVal(r, "revocar") != ""
	res, err := s.auth.SecureAccount(r.Context(), u.ID, auth.Securing{Current: sessionToken(r), IP: c.IP, Revoke: revoke, Passkey: passkey})
	if err == nil {
		s.accounts.NotifyRevokedRunners(r.Context(), res.Gone, "revocado en jighub por su dueña") // idioma: no
	}
	s.finish(w, r, back, err, securedText(r.Context(), res, revoke, passkey != nil)+ui.FlashLinkSep+"/ajustes/registro")
}

// securedText dice qué se cortó.
func securedText(ctx context.Context, res auth.Secured, revoke, passkey bool) string {
	var parts []string
	if passkey {
		parts = append(parts, textos.CuentasEntrarPasskeyQuitada.T(ctx))
	}
	switch {
	case res.Sessions == 0:
		parts = append(parts, textos.CuentasEntrarSinOtrasSesiones.T(ctx))
	default:
		parts = append(parts, textos.CuentasEntrarSesionesCerradas.T(ctx, int(res.Sessions)))
	}
	switch {
	case !revoke:
		parts = append(parts, textos.CuentasCortarSigueAbierto.T(ctx))
	case res.Total() == 0:
		parts = append(parts, textos.CuentasEntrarNadaQueRevocar.T(ctx))
	default:
		parts = append(parts, textos.CuentasEntrarRevocado.T(ctx, vcuentas.OwnedText(ctx, res.Owned)))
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
