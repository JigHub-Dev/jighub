package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/idioma"
	"jighub/internal/social"
	"jighub/internal/sso"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
	"jighub/internal/web/vistas/vcuentas"
)

// Inicio de sesión único (SSO) por organización con OIDC (aquí) o SAML (sso_saml.go): las rutas de entrada (/sso/...) y la pantalla
// Organización → Seguridad → Inicio de sesión único. La red vive en internal/sso, la entrada y el alta al primer acceso en internal/auth,
// las conexiones y los dominios en internal/accounts, y la política «exigir SSO» en internal/authz (sso.go).

func init() {
	reserved["sso"] = true // /sso/... son las rutas de entrada por inicio de sesión único, no una organización
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("GET /sso/entrar", s.ssoFindForm)
		g.HandleFunc("POST /sso/entrar", s.ssoFind)
		g.HandleFunc("POST /sso/cambiar", s.ssoSwitch)
		g.HandleFunc("GET /sso/{ref}/entrar", s.ssoStart)
		g.HandleFunc("POST /sso/{ref}/entrar", s.ssoStart) // el botón: la única entrada que no pide confirmar al volver
		g.HandleFunc("GET /sso/{ref}/callback", s.onceReturn(s.ssoCallback))
		g.HandleFunc("GET /sso/{ref}/vincular", s.ssoLinkForm)
		g.HandleFunc("POST /sso/{ref}/vincular", s.ssoLinkStart)

		g.HandleFunc("GET /orgs/{org}/seguridad/sso", s.acct(s.ssoSettings))
		g.HandleFunc("POST /orgs/{org}/seguridad/sso", s.acct(s.fresh(s.ssoSave)))
		g.HandleFunc("POST /orgs/{org}/seguridad/sso/probar", s.acct(s.ssoProbe))
		g.HandleFunc("POST /orgs/{org}/seguridad/sso/activar", s.acct(s.fresh(s.ssoActivate)))
		g.HandleFunc("POST /orgs/{org}/seguridad/sso/desactivar", s.acct(s.fresh(s.ssoDeactivate)))
		g.HandleFunc("POST /orgs/{org}/seguridad/sso/borrar", s.acct(s.fresh(s.ssoDelete)))
		g.HandleFunc("POST /orgs/{org}/seguridad/sso/exigir", s.acct(s.fresh(s.ssoRequire)))
		g.HandleFunc("POST /orgs/{org}/seguridad/sso/clave/rotar", s.acct(s.fresh(s.ssoRotateEntry)))
		g.HandleFunc("POST /orgs/{org}/seguridad/sso/dominios", s.acct(s.fresh(s.ssoDomainAdd)))
		g.HandleFunc("POST /orgs/{org}/seguridad/sso/dominios/{id}/verificar", s.acct(s.fresh(s.ssoDomainVerify)))
		g.HandleFunc("POST /orgs/{org}/seguridad/sso/dominios/{id}/quitar", s.acct(s.fresh(s.ssoDomainRemove)))
	})
	vbase.AuditText(audit.SSOConnectionCreated, textos.EnjambreAccesoAudSsoCreada)
	vbase.AuditText(audit.SSOConnectionUpdated, textos.EnjambreAccesoAudSsoCambiada)
	vbase.AuditText(audit.SSOConnectionTested, textos.EnjambreAccesoAudSsoProbada)
	vbase.AuditText(audit.SSOConnectionActivated, textos.EnjambreAccesoAudSsoActivada)
	vbase.AuditText(audit.SSOConnectionDeactivated, textos.EnjambreAccesoAudSsoDesactivada)
	vbase.AuditText(audit.SSOConnectionDeleted, textos.EnjambreAccesoAudSsoBorrada)
	vbase.AuditText(audit.SSOEntryKeyRotated, textos.EnjambreAccesoAudSsoClave)
	vbase.AuditText(audit.SSORequired, textos.EnjambreAccesoAudSsoExigido)
	vbase.AuditText(audit.SSONotRequired, textos.EnjambreAccesoAudSsoNoExigido)
	vbase.AuditText(audit.SSODomainAdded, textos.EnjambreAccesoAudSsoDominio)
	vbase.AuditText(audit.SSODomainVerified, textos.EnjambreAccesoAudSsoDominioVerificado)
	vbase.AuditText(audit.SSODomainRemoved, textos.EnjambreAccesoAudSsoDominioQuitado)
	vbase.AuditText(audit.SSOLogin, textos.EnjambreAccesoAudSsoEntro)
	vbase.AuditText(audit.SSOLoginFailed, textos.EnjambreAccesoAudSsoRechazada)
	vbase.AuditText(audit.SSOJIT, textos.EnjambreAccesoAudSsoAlta)
	vbase.AuditText(audit.SSOLinked, textos.EnjambreAccesoAudSsoVinculada)
}

// wireSSO prepara el cliente OIDC y el DNS del SSO. Lo llama New con la clave maestra de la instalación.
func (s *Server) wireSSO(master []byte) {
	s.ssoKey = master
	// En la nube el acceso de empresas es solo de la administración (accounts/empresas.go).
	cloud := s.cfg.Mode == config.ModeCloud
	s.auth.EnterpriseAdminOnly, s.accounts.EnterpriseAdminOnly = cloud, cloud
	s.auth.Contact, s.accounts.Contact = s.cfg.AbuseContact, s.cfg.AbuseContact
	s.accounts.SSO = &accounts.SSODeps{MasterKey: master, Client: sso.NewClient(s.cfg.SSOAllowPrivate || s.cfg.Dev), DNS: sso.SystemResolver(), BaseURL: s.cfg.BaseURL}
}

// SetSSOResolver cambia el DNS con el que se verifican los dominios (las pruebas inyectan uno falso).
func (s *Server) SetSSOResolver(r sso.Resolver) { s.accounts.SSO.DNS = r }

// withSession deja en el contexto la sesión web de la petición para la política «exigir SSO» (authz.WithSession).
func (s *Server) withSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if s.auth.EnterpriseAdminOnly { // también sin cookie: lo mira la regla de los tokens (authz/sso_tokens.go)
			ctx = authz.OnlyAdminEnterprise(ctx)
		}
		if tok := sessionToken(r); tok != "" {
			ctx = authz.WithSession(ctx, auth.SessionHash(tok))
		}
		r = r.WithContext(ctx)
		next.ServeHTTP(w, r)
	})
}

// ---- pantallas ----

func (s *Server) ssoFindForm(w http.ResponseWriter, r *http.Request) {
	vm := vcuentas.SSOFindVM{AuthPage: vbase.AuthPage{Title: textos.EnjambreAccesoSsoEntrarTitulo.T(r.Context()), Origin: s.origin}}
	vm.NoticeKind, vm.Notice = s.avisoTake(w, r)
	s.render(w, r, http.StatusOK, vcuentas.SsoFindPage(vm))
}

// ssoFind resuelve el correo (o dominio) a una organización por su dominio verificado y manda a su entrada.
func (s *Server) ssoFind(w http.ResponseWriter, r *http.Request) {
	if s.entryLimited(w, r) {
		return
	}
	if !s.formOrFail(w, r) {
		return
	}
	raw := formVal(r, "correo")
	fail := func(msg string) {
		vm := vcuentas.SSOFindVM{AuthPage: vbase.AuthPage{Title: textos.EnjambreAccesoSsoEntrarTitulo.T(r.Context()), Origin: s.origin, Notice: msg, NoticeKind: "peligro"}, Email: raw}
		s.render(w, r, http.StatusOK, vcuentas.SsoFindPage(vm))
	}
	domain, err := sso.DomainOf(raw)
	if err != nil {
		fail(textos.EnjambreAccesoSsoEscribeCorreo.T(r.Context()))
		return
	}
	hit, err := s.q.FindSSOForDomain(r.Context(), domain)
	if errors.Is(err, pgx.ErrNoRows) {
		fail(textos.EnjambreAccesoSsoNingunaOrg.T(r.Context(), domain))
		return
	}
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.EnjambreAccesoSsoNoBuscamos.T(r.Context()), err.Error())
		return
	}
	// La entrada empieza aquí mismo, sin pasar por /sso/{ref}/entrar (que en una privada pide su clave). Nada de lo que sale hacia
	// el navegador nombra la organización.
	org, err := s.q.GetOrgBySlug(r.Context(), hit.OrgSlug)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.EnjambreAccesoSsoNoBuscamos.T(r.Context()), err.Error())
		return
	}
	conn, err := s.q.GetSSOConnectionOfOrg(r.Context(), org.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.EnjambreAccesoSsoNoBuscamos.T(r.Context()), err.Error())
		return
	}
	screen := vcuentas.SSOLinkVM{Action: "/sso/entrar", Email: raw, Domain: domain}
	if s.ssoExposed(r, org) {
		screen.OrgName = org.Name
	}
	// Este mismo POST es el botón «Vincular» de esa pantalla cuando trae la marca y la cuenta que se enseñó.
	cu, _ := s.currentUser(r)
	consent := formVal(r, "vincular") == "si" && formVal(r, "cuenta") == cu.ID.String()
	if conn.Protocol == "saml" {
		s.samlBegin(w, r, org, conn, consent, screen)
		return
	}
	s.ssoBegin(w, r, org, conn, consent, screen)
}

// ssoScreen es la pantalla «Vincular» de las rutas /sso/{ref}/…: quien llega a ellas ya puede saber de la organización.
func ssoScreen(r *http.Request, org store.Organization) vcuentas.SSOLinkVM {
	action := vcuentas.SsoPath(org) + "/vincular"
	if key := r.URL.Query().Get("clave"); key != "" {
		action += "?clave=" + url.QueryEscape(key)
	}
	return vcuentas.SSOLinkVM{OrgName: org.Name, Action: action}
}

func (s *Server) ssoAskLink(w http.ResponseWriter, r *http.Request, u store.User, vm vcuentas.SSOLinkVM) {
	noStore(w)
	vm.Page = s.pageFor(w, r, u, textos.EnjambreAccesoSsoVincularTitulo.T(r.Context()), "ajustes")
	vm.Account = u
	vm.AsksFirst = s.invitesAccepted()
	s.render(w, r, http.StatusOK, vcuentas.SsoLinkPage(vm))
}

// ssoHeld corta antes de ir al proveedor si la vuelta vincularía o sumaría la cuenta que ya entró (le falta la identidad de
// esta conexión o la pertenencia) y no hay consentimiento: enseña la pantalla. Devuelve true si ya respondió.
func (s *Server) ssoHeld(w http.ResponseWriter, r *http.Request, org store.Organization, conn store.SsoConnection, u store.User, screen vcuentas.SSOLinkVM) bool {
	ctx := r.Context()
	_, err := s.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: u.ID})
	if err == nil {
		var ids []store.Identity
		if ids, err = s.q.ListIdentities(ctx, u.ID); err == nil && slices.ContainsFunc(ids, func(i store.Identity) bool { return i.Provider == auth.SSOProvider(conn.ID) }) {
			return false
		}
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		s.fail(w, r, http.StatusInternalServerError, textos.EnjambreAccesoSsoNoEmpezamos.T(r.Context()), err.Error())
		return true
	}
	s.ssoAskLink(w, r, u, screen)
	return true
}

// ssoLinkForm enseña la pantalla «Vincular». Un GET no liga nada: solo su botón (ssoLinkStart).
func (s *Server) ssoLinkForm(w http.ResponseWriter, r *http.Request) {
	if s.entryLimited(w, r) {
		return
	}
	org, conn, ok := s.ssoEntry(w, r)
	if !ok || s.ssoClosed(w, r, conn) {
		return
	}
	cu, logged := s.currentUser(r)
	if !logged {
		http.Redirect(w, r, vcuentas.SsoPath(org)+"/entrar", http.StatusSeeOther)
		return
	}
	s.ssoAskLink(w, r, cu, ssoScreen(r, org))
}

// ssoLinkStart es el botón «Vincular»: un POST de jighub (sameOrigin) que empieza la entrada con el consentimiento anotado.
func (s *Server) ssoLinkStart(w http.ResponseWriter, r *http.Request) {
	if s.entryLimited(w, r) {
		return
	}
	org, conn, ok := s.ssoEntry(w, r)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	cu, logged := s.currentUser(r)
	if !logged {
		http.Redirect(w, r, vcuentas.SsoPath(org)+"/entrar", http.StatusSeeOther)
		return
	}
	// Si en otra pestaña cambió la cuenta, lo aceptado no vale para la de ahora: se vuelve a preguntar.
	consent := formVal(r, "cuenta") == cu.ID.String()
	if conn.Protocol == "saml" {
		if s.accounts.SSOClient() == nil {
			s.notFound(w, r)
			return
		}
		s.samlBegin(w, r, org, conn, consent, ssoScreen(r, org))
		return
	}
	s.ssoBegin(w, r, org, conn, consent, ssoScreen(r, org))
}

func (s *Server) ssoRedirect(org store.Organization) string {
	return sso.RedirectURL(s.cfg.BaseURL, org.SsoRef)
}

// ssoBack es a dónde vuelve quien empezó la entrada con sesión si algo falla: la organización solo se nombra a quien ya puede
// saber de ella; los demás vuelven a sus formas de entrar.
func (s *Server) ssoBack(ctx context.Context, org store.Organization, cu store.User, logged bool, d auth.OAuthData) string {
	switch {
	case d.Confirm != nil:
		return confirmURL(local(d.Confirm.Return, "/ajustes/seguridad"))
	case d.LinkUser == nil:
		return "/entrar"
	case !logged || !s.ssoKnows(ctx, org, cu):
		return "/ajustes/seguridad"
	case d.SSOTest:
		return "/orgs/" + vbase.Escape(org.Slug) + "/seguridad/sso"
	}
	return "/orgs/" + vbase.Escape(org.Slug) + "/proyectos"
}

// ssoClosed responde «todavía no está abierto» y devuelve true si la conexión no sirve aquí.
func (s *Server) ssoClosed(w http.ResponseWriter, r *http.Request, conn store.SsoConnection) bool {
	ok, err := s.auth.SSOAllowed(r.Context(), conn)
	switch {
	case err != nil:
		s.fail(w, r, http.StatusInternalServerError, textos.EnjambreAccesoSsoNoEmpezamos.T(r.Context()), err.Error())
	case !ok:
		s.fail(w, r, http.StatusForbidden, textos.EnjambreAccesoSsoEmpresas.T(r.Context()), accounts.EnterpriseClosed(s.cfg.AbuseContact).Msg)
	default:
		return false
	}
	return true
}

// ssoStart es la dirección de entrada de una organización (GET) y el botón «Entrar con inicio de sesión único» (POST).
func (s *Server) ssoStart(w http.ResponseWriter, r *http.Request) {
	if s.entryLimited(w, r) {
		return
	}
	org, conn, ok := s.ssoEntry(w, r)
	if !ok {
		return
	}
	if conn.Protocol == "saml" { // la entrada de una conexión SAML es /sso/{ref}/saml/entrar
		if r.Method == http.MethodPost { // redirigir perdería que se pulsó el botón: se empieza aquí
			if s.accounts.SSOClient() == nil {
				s.notFound(w, r)
				return
			}
			s.samlBegin(w, r, org, conn, false, ssoScreen(r, org))
			return
		}
		to := vcuentas.SsoPath(org) + "/saml/entrar"
		if r.URL.RawQuery != "" {
			to += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, to, http.StatusSeeOther)
		return
	}
	s.ssoBegin(w, r, org, conn, false, ssoScreen(r, org))
}

// ssoBegin manda a la persona al proveedor de la organización. Si ya tenía sesión y la identidad ligada, renueva su sesión
// SSO; vincularla exige consent (la pantalla screen). Con ?prueba=1 y siendo dueño es la entrada de prueba de una conexión en
// borrador.
func (s *Server) ssoBegin(w http.ResponseWriter, r *http.Request, org store.Organization, conn store.SsoConnection, consent bool, screen vcuentas.SSOLinkVM) {
	ctx := r.Context()
	if s.ssoClosed(w, r, conn) {
		return
	}
	cu, logged := s.currentUser(r)
	test := r.URL.Query().Get("prueba") == "1"
	switch {
	case test && (!logged || !s.authz.Can(ctx, authz.ActorOf(cu), authz.OrgSecurity, authz.OrgRes(org.ID))):
		s.notFound(w, r)
		return
	case !test && conn.State != "active":
		s.ssoFailed(w, r, org, conn, "/entrar", auth.ErrSSOInactive, "inactiva")
		return
	}
	if logged && !test && !consent && s.ssoHeld(w, r, org, conn, cu, screen) {
		return
	}
	cfg, err := s.accounts.SSOConfig(conn)
	if err != nil {
		s.ssoFailed(w, r, org, conn, "/entrar", err, "secreto")
		return
	}
	st := social.NewState()
	d := auth.OAuthData{Provider: auth.SSOProvider(conn.ID), State: st.State, Nonce: st.Nonce, Verifier: st.Verifier, SSOTest: test}
	if logged {
		d.LinkUser, d.SSOConsent = &cu.ID, consent && !test
	}
	d.Clicked = r.Method == http.MethodPost
	id, err := s.auth.BeginOAuth(ctx, d)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.EnjambreAccesoSsoNoEmpezamos.T(r.Context()), err.Error())
		return
	}
	to, err := s.accounts.SSOClient().AuthURL(ctx, cfg, s.ssoRedirect(org), st)
	if err != nil {
		s.ssoFailed(w, r, org, conn, "/entrar", err, "descubrimiento")
		return
	}
	s.auth.SetCookie(w, auth.CeremonyCookie, id.String(), 10*time.Minute)
	s.sendOut(w, r, to, textos.EnjambreAccesoSsoTeLlevamos.T(r.Context()))
}

// ssoAuditFail anota un rechazo en la auditoría de la organización.
func (s *Server) ssoAuditFail(r *http.Request, org store.Organization, conn store.SsoConnection, why error, stage string) {
	reason := why.Error()
	if len(reason) > 300 {
		reason = reason[:300]
	}
	s.audit.Log(r.Context(), audit.Event{OrgID: &org.ID, Action: audit.SSOLoginFailed, ResourceKind: "sso_connection", ResourceID: conn.ID.String(), Result: audit.Denied, IP: clientIP(r), ActorKind: "person",
		Detail: map[string]any{"etapa": stage, "motivo": reason}})
}

// ssoReason es un motivo redactado para la persona: la auditoría lo guarda en español y la página lo dice en su idioma.
type ssoReason func(context.Context) string

func (say ssoReason) Error() string { return say(idioma.Con(context.Background(), "es")) }

// ssoFailed audita el rechazo y vuelve a la pantalla con el motivo si la persona puede leerlo.
func (s *Server) ssoFailed(w http.ResponseWriter, r *http.Request, org store.Organization, conn store.SsoConnection, to string, why error, stage string) {
	s.ssoAuditFail(r, org, conn, why, stage)
	msg := textos.EnjambreAccesoSsoNoCompletada.T(r.Context())
	if ssoUserFacing(why) {
		said := idioma.Mensaje(r.Context(), why)
		var own ssoReason
		if errors.As(why, &own) {
			said = own(r.Context())
		}
		msg = vcodigo.CapitalizeEnd(vbase.Capitalize(said)) // los motivos se redactan como errores de Go; aquí son una frase de la página
	} else {
		slog.WarnContext(r.Context(), "sso: entrada rechazada", "org", org.Slug, "etapa", stage, "error", why)
	}
	s.avisoSet(w, "peligro", msg)
	http.Redirect(w, r, to, http.StatusSeeOther)
}

func ssoUserFacing(err error) bool {
	if accounts.KindOf(err) != 0 {
		return true
	}
	var es errString // los motivos que redactamos para la persona (state, proveedor, código, prueba)
	var own ssoReason
	if errors.As(err, &es) || errors.As(err, &own) {
		return true
	}
	for _, e := range []error{auth.ErrSAMLReplay, auth.ErrSSONoEmail, auth.ErrSSOEmailUnverif, auth.ErrSSODomain, auth.ErrSSONotProvisioned, auth.ErrSSODeactivated, auth.ErrSSOEmailTaken, auth.ErrSSOInactive, auth.ErrSSOIdPStart,
		auth.ErrSSOOwnPasskey,
		auth.ErrAccountDisabled, auth.ErrIdentityTaken, auth.ErrHandleUnavailable, auth.ErrFull} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

// ssoCallback termina la entrada: comprueba state, cambia el código por el id_token verificado y deja entrar (o, en una
// prueba, solo dice qué habría pasado).
func (s *Server) ssoCallback(w http.ResponseWriter, r *http.Request) {
	if s.entryLimited(w, r) {
		return
	}
	// La ceremonia se consume antes de buscar nada: se gasta igual exista la organización o no.
	ctx := r.Context()
	var d auth.OAuthData
	id, err := s.ceremonyID(r)
	if err == nil {
		d, err = s.auth.TakeOAuth(ctx, id)
		s.auth.SetCookie(w, auth.CeremonyCookie, "", -1)
	}
	if err != nil && r.URL.Query().Get("code") != "" && s.alreadyIn(w, r) {
		return
	}
	org, conn, ok := s.ssoLookup(r)
	mine := ok && err == nil && d.Provider == auth.SSOProvider(conn.ID)
	if !ok || conn.Protocol != "oidc" || !mine && !s.ssoExposed(r, org) {
		s.notFound(w, r)
		return
	}
	if s.ssoClosed(w, r, conn) {
		return
	}
	cu, logged := s.currentUser(r)
	back := "/entrar"
	q := r.URL.Query()
	if err == nil {
		back = s.ssoBack(ctx, org, cu, logged, d)
	}
	switch {
	case err != nil:
		s.ssoFailed(w, r, org, conn, back, err, "ceremonia")
		return
	case d.Provider != auth.SSOProvider(conn.ID) || d.State == "" || q.Get("state") != d.State:
		s.ssoFailed(w, r, org, conn, back, ssoReason(textos.EnjambreAccesoSsoState.T), "state")
		return
	case q.Get("error") != "":
		s.ssoFailed(w, r, org, conn, back, ssoReason(func(ctx context.Context) string {
			return textos.EnjambreAccesoSsoNoAutorizo.T(ctx, cleanOAuthError(q.Get("error")))
		}), "proveedor")
		return
	case q.Get("code") == "":
		s.ssoFailed(w, r, org, conn, back, ssoReason(textos.EnjambreAccesoSsoFaltaCodigo.T), "código") // idioma: no
		return
	}
	if d.LinkUser != nil && (!logged || cu.ID != *d.LinkUser) {
		s.ssoFailed(w, r, org, conn, "/entrar", ssoReason(textos.EnjambreAccesoSsoOtraCuenta.T), "cuenta")
		return
	}
	cfg, err := s.accounts.SSOConfig(conn)
	if err != nil {
		s.ssoFailed(w, r, org, conn, back, err, "secreto")
		return
	}
	cl, err := s.accounts.SSOClient().Exchange(ctx, cfg, s.ssoRedirect(org), q.Get("code"), social.State{State: d.State, Nonce: d.Nonce, Verifier: d.Verifier})
	if err != nil {
		s.ssoFailed(w, r, org, conn, back, err, "id_token")
		return
	}
	s.ssoComplete(w, r, org, conn, cu, d, cl, back)
}

// ssoComplete cierra una entrada ya verificada con el proveedor, sea OIDC o SAML: en una prueba dice qué habría pasado; si no,
// deja entrar (alta al primer acceso incluida), vincula la cuenta o pide el segundo factor.
func (s *Server) ssoComplete(w http.ResponseWriter, r *http.Request, org store.Organization, conn store.SsoConnection, cu store.User, d auth.OAuthData, cl sso.Claims, back string) {
	ctx := r.Context()
	if d.SSOTest {
		s.ssoTestResult(w, r, org, conn, cu, cl)
		return
	}
	if d.Confirm != nil && d.LinkUser != nil { // «confirma que eres tú»: ni entra ni vincula
		s.providerConfirmed(w, r, cu, *d.Confirm, cl.Subject, cl.AuthTime)
		return
	}
	confirmed := false
	if d.LinkUser != nil {
		var cerr error
		if confirmed, cerr = s.auth.Confirmed(ctx, cu.ID, sessionToken(r)); cerr != nil {
			s.ssoFailed(w, r, org, conn, back, cerr, "confirmación") // idioma: no
			return
		}
	}
	out, err := s.auth.LoginWithSSO(ctx, auth.SSOLogin{Connection: conn, Claims: cl, Client: clientOf(r), Link: d.LinkUser, CurrentToken: sessionToken(r), Confirmed: confirmed,
		Consent: d.SSOConsent, IdPInitiated: d.IdPInitiated})
	if errors.Is(err, auth.ErrSSOAsk) {
		s.askToJoin(w, r, org, cu, out)
		return
	}
	if errors.Is(err, auth.ErrSSOLinkConsent) { // volvió una identidad nueva sin haber pasado por la pantalla
		s.avisoSet(w, "aviso", vbase.Capitalize(idioma.Mensaje(ctx, err))+".")
		to := "/sso/entrar"
		if s.ssoKnows(ctx, org, cu) {
			to = vcuentas.SsoPath(org) + "/vincular"
		}
		http.Redirect(w, r, to, http.StatusSeeOther)
		return
	}
	if errors.Is(err, auth.ErrSSOLinkConfirm) {
		s.avisoSet(w, "aviso", vbase.Capitalize(idioma.Mensaje(ctx, err))+".")
		to := "/sso/entrar" // quien todavía no es miembro vuelve a escribir su correo: la ruta de la organización no se le abre
		if s.ssoKnows(ctx, org, cu) {
			to = vcuentas.SsoPath(org) + "/entrar"
		}
		s.askConfirmThen(w, r, to)
		return
	}
	if err != nil {
		s.ssoFailed(w, r, org, conn, back, err, "entrada")
		return
	}
	switch {
	case out.Pending != uuid.Nil: // la cuenta tiene verificación en dos pasos y el proveedor no da fe de otra: sin sesión hasta el código
		s.beginSecondFactorPage(w, r, out.Pending)
	case out.Linked:
		msg := textos.EnjambreAccesoSsoSesionCuenta.T(ctx, org.Name)
		if out.Joined {
			msg = textos.EnjambreAccesoSsoTeSumamos.T(ctx, org.Name)
		}
		s.avisoSet(w, "ok", msg)
		to := "/orgs/" + vbase.Escape(org.Slug) + "/proyectos"
		if s.authz.Can(ctx, authz.ActorOf(cu), authz.OrgSecurity, authz.OrgRes(org.ID)) {
			to = "/orgs/" + vbase.Escape(org.Slug) + "/seguridad/sso"
		}
		if asked := s.takeReturn(w, r); asked != "" {
			to = asked
		}
		http.Redirect(w, r, to, http.StatusSeeOther)
	case cu.ID != out.User.ID && (cu.ID != uuid.Nil || !d.Clicked):
		// Hay otra sesión abierta, o nadie pulsó nada en jighub (panel del proveedor, enlace, dirección escrita): quien controla el
		// proveedor podría estar metiendo a este navegador en una cuenta suya. La sesión nueva espera aparte a que se confirme.
		s.dropSSOSwitch(w, r) // una anterior que quedara sin contestar
		if err := s.auth.SetSessionLife(ctx, out.Token, ssoSwitchLife); err != nil {
			s.ssoFailed(w, r, org, conn, back, err, "entrada")
			return
		}
		s.auth.SetCookie(w, ssoSwitchCookie, cu.ID.String()+"."+out.Token, ssoSwitchLife)
		noStore(w)
		title := textos.EnjambreAccesoSsoCambiarCuenta.T(ctx)
		if cu.ID == uuid.Nil {
			title = textos.EnjambreAccesoSsoConfirmaEntrada.T(ctx)
		}
		s.render(w, r, http.StatusOK, vcuentas.SsoSwitchPage(vcuentas.SSOSwitchVM{AuthPage: vbase.AuthPage{Title: title, Origin: s.origin}, Org: org, From: cu.Handle, To: out.User.Handle}))
	default:
		s.startSession(w, out.Token)
		if out.Created {
			s.avisoSet(w, "ok", textos.EnjambreAccesoSsoCuentaCreada.T(ctx, org.Name))
		}
		to := s.takeReturn(w, r)
		if to == "" {
			to = "/orgs/" + vbase.Escape(org.Slug) + "/proyectos"
		}
		http.Redirect(w, r, to, http.StatusSeeOther)
	}
}

// ssoSwitchCookie guarda la sesión ya verificada que espera un «Entrar como…», con la cuenta a la que se le preguntó
// (uuid.Nil si no había sesión).
const (
	ssoSwitchCookie = "jighub_cambio_sso"
	ssoSwitchLife   = 10 * time.Minute
)

// pendingSwitch es la sesión que espera respuesta en esta petición y la cuenta a la que se le preguntó.
func pendingSwitch(r *http.Request) (from uuid.UUID, token string, ok bool) {
	c, err := r.Cookie(ssoSwitchCookie)
	if err != nil {
		return uuid.Nil, "", false
	}
	id, token, found := strings.Cut(c.Value, ".")
	from, err = uuid.Parse(id)
	return from, token, found && err == nil && token != ""
}

// dropSSOSwitch cierra la sesión pendiente, si la hay, y olvida su cookie.
func (s *Server) dropSSOSwitch(w http.ResponseWriter, r *http.Request) {
	_, token, ok := pendingSwitch(r)
	if !ok {
		return
	}
	s.auth.SetCookie(w, ssoSwitchCookie, "", -1)
	if err := s.auth.EndSession(r.Context(), token); err != nil {
		slog.Warn("sso: no se pudo cerrar la sesión pendiente", "error", err)
	}
}

// ssoSwitch es POST /sso/cambiar: entra con la cuenta que trajo el proveedor o la descarta y deja la que había.
func (s *Server) ssoSwitch(w http.ResponseWriter, r *http.Request) {
	if !s.formOrFail(w, r) {
		return
	}
	from, token, ok := pendingSwitch(r)
	cu, _ := s.currentUser(r) // sin sesión, cu.ID es uuid.Nil: lo que se preguntó sin sesión solo se contesta sin ella
	// A quien tiene una sesión de SSO se le pudo preguntar desde su organización, y esta ruta queda fuera de ella.
	if ss, ok := authz.SSOSessionFrom(r.Context()); ok && cu.ID == uuid.Nil && from == ss.UserID {
		cu.ID = ss.UserID
	}
	// Solo contesta la misma cuenta a la que se le preguntó.
	if !ok || cu.ID != from {
		s.dropSSOSwitch(w, r)
		s.avisoSet(w, "aviso", textos.EnjambreAccesoSsoCaducada.T(r.Context()))
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if r.PostFormValue("accion") != "entrar" {
		s.dropSSOSwitch(w, r)
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	s.auth.SetCookie(w, ssoSwitchCookie, "", -1)
	if err := s.auth.SetSessionLife(r.Context(), token, auth.SessionTTL()); err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.EnjambreAccesoSsoNoAbrimos.T(r.Context()), err.Error())
		return
	}
	s.startSession(w, token)
	to := s.takeReturn(w, r)
	if to == "" {
		to = "/orgs/" + vbase.Escape(r.PostFormValue("org")) + "/proyectos"
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

func cleanOAuthError(s string) string {
	if len(s) > 40 {
		s = s[:40]
	}
	var b strings.Builder
	for _, r := range s {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '-' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ssoTestResult cierra una entrada de prueba: aplica las reglas de la conexión a lo que dijo el proveedor y, si pasa, lo
// anota (activar la conexión lo exige). No abre sesión ni crea nada.
func (s *Server) ssoTestResult(w http.ResponseWriter, r *http.Request, org store.Organization, conn store.SsoConnection, cu store.User, cl sso.Claims) {
	ctx := r.Context()
	to := "/orgs/" + vbase.Escape(org.Slug) + "/seguridad/sso"
	c := accounts.Caller{Actor: authz.ActorOf(cu), IP: clientIP(r)}
	if !s.authz.Can(ctx, c.Actor, authz.OrgSecurity, authz.OrgRes(org.ID)) {
		s.notFound(w, r)
		return
	}
	domain, err := s.auth.CheckSSOClaims(ctx, conn, cl)
	if err != nil {
		if ssoUserFacing(err) { // un fallo nuestro pasa tal cual: ssoFailed lo anota y no lo enseña
			why := err
			err = ssoReason(func(ctx context.Context) string {
				return textos.EnjambreAccesoSsoPruebaNoPasa.T(ctx, idioma.Mensaje(ctx, why))
			})
		}
		s.ssoFailed(w, r, org, conn, to, err, "prueba")
		return
	}
	if err := s.accounts.SSOTestPassed(ctx, c, org, conn.ID, domain); err != nil {
		s.finish(w, r, to, err, "")
		return
	}
	factor := textos.EnjambreAccesoSsoSinFactor.T(ctx)
	if sso.HasAMR(cl.AMR, conn.AcceptedAmr) {
		factor = textos.EnjambreAccesoSsoConFactor.T(ctx)
	}
	grant, err := s.accounts.SSOTestGrant(ctx, conn, cl.Groups)
	if err != nil {
		s.finish(w, r, to, err, "")
		return
	}
	s.finish(w, r, to, nil, textos.EnjambreAccesoSsoPruebaSuperada.T(ctx, cl.Email, domain)+" "+grant+" "+factor)
}

// ---- política «exigir SSO» ----

// ssoWall corta la petición con la pantalla «Esta organización exige inicio de sesión único» si la política deja fuera a
// quien pide con su sesión actual. Devuelve true si cortó. La decisión misma vive en authz (SSOBlocked) y también frena
// las rutas que pasan por Decide.
func (s *Server) ssoWall(w http.ResponseWriter, r *http.Request, org store.Organization, actor authz.Actor) bool {
	if actor.IsAnonymous() || !org.RequireSso {
		return false
	}
	blocked, err := s.authz.SSOBlocked(r.Context(), actor, org.ID)
	if err != nil {
		return s.failClosed(w, r, err)
	}
	if !blocked {
		return false
	}
	u, _ := s.currentUser(r)
	vm := vcuentas.SSOWallVM{Page: vbase.Page{Title: textos.EnjambreAccesoSsoTitulo.T(r.Context()), User: &u, Crumbs: []vbase.Crumb{{Label: org.Name}}}, Org: org, LoggedIn: true,
		CanTurnOff: s.authz.Can(r.Context(), actor, authz.OrgSecurity, authz.OrgRes(org.ID))}
	// El muro promete volver a lo que se iba a abrir: se recuerda la página (no lo que pide por su cuenta una ya abierta).
	if r.Method == http.MethodGet && (r.Header.Get("HX-Request") == "" || r.Header.Get("HX-Boosted") != "") {
		s.rememberReturn(w, r.URL.RequestURI())
	}
	noStore(w)
	setNotice(w, r, textos.EnjambreAccesoSsoExigeEnvio.T(r.Context()))
	s.render(w, r, http.StatusForbidden, vcuentas.SsoWallPage(vm))
	return true
}

// ---- pantalla de ajustes ----

func (s *Server) ssoLoad(w http.ResponseWriter, r *http.Request, c accounts.Caller) (store.Organization, bool) {
	org, ok := s.loadOrgSecurity(w, r, c)
	if ok && s.accounts.SSOClient() == nil {
		s.notFound(w, r)
		return org, false
	}
	return org, ok
}

func (s *Server) ssoVM(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, org store.Organization, st accounts.SSOState) vcuentas.SSOSettingsVM {
	role, _ := s.authz.OrgRole(r.Context(), c.Actor, org.ID)
	base := s.orgBase(w, r, u, c, org, role, "seguridad", textos.EnjambreAccesoSsoTitulo.T(r.Context()))
	vm := vcuentas.SSOSettingsVM{OrgVM: base, State: st, RedirectURL: s.ssoRedirect(org), EntryURL: s.cfg.BaseURL + vcuentas.SsoPath(org) + "/entrar?clave=" + s.ssoEntryKey(org), Roles: []authz.Role{authz.RoleReader, authz.RoleContributor, authz.RoleMaintainer}}
	f := vcuentas.SSOForm{Role: authz.RoleReader, JIT: true, Hours: 168, Domains: map[string]bool{}}
	if cn := st.Connection; cn != nil {
		f = vcuentas.SSOForm{Name: cn.Name, Issuer: cn.Issuer, ClientID: cn.ClientID, Role: authz.Role(cn.DefaultRole), JIT: cn.JitEnabled, AMR: strings.Join(cn.AcceptedAmr, ", "),
			Hours: int(cn.SessionHours), HasSecret: true, Exists: true, IssuerLocked: true, Domains: map[string]bool{}}
		if cn.ClientSecretExpires.Valid {
			f.SecretExpires = cn.ClientSecretExpires.Time.UTC().Format("2006-01-02")
		}
		for _, d := range cn.AllowedDomains {
			f.Domains[d] = true
		}
	}
	vm.Form = f
	vm.Protocol = "oidc"
	if cn := st.Connection; cn != nil {
		vm.Protocol = cn.Protocol
	} else if r.URL.Query().Get("protocolo") == "saml" {
		vm.Protocol = "saml"
	}
	if vm.Protocol == "saml" {
		vm.SAML = s.samlVM(org, st)
	}
	return vm
}

func (s *Server) ssoSettings(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.ssoLoad(w, r, c)
	if !ok {
		return
	}
	st, err := s.accounts.SSOState(r.Context(), c, org)
	if err != nil {
		s.finish(w, r, "/orgs/"+vbase.Escape(org.Slug)+"/seguridad", err, "")
		return
	}
	noStore(w)
	s.render(w, r, http.StatusOK, vcuentas.SsoSettingsPage(s.ssoVM(w, r, u, c, org, st)))
}

func ssoInput(r *http.Request) accounts.SSOInput {
	hours, _ := strconv.Atoi(formVal(r, "horas"))
	return accounts.SSOInput{Name: formVal(r, "nombre"), Issuer: formVal(r, "emisor"), ClientID: formVal(r, "client_id"), ClientSecret: r.PostFormValue("client_secret"),
		AllowedDomains: r.PostForm["dominio"], DefaultRole: authz.Role(formVal(r, "rol")), JIT: formVal(r, "alta") == "si", AcceptedAMR: formVal(r, "amr"), SessionHours: hours,
		SecretExpires: formVal(r, "secreto_caduca")}
}

func (s *Server) ssoSave(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.ssoLoad(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	in := ssoInput(r)
	conn, err := s.accounts.SaveSSOConnection(r.Context(), c, org, in)
	if accounts.KindOf(err) == accounts.KindInvalid { // un dato mal escrito: se vuelve a mostrar el formulario con lo escrito y el motivo
		if st, serr := s.accounts.SSOState(r.Context(), c, org); serr == nil {
			vm := s.ssoVM(w, r, u, c, org, st)
			vm.FormErr = idioma.Mensaje(r.Context(), err)
			ssoKeepInput(&vm, in)
			noStore(w)
			s.render(w, r, http.StatusOK, vcuentas.SsoSettingsPage(vm))
			return
		}
	}
	s.finish(w, r, vcuentas.SsoBase(org), err, ssoSavedMessage(r.Context(), conn))
}

// ssoSavedMessage dice qué pasa ahora con la conexión recién guardada: una activa sigue activa.
func ssoSavedMessage(ctx context.Context, conn store.SsoConnection) string {
	switch {
	case conn.State == "active" && !conn.TestedAt.Valid:
		return textos.EnjambreAccesoSsoGuardadaProbar.T(ctx)
	case conn.State == "active":
		return textos.EnjambreAccesoSsoGuardadaVale.T(ctx)
	case conn.TestedAt.Valid:
		return textos.EnjambreAccesoSsoGuardadaLista.T(ctx)
	}
	return textos.EnjambreAccesoSsoGuardada.T(ctx)
}

// ssoKeepInput deja en el formulario lo que la persona escribió (menos el secreto, que nunca vuelve a la página).
func ssoKeepInput(vm *vcuentas.SSOSettingsVM, in accounts.SSOInput) {
	vm.Form.Name, vm.Form.ClientID, vm.Form.AMR, vm.Form.JIT = in.Name, in.ClientID, in.AcceptedAMR, in.JIT
	vm.Form.SecretExpires = in.SecretExpires
	if !vm.Form.IssuerLocked {
		vm.Form.Issuer = in.Issuer
	}
	if in.DefaultRole.Valid() && in.DefaultRole != authz.RoleOwner {
		vm.Form.Role = in.DefaultRole
	}
	vm.Form.Domains = map[string]bool{}
	for _, d := range in.AllowedDomains {
		vm.Form.Domains[d] = true
	}
	if in.SessionHours > 0 {
		vm.Form.Hours = in.SessionHours
	}
}

// ssoProbe comprueba el descubrimiento del proveedor con lo escrito en el formulario, sin guardar nada.
func (s *Server) ssoProbe(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.ssoLoad(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	in := ssoInput(r)
	st, err := s.accounts.SSOState(r.Context(), c, org)
	if err != nil {
		s.finish(w, r, vcuentas.SsoBase(org), err, "")
		return
	}
	vm := s.ssoVM(w, r, u, c, org, st)
	disc, perr := s.accounts.ProbeSSO(r.Context(), c, org, in.Issuer)
	if perr != nil {
		vm.ProbeErr = idioma.Mensaje(r.Context(), perr)
		if !isUserFacing(perr) {
			vm.ProbeErr = textos.EnjambreAccesoSsoNoProbamos.T(r.Context())
		}
	} else {
		vm.Probe = &disc
	}
	ssoKeepInput(&vm, in)
	noStore(w)
	s.render(w, r, http.StatusOK, vcuentas.SsoSettingsPage(vm))
}

func (s *Server) ssoActivate(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.ssoLoad(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	s.finish(w, r, vcuentas.SsoBase(org), s.accounts.ActivateSSO(r.Context(), c, org), textos.EnjambreAccesoSsoActivo.T(r.Context()))
}

func (s *Server) ssoDeactivate(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.ssoLoad(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	s.finish(w, r, vcuentas.SsoBase(org), s.accounts.DeactivateSSO(r.Context(), c, org), textos.EnjambreAccesoSsoDesactivada.T(r.Context()))
}

func (s *Server) ssoDelete(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.ssoLoad(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	s.finish(w, r, vcuentas.SsoBase(org), s.accounts.DeleteSSO(r.Context(), c, org), textos.EnjambreAccesoSsoBorrada.T(r.Context()))
}

func (s *Server) ssoRequire(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.ssoLoad(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	on := formVal(r, "exigir") == "si"
	msg := textos.EnjambreAccesoSsoYaNoExige.T(r.Context())
	if on {
		msg = textos.EnjambreAccesoSsoDesdeAhora.T(r.Context())
	}
	back := vcuentas.SsoBase(org)
	err := s.accounts.SetRequireSSO(r.Context(), c, org, on)
	if err == nil && on {
		back, msg = s.trasEncender(r, c, org, back, msg)
	}
	s.finish(w, r, back, err, msg)
}

func (s *Server) ssoRotateEntry(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.ssoLoad(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	s.finish(w, r, vcuentas.SsoBase(org), s.accounts.RotateSSOEntryKey(r.Context(), c, org), textos.EnjambreAccesoSsoDireccionNueva.T(r.Context()))
}

func (s *Server) ssoDomainAdd(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.ssoLoad(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	_, err := s.accounts.AddOrgDomain(r.Context(), c, org, formVal(r, "dominio"))
	s.finish(w, r, vcuentas.SsoBase(org), err, textos.EnjambreAccesoSsoDominioAnadido.T(r.Context()))
}

func (s *Server) ssoDomainVerify(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.ssoLoad(w, r, c)
	id, perr := uuid.Parse(r.PathValue("id"))
	if !ok || perr != nil || !s.formOrFail(w, r) {
		if ok && perr != nil {
			s.notFound(w, r)
		}
		return
	}
	verified, err := s.accounts.VerifyOrgDomain(r.Context(), c, org, id)
	switch {
	case err != nil:
		s.finish(w, r, vcuentas.SsoBase(org), err, "")
	case verified:
		s.finish(w, r, vcuentas.SsoBase(org), nil, textos.EnjambreAccesoSsoDominioVerificado.T(r.Context()))
	default:
		s.avisoSet(w, "aviso", textos.EnjambreAccesoSsoSinRegistro.T(r.Context()))
		http.Redirect(w, r, vcuentas.SsoBase(org), http.StatusSeeOther)
	}
}

func (s *Server) ssoDomainRemove(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.ssoLoad(w, r, c)
	id, perr := uuid.Parse(r.PathValue("id"))
	if !ok || perr != nil || !s.formOrFail(w, r) {
		if ok && perr != nil {
			s.notFound(w, r)
		}
		return
	}
	s.finish(w, r, vcuentas.SsoBase(org), s.accounts.RemoveOrgDomain(r.Context(), c, org, id), textos.EnjambreAccesoSsoDominioQuitado.T(r.Context()))
}

// ssoAvailable dice si hay alguna conexión activa (para mostrar el botón «Entrar con SSO» en la pantalla de entrada).
func (s *Server) ssoAvailable(ctx context.Context) bool {
	ok, err := s.q.AnyActiveSSOConnection(ctx, s.auth.EnterpriseAdminOnly)
	return err == nil && ok
}

// ssoIdentityLabel da el nombre legible de una identidad `sso:<conexión>` (Ajustes → Seguridad).
func (s *Server) ssoIdentityLabel(ctx context.Context, provider string) (string, bool) {
	id, ok := strings.CutPrefix(provider, "sso:")
	if !ok {
		return "", false
	}
	cid, err := uuid.Parse(id)
	if err != nil {
		return "", false
	}
	conn, err := s.q.GetSSOConnection(ctx, cid)
	if err != nil {
		return textos.EnjambreAccesoSsoTitulo.T(ctx), true
	}
	org, err := s.q.GetOrg(ctx, conn.OrgID)
	if err != nil {
		return conn.Name, true
	}
	return conn.Name + " · " + org.Name, true
}
