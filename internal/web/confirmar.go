package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/obs"
	"jighub/internal/social"
	"jighub/internal/sso"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/twofactor"
	"jighub/internal/web/vistas/vbase"
)

// «Confirma que eres tú» (docs/CUENTAS-Y-PERMISOS.md). Por defecto no se pide: solo en lo que cambia cómo entra la persona,
// crea una credencial o no tiene vuelta atrás, además del SSO y de hacer administrador. La lista está en
// confirmar_rutas_test.go; pedirlo en algo nuevo hay que justificarlo allí. La ruta se envuelve con s.fresh, o el manejador
// llama a s.requireConfirmed cuando solo algunos de sus casos lo son. Cuánto dura lo decide internal/auth/confirmar.go.

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET "+vbase.ConfirmPath, s.acct(s.confirmView))
		g.HandleFunc("POST "+vbase.ConfirmPath, s.acct(s.confirmCode))
		g.HandleFunc("POST "+vbase.ConfirmPath+"/passkey/inicio", s.acct(s.confirmPasskeyBegin))
		g.HandleFunc("POST "+vbase.ConfirmPath+"/passkey/fin", s.acct(s.confirmPasskeyFinish))
		g.HandleFunc("GET "+vbase.ConfirmPath+"/proveedor/{identity}", s.acct(s.confirmProvider))
	})
	for k, v := range map[string]idioma.Texto{
		audit.Confirmed:     textos.CuentasRegistroAudConfirmed,
		audit.ConfirmFailed: textos.CuentasRegistroAudConfirmFailed,
	} {
		vbase.AuditText(k, v)
	}
}

// ---- la puerta ----

// fresh envuelve una ruta sensible.
func (s *Server) fresh(h acctFn) acctFn {
	return func(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
		if s.requireConfirmed(w, r, u) {
			h(w, r, u, c)
		}
	}
}

// requireConfirmed dice si la petición puede seguir. Si no, ya respondió con la forma de confirmar.
func (s *Server) requireConfirmed(w http.ResponseWriter, r *http.Request, u store.User) bool {
	ok, err := s.auth.Confirmed(r.Context(), u.ID, sessionToken(r))
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasEntrarSinComprobarTuya.T(r.Context()), textos.CuentasEntrarFalloMiraRegistro.T(r.Context()))
		return false
	}
	if !ok {
		s.askConfirm(w, r, u)
	}
	return ok
}

// askConfirm responde a una petición que necesita confirmación. A un GET lo manda a la pantalla y después vuelve. A un POST
// le enseña la pantalla con lo que la persona había escrito guardado en campos ocultos, para que lo envíe ella cuando haya
// confirmado: nada se reenvía solo ni viaja en la dirección.
func (s *Server) askConfirm(w http.ResponseWriter, r *http.Request, u store.User) {
	back := s.refererPath(r, "/ajustes/seguridad")
	switch {
	case wantsJSON(r):
		s.writeJSON(w, http.StatusForbidden, map[string]string{"error": textos.CuentasEntrarConfirmaAntes.T(r.Context()), "redirect": confirmURL(back)})
		return
	case r.Method != http.MethodPost:
		http.Redirect(w, r, confirmURL(r.URL.RequestURI()), http.StatusSeeOther)
		return
	}
	if !s.formOrFail(w, r) {
		return
	}
	vm := vbase.ConfirmVM{Return: back, Action: r.URL.RequestURI(), Fields: confirmFields(r.Context(), r.PostForm, "")}
	s.renderConfirm(w, r, u, http.StatusOK, vm)
}

// askConfirmThen manda a confirmar y luego volver a `to`, sin guardar nada de la petición (lo que sigue sale del sitio o se
// vuelve a elegir en esa pantalla).
func (s *Server) askConfirmThen(w http.ResponseWriter, r *http.Request, to string) {
	http.Redirect(w, r, confirmURL(to), http.StatusSeeOther)
}

// confirmedFor es requireConfirmed para esas rutas.
func (s *Server) confirmedFor(w http.ResponseWriter, r *http.Request, u store.User, back string) bool {
	ok, err := s.auth.Confirmed(r.Context(), u.ID, sessionToken(r))
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasEntrarSinComprobarTuya.T(r.Context()), textos.CuentasEntrarFalloMiraRegistro.T(r.Context()))
		return false
	}
	if !ok {
		s.askConfirmThen(w, r, back)
	}
	return ok
}

func confirmURL(back string) string { return vbase.ConfirmPath + "?volver=" + url.QueryEscape(back) }

// refererPath es la página de jighub desde la que se envió la petición.
func (s *Server) refererPath(r *http.Request, fallback string) string {
	ref, err := url.Parse(r.Referer())
	if err != nil || ref.Host == "" || ref.Scheme+"://"+ref.Host != s.origin {
		return fallback
	}
	return local(ref.RequestURI(), fallback)
}

// confirmSecrets son los campos de los formularios protegidos que llevan un secreto escrito a mano.
var confirmSecrets = map[string]idioma.Texto{"client_secret": textos.CuentasEntrarSecretoCliente, "token": textos.CuentasEntrarTokenAcceso,
	"token_destino": textos.CuentasEntrarTokenReceptor, "s3_secreto": textos.CuentasEntrarClaveCubo}

// confirmFields copia los campos de un formulario. Con prefix, solo los que lo llevan (y se les quita).
func confirmFields(ctx context.Context, form url.Values, prefix string) []vbase.ConfirmField {
	keys := make([]string, 0, len(form))
	for k := range form {
		if strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	var out []vbase.ConfirmField
	for _, k := range keys {
		for _, v := range form[k] {
			f := vbase.ConfirmField{Name: strings.TrimPrefix(k, prefix), Value: v}
			if label, ok := confirmSecrets[f.Name]; ok && v != "" {
				f.Value, f.Secret = "", label.T(ctx)
			}
			out = append(out, f)
		}
	}
	return out
}

// rotated entrega el token nuevo de una sesión recién confirmada: en la cookie de la respuesta y en la de esta misma
// petición, que todavía puede tener una pantalla que pintar.
func (s *Server) rotated(w http.ResponseWriter, r *http.Request, token string) {
	s.auth.SetCookie(w, auth.CookieName, token, auth.SessionTTL())
	cookies := r.Cookies()
	r.Header.Del("Cookie")
	for _, c := range cookies {
		if c.Name == auth.CookieName {
			c.Value = token
		}
		r.AddCookie(c)
	}
}

// ---- la pantalla ----

func (s *Server) renderConfirm(w http.ResponseWriter, r *http.Request, u store.User, status int, vm vbase.ConfirmVM) {
	noStore(w)
	vm.Page = s.pageFor(w, r, u, textos.CuentasEntrarConfirma.T(r.Context()), "ajustes", vbase.Crumb{Label: textos.ComunAjustes.T(r.Context()), Href: "/ajustes/perfil"}, vbase.Crumb{Label: textos.ComunConfirmar.T(r.Context())})
	if !vm.Done {
		var err error
		if vm.Method, err = s.auth.RequiredProof(r.Context(), u.ID); err != nil {
			s.fail(w, r, http.StatusInternalServerError, textos.CuentasEntrarSinLeerCuenta.T(r.Context()), textos.CuentasEntrarFalloMiraRegistro.T(r.Context()))
			return
		}
		if vm.Method == auth.ProofProvider {
			if vm.Providers, err = s.confirmProviders(r.Context(), u.ID, vm.Return); err != nil {
				slog.ErrorContext(r.Context(), "confirmar: no se pudieron leer las formas de entrar", "error", err)
				s.fail(w, r, http.StatusInternalServerError, textos.CuentasEntrarSinLeerCuenta.T(r.Context()), textos.CuentasEntrarFalloMiraRegistro.T(r.Context()))
				return
			}
		}
	}
	s.render(w, r, status, vbase.ConfirmPage(vm))
}

func (s *Server) confirmView(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	back := local(r.URL.Query().Get("volver"), "/ajustes/seguridad")
	ok, err := s.auth.Confirmed(r.Context(), u.ID, sessionToken(r))
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasEntrarSinComprobarTuya.T(r.Context()), textos.CuentasEntrarFalloMiraRegistro.T(r.Context()))
		return
	}
	if ok {
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	s.renderConfirm(w, r, u, http.StatusOK, vbase.ConfirmVM{Return: back})
}

// ---- con el código de dos pasos ----

func (s *Server) confirmCode(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	vm := vbase.ConfirmVM{Return: local(r.PostFormValue("volver"), "/ajustes/seguridad"), Action: local(r.PostFormValue("accion"), ""), Fields: append(confirmFields(r.Context(), r.PostForm, vbase.PendingPrefix), confirmFields(r.Context(), r.PostForm, vbase.SecretPrefix)...)}
	refuse := func(status int, msg string) {
		vm.Error = msg
		s.renderConfirm(w, r, u, status, vm)
	}
	ctx := r.Context()
	required, err := s.auth.RequiredProof(ctx, u.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasEntrarSinLeerCuenta.T(r.Context()), textos.CuentasEntrarFalloMiraRegistro.T(r.Context()))
		return
	}
	// Antes de mirar el código: con passkey no se admite, y probarlo gastaría un código de recuperación para nada.
	if !auth.ProofTOTP.Satisfies(required) {
		s.auth.ConfirmFailed(ctx, u, auth.ProofTOTP, "método más débil que el de la cuenta", c.IP) // idioma: no
		refuse(http.StatusForbidden, vbase.Capitalize(auth.Mensaje(ctx, auth.ErrWeakerProof))+".")
		return
	}
	if ip := clientIP(r); !s.codeLimit.allow(ip) {
		refuse(http.StatusTooManyRequests, overRate(w, r, s.codeLimit, ip, codeTries.T(r.Context())))
		return
	}
	method, err := s.twofactor.Verify(ctx, u, formVal(r, "codigo"), c.IP)
	if err != nil {
		status := http.StatusUnauthorized
		var locked *twofactor.LockedError
		if errors.As(err, &locked) {
			status = limitStatus(w, r, locked, http.StatusTooManyRequests)
			obs.CountRateLimited(obs.LimiterBloqueo)
		}
		if tfErr(ctx, err) == err { // un fallo nuestro: no se muestra el detalle
			refuse(http.StatusInternalServerError, textos.CuentasEntrarSinVerificar.T(ctx))
			return
		}
		s.auth.ConfirmFailed(ctx, u, auth.ProofTOTP, "código no válido", c.IP) // idioma: no
		refuse(status, vbase.Capitalize(auth.Mensaje(ctx, err)))
		return
	}
	token, err := s.auth.Confirm(ctx, u, sessionToken(r), auth.ProofTOTP, c.IP)
	if err != nil {
		s.finish(w, r, vm.Return, err, "")
		return
	}
	s.rotated(w, r, token)
	// /sso/… acaba en el proveedor: el CSP (form-action) corta esa salida tras un formulario, así que se sigue con un enlace.
	if vm.Action == "" && !strings.HasPrefix(vm.Return, "/sso/") {
		if method == twofactor.MethodRecovery {
			s.recoveryCodeNotice(w, r, u.ID)
		} else {
			s.avisoSet(w, "ok", textos.CuentasEntrarConfirmado.T(r.Context()))
		}
		http.Redirect(w, r, vm.Return, http.StatusSeeOther)
		return
	}
	vm.Done = true
	if method == twofactor.MethodRecovery {
		s.recoveryCodeNotice(w, r, u.ID) // la cookie, antes de escribir la respuesta
	}
	s.renderConfirm(w, r, u, http.StatusOK, vm)
}

// ---- con passkey ----

func (s *Server) confirmPasskeyBegin(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	if s.ownLimited(w, r, u) {
		return
	}
	id, assertion, err := s.auth.BeginConfirmPasskey(r.Context(), u.ID, sessionToken(r))
	if err != nil {
		msg := textos.CuentasEntrarSinPedirPasskey.T(r.Context())
		if errors.Is(err, auth.ErrSinPasskeys) {
			msg = auth.Mensaje(r.Context(), err)
		}
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg})
		return
	}
	s.auth.SetCookie(w, auth.CeremonyCookie, id.String(), 5*time.Minute)
	s.writeJSON(w, http.StatusOK, assertion)
}

func (s *Server) confirmPasskeyFinish(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if s.ownLimited(w, r, u) {
		return
	}
	id, err := s.ceremonyID(r)
	if err != nil {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": auth.Mensaje(r.Context(), err)})
		return
	}
	token, err := s.auth.FinishConfirmPasskey(r.Context(), id, u, sessionToken(r), c.IP, r)
	s.auth.SetCookie(w, auth.CeremonyCookie, "", -1)
	if err != nil {
		s.ceremonyFail(w, r, http.StatusUnauthorized, err, textos.CuentasEntrarPasskeySinTerminar.T(r.Context()))
		return
	}
	s.rotated(w, r, token)
	s.writeJSON(w, http.StatusOK, map[string]string{"redirect": local(r.URL.Query().Get("volver"), "/ajustes/seguridad")})
}

// ---- volviendo a entrar por el proveedor ----

// ssoConnectionOf devuelve la conexión activa (con su organización) de una identidad de SSO.
func (s *Server) ssoConnectionOf(ctx context.Context, provider string) (store.Organization, store.SsoConnection, bool) {
	raw, ok := strings.CutPrefix(provider, "sso:")
	id, err := uuid.Parse(raw)
	if !ok || err != nil {
		return store.Organization{}, store.SsoConnection{}, false
	}
	conn, err := s.q.GetSSOConnection(ctx, id)
	if err != nil || conn.State != "active" {
		return store.Organization{}, conn, false
	}
	if ok, err := s.auth.SSOAllowed(ctx, conn); err != nil || !ok {
		return store.Organization{}, conn, false
	}
	org, err := s.q.GetOrg(ctx, conn.OrgID)
	return org, conn, err == nil
}

// confirmIdentities son las identidades que puede ofrecer esta sesión. La ceñida a una organización, solo su SSO: las
// demás nombran otras organizaciones y cuentas de la persona.
func (s *Server) confirmIdentities(ctx context.Context, user uuid.UUID) ([]store.Identity, error) {
	ids, err := s.q.ListIdentities(ctx, user)
	ss, narrowed := authz.SSOSessionFrom(ctx)
	if err != nil || !narrowed || !ss.Narrow {
		return ids, err
	}
	return slices.DeleteFunc(ids, func(id store.Identity) bool {
		org, _, ok := s.ssoConnectionOf(ctx, id.Provider)
		return !ok || org.ID != ss.OrgID
	}), nil
}

// confirmProviders son las identidades de la cuenta con las que se puede volver a entrar ahora mismo.
func (s *Server) confirmProviders(ctx context.Context, user uuid.UUID, back string) ([]vbase.ConfirmProvider, error) {
	ids, err := s.confirmIdentities(ctx, user)
	if err != nil {
		return nil, err
	}
	var out []vbase.ConfirmProvider
	for _, id := range ids {
		label := ""
		if org, _, ok := s.ssoConnectionOf(ctx, id.Provider); ok {
			label = textos.CuentasEntrarSSODe.T(ctx, org.Name)
		} else if p, ok := s.social.Get(id.Provider); ok {
			label = p.Label()
			if id.Login != "" {
				label += " (" + id.Login + ")"
			}
		} else {
			continue
		}
		out = append(out, vbase.ConfirmProvider{Label: label, Href: vbase.ConfirmPath + "/proveedor/" + id.ID.String() + "?volver=" + url.QueryEscape(back)})
	}
	return out, nil
}

// confirmProvider manda a la persona a su proveedor. Es un GET (un formulario no puede salir del sitio con el CSP), así que
// solo se atiende si la navegación nace en jighub: un enlace puesto en otra web no debe confirmar la sesión de nadie.
func (s *Server) confirmProvider(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	back := local(r.URL.Query().Get("volver"), "/ajustes/seguridad")
	switch r.Header.Get("Sec-Fetch-Site") {
	case "", "same-origin", "none":
	default:
		http.Redirect(w, r, confirmURL(back), http.StatusSeeOther)
		return
	}
	if s.entryLimited(w, r) {
		return
	}
	ctx := r.Context()
	required, err := s.auth.RequiredProof(ctx, u.ID)
	if err != nil || !auth.ProofProvider.Satisfies(required) {
		s.auth.ConfirmFailed(ctx, u, auth.ProofProvider, "método más débil que el de la cuenta", c.IP) // idioma: no
		s.finish(w, r, confirmURL(back), auth.ErrWeakerProof, "")
		return
	}
	ids, err := s.confirmIdentities(ctx, u.ID)
	i := slices.IndexFunc(ids, func(id store.Identity) bool { return id.ID.String() == r.PathValue("identity") })
	if err != nil || i < 0 {
		s.notFound(w, r)
		return
	}
	identity := ids[i]
	st := social.NewState()
	st.Reauth = true
	d := auth.OAuthData{Provider: identity.Provider, State: st.State, Nonce: st.Nonce, Verifier: st.Verifier, LinkUser: &u.ID}
	var to string
	if org, conn, ok := s.ssoConnectionOf(ctx, identity.Provider); ok {
		d.Confirm = s.auth.NewProviderConfirm(sessionToken(r), identity.Subject, back, true)
		if conn.Protocol == "saml" {
			var cfg sso.SAMLConfig
			var ar sso.SAMLAuthRequest
			if cfg, err = s.accounts.SAMLConfig(conn, org.SsoRef); err == nil {
				cfg.ForceAuthn = true
				ar, err = sso.BuildSAMLRequest(cfg, st.State)
				d.Nonce, to = ar.ID, ar.URL
			}
		} else {
			var cfg sso.Config
			if cfg, err = s.accounts.SSOConfig(conn); err == nil {
				to, err = s.accounts.SSOClient().AuthURL(ctx, cfg, s.ssoRedirect(org), st)
			}
		}
	} else if p, ok := s.social.Get(identity.Provider); ok {
		d.Confirm = s.auth.NewProviderConfirm(sessionToken(r), identity.Subject, back, false)
		to, err = p.AuthURL(ctx, social.RedirectURL(s.cfg.BaseURL, p.Name()), st)
	} else {
		s.notFound(w, r)
		return
	}
	var id uuid.UUID
	if err == nil {
		id, err = s.auth.BeginOAuth(ctx, d)
	}
	if err != nil {
		s.fail(w, r, http.StatusBadGateway, textos.CuentasEntrarSinProveedor.T(r.Context()), textos.CuentasEntrarEnUnMomento.T(r.Context()))
		return
	}
	s.auth.SetCookie(w, auth.CeremonyCookie, id.String(), 10*time.Minute)
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// providerConfirmed cierra la vuelta de un proveedor ya verificada: confirma si es la misma identidad.
func (s *Server) providerConfirmed(w http.ResponseWriter, r *http.Request, u store.User, pc auth.ProviderConfirm, subject string, authTime time.Time) {
	back := local(pc.Return, "/ajustes/seguridad")
	token, err := s.auth.FinishProviderConfirm(r.Context(), u, sessionToken(r), pc, subject, authTime, clientIP(r))
	if err == nil {
		s.rotated(w, r, token)
	}
	switch {
	case errors.Is(err, auth.ErrProviderConfirm), errors.Is(err, auth.ErrWeakerProof):
		s.finish(w, r, confirmURL(back), errString(vbase.Capitalize(auth.Mensaje(r.Context(), err))+"."), "")
	case err != nil:
		s.finish(w, r, confirmURL(back), err, "")
	case strings.HasPrefix(back, "/sso/"):
		s.renderConfirm(w, r, u, http.StatusOK, vbase.ConfirmVM{Return: back, Done: true})
	default:
		s.avisoSet(w, "ok", textos.CuentasEntrarConfirmadoOtraVez.T(r.Context()))
		http.Redirect(w, r, back, http.StatusSeeOther)
	}
}

// socialConfirm es la vuelta de GitHub o Google cuando se estaba confirmando.
func (s *Server) socialConfirm(w http.ResponseWriter, r *http.Request, p social.Provider, d auth.OAuthData) {
	back := local(d.Confirm.Return, "/ajustes/seguridad")
	u, ok := s.currentUser(r)
	q := r.URL.Query()
	switch {
	case !ok || d.LinkUser == nil || u.ID != *d.LinkUser:
		s.loginFailed(w, r, p.Label(), errString(textos.CuentasEntrarConfirmaOtra.T(r.Context())))
		return
	case d.Provider != p.Name() || d.State == "" || q.Get("state") != d.State || q.Get("error") != "" || q.Get("code") == "":
		s.auth.ConfirmFailed(r.Context(), u, auth.ProofProvider, "respuesta del proveedor no válida", clientIP(r)) // idioma: no
		s.finish(w, r, confirmURL(back), errString(textos.CuentasEntrarNoConfirmo.T(r.Context(), p.Label())), "")
		return
	}
	prof, err := p.Profile(r.Context(), social.RedirectURL(s.cfg.BaseURL, p.Name()), q.Get("code"), social.State{State: d.State, Nonce: d.Nonce, Verifier: d.Verifier})
	if err != nil {
		s.auth.ConfirmFailed(r.Context(), u, auth.ProofProvider, "el proveedor no entregó el perfil", clientIP(r)) // idioma: no
		s.finish(w, r, confirmURL(back), errString(textos.CuentasEntrarSinConfirmarCon.T(r.Context(), p.Label())), "")
		return
	}
	s.providerConfirmed(w, r, u, *d.Confirm, prof.Subject, time.Time{})
}

// ownerChange dice si un cambio de miembros toca el cargo de dueño (la forma de traspasar una organización).
func (s *Server) ownerChange(ctx context.Context, orgID, user uuid.UUID, newRole authz.Role) bool {
	if newRole == authz.RoleOwner {
		return true
	}
	cur, err := s.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: orgID, UserID: user})
	return err == nil && authz.Role(cur) == authz.RoleOwner
}
