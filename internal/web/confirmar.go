package web

import (
	"context"
	"errors"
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
	"jighub/internal/obs"
	"jighub/internal/social"
	"jighub/internal/sso"
	"jighub/internal/store"
	"jighub/internal/twofactor"
)

// «Confirma que eres tú» (docs/CUENTAS-Y-PERMISOS.md). Es la única comprobación previa a un cambio sensible: la ruta se
// envuelve con s.fresh, o el manejador llama a s.requireConfirmed cuando solo algunos de sus casos lo son. La decisión
// (10 minutos, lo más fuerte que tenga la cuenta) vive en internal/auth/confirmar.go.

const confirmPath = "/ajustes/confirmar"

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET "+confirmPath, s.acct(s.confirmView))
		g.HandleFunc("POST "+confirmPath, s.acct(s.confirmCode))
		g.HandleFunc("POST "+confirmPath+"/passkey/inicio", s.acct(s.confirmPasskeyBegin))
		g.HandleFunc("POST "+confirmPath+"/passkey/fin", s.acct(s.confirmPasskeyFinish))
		g.HandleFunc("GET "+confirmPath+"/proveedor/{identity}", s.acct(s.confirmProvider))
	})
	for k, v := range map[string]string{
		audit.Confirmed:     "Confirmó que es quien dice ser antes de un cambio sensible",
		audit.ConfirmFailed: "No se pudo confirmar su identidad",
	} {
		auditLabels[k] = v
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
		s.fail(w, r, http.StatusInternalServerError, "No pudimos comprobar tu sesión", "Es un fallo nuestro; mira el registro del servidor.")
		return false
	}
	if !ok {
		s.askConfirm(w, r, u)
	}
	return ok
}

// confirmedPublic pide confirmar si el formulario deja un proyecto público (expone el código); hacerlo privado o interno, no.
func (s *Server) confirmedPublic(w http.ResponseWriter, r *http.Request, u store.User) bool {
	return formVal(r, "visibilidad") != authz.VisPublic || s.requireConfirmed(w, r, u)
}

// askConfirm responde a una petición que necesita confirmación. A un GET lo manda a la pantalla y después vuelve. A un POST
// le enseña la pantalla con lo que la persona había escrito guardado en campos ocultos, para que lo envíe ella cuando haya
// confirmado: nada se reenvía solo ni viaja en la dirección.
func (s *Server) askConfirm(w http.ResponseWriter, r *http.Request, u store.User) {
	back := s.refererPath(r, "/ajustes/seguridad")
	switch {
	case wantsJSON(r):
		s.writeJSON(w, http.StatusForbidden, map[string]string{"error": "Confirma que eres tú antes de seguir.", "redirect": confirmURL(back)})
		return
	case r.Method != http.MethodPost:
		http.Redirect(w, r, confirmURL(r.URL.RequestURI()), http.StatusSeeOther)
		return
	}
	if !s.formOrFail(w, r) {
		return
	}
	vm := ConfirmVM{Return: back, Action: r.URL.RequestURI(), Fields: confirmFields(r.PostForm, "")}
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
		s.fail(w, r, http.StatusInternalServerError, "No pudimos comprobar tu sesión", "Es un fallo nuestro; mira el registro del servidor.")
		return false
	}
	if !ok {
		s.askConfirmThen(w, r, back)
	}
	return ok
}

func confirmURL(back string) string { return confirmPath + "?volver=" + url.QueryEscape(back) }

// confirmPasskeyFinURL es la ruta que termina la confirmación con passkey, con la página a la que volver.
func confirmPasskeyFinURL(back string) string {
	return confirmPath + "/passkey/fin?volver=" + url.QueryEscape(back)
}

// refererPath es la página de jighub desde la que se envió la petición.
func (s *Server) refererPath(r *http.Request, fallback string) string {
	ref, err := url.Parse(r.Referer())
	if err != nil || ref.Host == "" || ref.Scheme+"://"+ref.Host != s.origin {
		return fallback
	}
	return local(ref.RequestURI(), fallback)
}

// ConfirmField es un campo que la persona había enviado.
type ConfirmField struct {
	Name, Value string
	Secret      string // etiqueta de un secreto: no se copia a la página y se vuelve a escribir al enviar
}

// confirmSecrets son los campos de los formularios protegidos que llevan un secreto escrito a mano.
var confirmSecrets = map[string]string{"client_secret": "Secreto del cliente", "token": "Token de acceso",
	"token_destino": "Token del receptor", "s3_secreto": "Clave secreta del cubo"}

// confirmFields copia los campos de un formulario. Con prefix, solo los que lo llevan (y se les quita).
func confirmFields(form url.Values, prefix string) []ConfirmField {
	keys := make([]string, 0, len(form))
	for k := range form {
		if strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	var out []ConfirmField
	for _, k := range keys {
		for _, v := range form[k] {
			f := ConfirmField{Name: strings.TrimPrefix(k, prefix), Value: v}
			if label := confirmSecrets[f.Name]; label != "" && v != "" {
				f.Value, f.Secret = "", label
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

// pendingPrefix separa, en el formulario del código, lo que se va a enviar después de los campos propios; de un secreto solo
// pasa el nombre, con secretPrefix.
const (
	pendingPrefix = "c."
	secretPrefix  = "s."
)

// ConfirmVM es la pantalla «Confirma que eres tú».
type ConfirmVM struct {
	Page
	Method    auth.Proof
	Return    string
	Action    string // POST pendiente; vacío si solo hay que volver
	Fields    []ConfirmField
	Providers []ConfirmProvider
	Error     string
	Done      bool // ya se confirmó: queda seguir
}

// ConfirmProvider es una identidad de la cuenta con la que volver a entrar.
type ConfirmProvider struct{ Label, Href string }

func (s *Server) renderConfirm(w http.ResponseWriter, r *http.Request, u store.User, status int, vm ConfirmVM) {
	noStore(w)
	vm.Page = s.pageFor(w, r, u, "Confirma que eres tú", "ajustes", Crumb{Label: "Ajustes", Href: "/ajustes/perfil"}, Crumb{Label: "Confirmar"})
	if !vm.Done {
		var err error
		if vm.Method, err = s.auth.RequiredProof(r.Context(), u.ID); err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tu cuenta", "Es un fallo nuestro; mira el registro del servidor.")
			return
		}
		if vm.Method == auth.ProofProvider {
			vm.Providers = s.confirmProviders(r.Context(), u.ID, vm.Return)
		}
	}
	s.render(w, r, status, confirmPage(vm))
}

func (s *Server) confirmView(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	back := local(r.URL.Query().Get("volver"), "/ajustes/seguridad")
	ok, err := s.auth.Confirmed(r.Context(), u.ID, sessionToken(r))
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos comprobar tu sesión", "Es un fallo nuestro; mira el registro del servidor.")
		return
	}
	if ok {
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	s.renderConfirm(w, r, u, http.StatusOK, ConfirmVM{Return: back})
}

// ---- con el código de dos pasos ----

func (s *Server) confirmCode(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	vm := ConfirmVM{Return: local(r.PostFormValue("volver"), "/ajustes/seguridad"), Action: local(r.PostFormValue("accion"), ""), Fields: append(confirmFields(r.PostForm, pendingPrefix), confirmFields(r.PostForm, secretPrefix)...)}
	refuse := func(status int, msg string) {
		vm.Error = msg
		s.renderConfirm(w, r, u, status, vm)
	}
	ctx := r.Context()
	required, err := s.auth.RequiredProof(ctx, u.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tu cuenta", "Es un fallo nuestro; mira el registro del servidor.")
		return
	}
	// Antes de mirar el código: con passkey no se admite, y probarlo gastaría un código de recuperación para nada.
	if !auth.ProofTOTP.Satisfies(required) {
		s.auth.ConfirmFailed(ctx, u, auth.ProofTOTP, "método más débil que el de la cuenta", c.IP)
		refuse(http.StatusForbidden, capitalize(auth.ErrWeakerProof.Error())+".")
		return
	}
	if ip := clientIP(r); !s.codeLimit.allow(ip) {
		refuse(http.StatusTooManyRequests, overRate(w, r, s.codeLimit, ip, codeTries))
		return
	}
	if _, err := s.twofactor.Verify(ctx, u, formVal(r, "codigo"), c.IP); err != nil {
		status := http.StatusUnauthorized
		var locked *twofactor.LockedError
		if errors.As(err, &locked) {
			status = limitStatus(w, r, locked, http.StatusTooManyRequests)
			obs.CountRateLimited(obs.LimiterBloqueo)
		}
		if tfErr(err) == err { // un fallo nuestro: no se muestra el detalle
			refuse(http.StatusInternalServerError, "No pudimos verificar el código. Inténtalo de nuevo.")
			return
		}
		s.auth.ConfirmFailed(ctx, u, auth.ProofTOTP, "código no válido", c.IP)
		refuse(status, capitalize(err.Error()))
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
		s.avisoSet(w, "ok", "Confirmado. Sigue con lo que ibas a hacer.")
		http.Redirect(w, r, vm.Return, http.StatusSeeOther)
		return
	}
	vm.Done = true
	s.renderConfirm(w, r, u, http.StatusOK, vm)
}

// ---- con passkey ----

func (s *Server) confirmPasskeyBegin(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	if s.rateLimited(w, r) {
		return
	}
	id, assertion, err := s.auth.BeginConfirmPasskey(r.Context(), u.ID, sessionToken(r))
	if err != nil {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "No pudimos pedir tu passkey."})
		return
	}
	s.auth.SetCookie(w, auth.CeremonyCookie, id.String(), 5*time.Minute)
	s.writeJSON(w, http.StatusOK, assertion)
}

func (s *Server) confirmPasskeyFinish(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if s.rateLimited(w, r) {
		return
	}
	id, err := s.ceremonyID(r)
	if err != nil {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	token, err := s.auth.FinishConfirmPasskey(r.Context(), id, u, sessionToken(r), c.IP, r)
	s.auth.SetCookie(w, auth.CeremonyCookie, "", -1)
	if err != nil {
		s.ceremonyFail(w, r, http.StatusUnauthorized, err, ceremonyNotDone)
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
func (s *Server) confirmProviders(ctx context.Context, user uuid.UUID, back string) []ConfirmProvider {
	ids, err := s.confirmIdentities(ctx, user)
	if err != nil {
		return nil
	}
	var out []ConfirmProvider
	for _, id := range ids {
		label := ""
		if org, _, ok := s.ssoConnectionOf(ctx, id.Provider); ok {
			label = "el inicio de sesión único de " + org.Name
		} else if p, ok := s.social.Get(id.Provider); ok {
			label = p.Label()
			if id.Login != "" {
				label += " (" + id.Login + ")"
			}
		} else {
			continue
		}
		out = append(out, ConfirmProvider{Label: label, Href: confirmPath + "/proveedor/" + id.ID.String() + "?volver=" + url.QueryEscape(back)})
	}
	return out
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
		s.auth.ConfirmFailed(ctx, u, auth.ProofProvider, "método más débil que el de la cuenta", c.IP)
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
		s.fail(w, r, http.StatusBadGateway, "No pudimos hablar con tu proveedor", "Inténtalo de nuevo en un momento.")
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
		s.finish(w, r, confirmURL(back), errString(capitalize(err.Error())+"."), "")
	case err != nil:
		s.finish(w, r, confirmURL(back), err, "")
	case strings.HasPrefix(back, "/sso/"):
		s.renderConfirm(w, r, u, http.StatusOK, ConfirmVM{Return: back, Done: true})
	default:
		s.avisoSet(w, "ok", "Confirmado. Sigue con lo que ibas a hacer: si habías rellenado un formulario, rellénalo de nuevo.")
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
		s.loginFailed(w, r, p.Label(), errString("la confirmación empezó con otra cuenta: entra y vuelve a intentarlo"))
		return
	case d.Provider != p.Name() || d.State == "" || q.Get("state") != d.State || q.Get("error") != "" || q.Get("code") == "":
		s.auth.ConfirmFailed(r.Context(), u, auth.ProofProvider, "respuesta del proveedor no válida", clientIP(r))
		s.finish(w, r, confirmURL(back), errString(p.Label()+" no confirmó tu identidad. Inténtalo de nuevo."), "")
		return
	}
	prof, err := p.Profile(r.Context(), social.RedirectURL(s.cfg.BaseURL, p.Name()), q.Get("code"), social.State{State: d.State, Nonce: d.Nonce, Verifier: d.Verifier})
	if err != nil {
		s.auth.ConfirmFailed(r.Context(), u, auth.ProofProvider, "el proveedor no entregó el perfil", clientIP(r))
		s.finish(w, r, confirmURL(back), errString("No pudimos confirmar tu identidad con "+p.Label()+". Inténtalo de nuevo."), "")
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
