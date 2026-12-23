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
	"jighub/internal/social"
	"jighub/internal/sso"
	"jighub/internal/store"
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
		g.HandleFunc("GET /sso/{ref}/callback", s.ssoCallback)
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
	for k, v := range map[string]string{
		audit.SSOConnectionCreated:     "Creó la conexión de inicio de sesión único",
		audit.SSOConnectionUpdated:     "Cambió la conexión de inicio de sesión único",
		audit.SSOConnectionTested:      "Probó la conexión de inicio de sesión único",
		audit.SSOConnectionActivated:   "Activó el inicio de sesión único",
		audit.SSOConnectionDeactivated: "Desactivó el inicio de sesión único",
		audit.SSOConnectionDeleted:     "Borró la conexión de inicio de sesión único",
		audit.SSOEntryKeyRotated:       "Cambió la clave de la dirección de entrada SSO",
		audit.SSORequired:              "Exigió el inicio de sesión único a la organización",
		audit.SSONotRequired:           "Dejó de exigir el inicio de sesión único",
		audit.SSODomainAdded:           "Reclamó un dominio",
		audit.SSODomainVerified:        "Verificó un dominio",
		audit.SSODomainRemoved:         "Quitó un dominio",
		audit.SSOLogin:                 "Entró con inicio de sesión único",
		audit.SSOLoginFailed:           "Entrada por inicio de sesión único rechazada",
		audit.SSOJIT:                   "Alta automática por inicio de sesión único",
		audit.SSOLinked:                "Vinculó su cuenta al inicio de sesión único",
	} {
		auditLabels[k] = v
	}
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

// SSOFindVM es la pantalla «Entrar con SSO»: pide el correo para encontrar la organización por su dominio.
type SSOFindVM struct {
	AuthPage
	Email string
}

// SSOLinkVM es la pantalla que pide el consentimiento antes de vincular el SSO de una organización a la cuenta que ya entró.
type SSOLinkVM struct {
	Page
	Account store.User
	OrgName string // vacío si a esta persona no se le puede nombrar la organización
	Domain  string // con qué dominio la buscó, en «Entrar con SSO»
	Email   string // lo que escribió allí: el formulario lo vuelve a mandar
	Action  string
	// AsksFirst: en la nube vincular no suma a nadie; entrar en la organización se acepta aparte.
	AsksFirst bool
}

// Who nombra a la organización hasta donde esta persona puede saber de ella.
func (v SSOLinkVM) Who() string {
	if v.OrgName != "" {
		return v.OrgName
	}
	return "la organización del dominio " + v.Domain
}

// SSOWallVM es lo que ve quien abre una organización que exige SSO sin una sesión SSO reciente.
type SSOWallVM struct {
	Page
	Org        store.Organization
	CanTurnOff bool
	LoggedIn   bool
}

// SSOForm son los valores del formulario de la conexión.
type SSOForm struct {
	Name         string
	Issuer       string
	ClientID     string
	Domains      map[string]bool
	Role         authz.Role
	JIT          bool
	AMR          string
	Hours        int
	HasSecret    bool // ya hay un secreto guardado: dejar el campo vacío lo conserva
	Exists       bool
	IssuerLocked bool // el emisor no cambia en una conexión que ya existe
	// SecretExpires: AAAA-MM-DD, o vacío si no se sabe cuándo caduca.
	SecretExpires string
}

// SSOSettingsVM es Organización → Seguridad → Inicio de sesión único.
type SSOSettingsVM struct {
	OrgVM
	State       accounts.SSOState
	Form        SSOForm
	RedirectURL string
	EntryURL    string // dirección de entrada con su clave (sso_reserva.go)
	Roles       []authz.Role
	Probe       *sso.Discovery
	ProbeErr    string
	FormErr     string // por qué no se guardó la conexión (el formulario conserva lo escrito)
	Domain      string // lo que se escribió en «Añadir dominio»
	Protocol    string // oidc | saml: el de la conexión o, sin conexión, el que se eligió para crearla
	SAML        SAMLVM
}

func (s *Server) ssoFindForm(w http.ResponseWriter, r *http.Request) {
	vm := SSOFindVM{AuthPage: AuthPage{Title: "Entrar con inicio de sesión único", Origin: s.origin}}
	vm.NoticeKind, vm.Notice = s.avisoTake(w, r)
	s.render(w, r, http.StatusOK, ssoFindPage(vm))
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
		vm := SSOFindVM{AuthPage: AuthPage{Title: "Entrar con inicio de sesión único", Origin: s.origin, Notice: msg, NoticeKind: "peligro"}, Email: raw}
		s.render(w, r, http.StatusOK, ssoFindPage(vm))
	}
	domain, err := sso.DomainOf(raw)
	if err != nil {
		fail("Escribe tu correo de trabajo, por ejemplo ana@empresa.com.")
		return
	}
	hit, err := s.q.FindSSOForDomain(r.Context(), domain)
	if errors.Is(err, pgx.ErrNoRows) {
		fail("Ninguna organización tiene activado el inicio de sesión único para " + domain + ". Pregunta a quien administra la tuya.")
		return
	}
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos buscar tu organización", err.Error())
		return
	}
	// La entrada empieza aquí mismo, sin pasar por /sso/{ref}/entrar (que en una privada pide su clave). Nada de lo que sale hacia
	// el navegador nombra la organización.
	org, err := s.q.GetOrgBySlug(r.Context(), hit.OrgSlug)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos buscar tu organización", err.Error())
		return
	}
	conn, err := s.q.GetSSOConnectionOfOrg(r.Context(), org.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos buscar tu organización", err.Error())
		return
	}
	screen := SSOLinkVM{Action: "/sso/entrar", Email: raw, Domain: domain}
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
func ssoScreen(r *http.Request, org store.Organization) SSOLinkVM {
	action := ssoPath(org) + "/vincular"
	if key := r.URL.Query().Get("clave"); key != "" {
		action += "?clave=" + url.QueryEscape(key)
	}
	return SSOLinkVM{OrgName: org.Name, Action: action}
}

func (s *Server) ssoAskLink(w http.ResponseWriter, r *http.Request, u store.User, vm SSOLinkVM) {
	noStore(w)
	vm.Page = s.pageFor(w, r, u, "Vincular el inicio de sesión único", "ajustes")
	vm.Account = u
	vm.AsksFirst = s.invitesAccepted()
	s.render(w, r, http.StatusOK, ssoLinkPage(vm))
}

// ssoHeld corta antes de ir al proveedor si la vuelta vincularía o sumaría la cuenta que ya entró (le falta la identidad de
// esta conexión o la pertenencia) y no hay consentimiento: enseña la pantalla. Devuelve true si ya respondió.
func (s *Server) ssoHeld(w http.ResponseWriter, r *http.Request, org store.Organization, conn store.SsoConnection, u store.User, screen SSOLinkVM) bool {
	ctx := r.Context()
	_, err := s.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: u.ID})
	if err == nil {
		var ids []store.Identity
		if ids, err = s.q.ListIdentities(ctx, u.ID); err == nil && slices.ContainsFunc(ids, func(i store.Identity) bool { return i.Provider == auth.SSOProvider(conn.ID) }) {
			return false
		}
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos empezar la entrada", err.Error())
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
		http.Redirect(w, r, ssoPath(org)+"/entrar", http.StatusSeeOther)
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
		http.Redirect(w, r, ssoPath(org)+"/entrar", http.StatusSeeOther)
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

// ssoPath es la base de las rutas de entrada de una organización.
func ssoPath(org store.Organization) string { return "/sso/" + escape(org.SsoRef) }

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
		return "/orgs/" + escape(org.Slug) + "/seguridad/sso"
	}
	return "/orgs/" + escape(org.Slug) + "/proyectos"
}

// ssoClosed responde «todavía no está abierto» y devuelve true si la conexión no sirve aquí.
func (s *Server) ssoClosed(w http.ResponseWriter, r *http.Request, conn store.SsoConnection) bool {
	ok, err := s.auth.SSOAllowed(r.Context(), conn)
	switch {
	case err != nil:
		s.fail(w, r, http.StatusInternalServerError, "No pudimos empezar la entrada", err.Error())
	case !ok:
		s.fail(w, r, http.StatusForbidden, "Acceso de empresas", accounts.EnterpriseClosed(s.cfg.AbuseContact).Msg)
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
		to := ssoPath(org) + "/saml/entrar"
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
func (s *Server) ssoBegin(w http.ResponseWriter, r *http.Request, org store.Organization, conn store.SsoConnection, consent bool, screen SSOLinkVM) {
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
		s.fail(w, r, http.StatusInternalServerError, "No pudimos empezar la entrada", err.Error())
		return
	}
	to, err := s.accounts.SSOClient().AuthURL(ctx, cfg, s.ssoRedirect(org), st)
	if err != nil {
		s.ssoFailed(w, r, org, conn, "/entrar", err, "descubrimiento")
		return
	}
	s.auth.SetCookie(w, auth.CeremonyCookie, id.String(), 10*time.Minute)
	s.sendOut(w, r, to, "Te llevamos a tu proveedor de identidad")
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

// ssoFailed audita el rechazo y vuelve a la pantalla con el motivo si la persona puede leerlo.
func (s *Server) ssoFailed(w http.ResponseWriter, r *http.Request, org store.Organization, conn store.SsoConnection, to string, why error, stage string) {
	s.ssoAuditFail(r, org, conn, why, stage)
	msg := "No pudimos completar la entrada por inicio de sesión único. Inténtalo de nuevo; si sigue, avisa a quien administra la organización."
	if ssoUserFacing(why) {
		msg = capitalizeEnd(capitalize(why.Error())) // los motivos se redactan como errores de Go; aquí son una frase de la página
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
	if errors.As(err, &es) {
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
		s.ssoFailed(w, r, org, conn, back, errString("la respuesta no corresponde a tu petición (state); empieza de nuevo"), "state")
		return
	case q.Get("error") != "":
		s.ssoFailed(w, r, org, conn, back, errString("el proveedor no autorizó la entrada ("+cleanOAuthError(q.Get("error"))+")"), "proveedor")
		return
	case q.Get("code") == "":
		s.ssoFailed(w, r, org, conn, back, errString("falta el código de autorización"), "código")
		return
	}
	if d.LinkUser != nil && (!logged || cu.ID != *d.LinkUser) {
		s.ssoFailed(w, r, org, conn, "/entrar", errString("la entrada empezó con otra cuenta: vuelve a empezar"), "cuenta")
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
			s.ssoFailed(w, r, org, conn, back, cerr, "confirmación")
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
		s.avisoSet(w, "aviso", capitalize(err.Error())+".")
		to := "/sso/entrar"
		if s.ssoKnows(ctx, org, cu) {
			to = ssoPath(org) + "/vincular"
		}
		http.Redirect(w, r, to, http.StatusSeeOther)
		return
	}
	if errors.Is(err, auth.ErrSSOLinkConfirm) {
		s.avisoSet(w, "aviso", capitalize(err.Error())+".")
		to := "/sso/entrar" // quien todavía no es miembro vuelve a escribir su correo: la ruta de la organización no se le abre
		if s.ssoKnows(ctx, org, cu) {
			to = ssoPath(org) + "/entrar"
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
		msg := "Tu sesión ya cuenta como sesión de inicio de sesión único de " + org.Name + "."
		if out.Joined {
			msg = "Te sumamos a " + org.Name + " y tu sesión ya cuenta como sesión de inicio de sesión único."
		}
		s.avisoSet(w, "ok", msg)
		to := "/orgs/" + escape(org.Slug) + "/proyectos"
		if s.authz.Can(ctx, authz.ActorOf(cu), authz.OrgSecurity, authz.OrgRes(org.ID)) {
			to = "/orgs/" + escape(org.Slug) + "/seguridad/sso"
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
		title := "Cambiar de cuenta"
		if cu.ID == uuid.Nil {
			title = "Confirma la entrada"
		}
		s.render(w, r, http.StatusOK, ssoSwitchPage(SSOSwitchVM{AuthPage: AuthPage{Title: title, Origin: s.origin}, Org: org, From: cu.Handle, To: out.User.Handle}))
	default:
		s.startSession(w, out.Token)
		if out.Created {
			s.avisoSet(w, "ok", "Creamos tu cuenta en jighub con los datos de tu proveedor. Bienvenida o bienvenido a "+org.Name+".")
		}
		to := s.takeReturn(w, r)
		if to == "" {
			to = "/orgs/" + escape(org.Slug) + "/proyectos"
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

// SSOSwitchVM pregunta antes de abrir la sesión que trae el proveedor o de cambiar a ella.
type SSOSwitchVM struct {
	AuthPage
	Org      store.Organization
	From, To string // identificadores de la cuenta abierta (vacío si no hay) y de la que trae el proveedor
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
		s.avisoSet(w, "aviso", "Esa entrada ha caducado. Empiézala otra vez.")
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
		s.fail(w, r, http.StatusInternalServerError, "No pudimos abrir la sesión", err.Error())
		return
	}
	s.startSession(w, token)
	to := s.takeReturn(w, r)
	if to == "" {
		to = "/orgs/" + escape(r.PostFormValue("org")) + "/proyectos"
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
	to := "/orgs/" + escape(org.Slug) + "/seguridad/sso"
	c := accounts.Caller{Actor: authz.ActorOf(cu), IP: clientIP(r)}
	if !s.authz.Can(ctx, c.Actor, authz.OrgSecurity, authz.OrgRes(org.ID)) {
		s.notFound(w, r)
		return
	}
	domain, err := s.auth.CheckSSOClaims(ctx, conn, cl)
	if err != nil {
		if ssoUserFacing(err) { // un fallo nuestro pasa tal cual: ssoFailed lo anota y no lo enseña
			err = errString("la prueba llegó al proveedor pero no pasa las reglas de la conexión: " + err.Error())
		}
		s.ssoFailed(w, r, org, conn, to, err, "prueba")
		return
	}
	if err := s.accounts.SSOTestPassed(ctx, c, org, conn.ID, domain); err != nil {
		s.finish(w, r, to, err, "")
		return
	}
	factor := "El proveedor no declaró un segundo factor aceptado: quien tenga verificación en dos pasos en jighub la seguirá usando."
	if sso.HasAMR(cl.AMR, conn.AcceptedAmr) {
		factor = "El proveedor declaró un segundo factor aceptado. Solo en una instalación de una sola organización evita repetirlo en jighub."
	}
	grant, err := s.accounts.SSOTestGrant(ctx, conn, cl.Groups)
	if err != nil {
		s.finish(w, r, to, err, "")
		return
	}
	s.finish(w, r, to, nil, "Prueba superada: el proveedor identificó a "+cl.Email+" (dominio "+domain+"). "+grant+" "+factor)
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
	vm := SSOWallVM{Page: Page{Title: "Inicio de sesión único", User: &u, Crumbs: []Crumb{{Label: org.Name}}}, Org: org, LoggedIn: true,
		CanTurnOff: s.authz.Can(r.Context(), actor, authz.OrgSecurity, authz.OrgRes(org.ID))}
	// El muro promete volver a lo que se iba a abrir: se recuerda la página (no lo que pide por su cuenta una ya abierta).
	if r.Method == http.MethodGet && (r.Header.Get("HX-Request") == "" || r.Header.Get("HX-Boosted") != "") {
		s.rememberReturn(w, r.URL.RequestURI())
	}
	noStore(w)
	setNotice(w, r, "Esta organización exige entrar con inicio de sesión único. Hazlo en otra pestaña y vuelve a enviar.")
	s.render(w, r, http.StatusForbidden, ssoWallPage(vm))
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

func ssoBase(org store.Organization) string { return "/orgs/" + escape(org.Slug) + "/seguridad/sso" }

func (s *Server) ssoVM(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, org store.Organization, st accounts.SSOState) SSOSettingsVM {
	role, _ := s.authz.OrgRole(r.Context(), c.Actor, org.ID)
	base := s.orgBase(w, r, u, c, org, role, "seguridad", "Inicio de sesión único")
	vm := SSOSettingsVM{OrgVM: base, State: st, RedirectURL: s.ssoRedirect(org), EntryURL: s.cfg.BaseURL + ssoPath(org) + "/entrar?clave=" + s.ssoEntryKey(org), Roles: []authz.Role{authz.RoleReader, authz.RoleContributor, authz.RoleMaintainer}}
	f := SSOForm{Role: authz.RoleReader, JIT: true, Hours: 168, Domains: map[string]bool{}}
	if cn := st.Connection; cn != nil {
		f = SSOForm{Name: cn.Name, Issuer: cn.Issuer, ClientID: cn.ClientID, Role: authz.Role(cn.DefaultRole), JIT: cn.JitEnabled, AMR: strings.Join(cn.AcceptedAmr, ", "),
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
		s.finish(w, r, "/orgs/"+escape(org.Slug)+"/seguridad", err, "")
		return
	}
	noStore(w)
	s.render(w, r, http.StatusOK, ssoSettingsPage(s.ssoVM(w, r, u, c, org, st)))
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
			vm.FormErr = err.Error()
			ssoKeepInput(&vm, in)
			noStore(w)
			s.render(w, r, http.StatusOK, ssoSettingsPage(vm))
			return
		}
	}
	s.finish(w, r, ssoBase(org), err, ssoSavedMessage(conn))
}

// ssoSavedMessage dice qué pasa ahora con la conexión recién guardada: una activa sigue activa.
func ssoSavedMessage(conn store.SsoConnection) string {
	switch {
	case conn.State == "active" && !conn.TestedAt.Valid:
		return "Conexión guardada. Sigue activa: haz una entrada de prueba para comprobar los cambios."
	case conn.State == "active":
		return "Conexión guardada. Sigue activa y los cambios ya valen."
	case conn.TestedAt.Valid:
		return "Conexión guardada. Ya está probada: puedes activarla."
	}
	return "Conexión guardada. Pruébala con una entrada de prueba antes de activarla."
}

// ssoKeepInput deja en el formulario lo que la persona escribió (menos el secreto, que nunca vuelve a la página).
func ssoKeepInput(vm *SSOSettingsVM, in accounts.SSOInput) {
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

// ssoVariant da el estilo de un botón: el paso que toca ahora es el primario.
func ssoVariant(primary bool) string {
	if primary {
		return "primario"
	}
	return "secundario"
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
		s.finish(w, r, ssoBase(org), err, "")
		return
	}
	vm := s.ssoVM(w, r, u, c, org, st)
	disc, perr := s.accounts.ProbeSSO(r.Context(), c, org, in.Issuer)
	if perr != nil {
		vm.ProbeErr = perr.Error()
		if !isUserFacing(perr) {
			vm.ProbeErr = "No pudimos probar el proveedor."
		}
	} else {
		vm.Probe = &disc
	}
	ssoKeepInput(&vm, in)
	noStore(w)
	s.render(w, r, http.StatusOK, ssoSettingsPage(vm))
}

func (s *Server) ssoActivate(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.ssoLoad(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	s.finish(w, r, ssoBase(org), s.accounts.ActivateSSO(r.Context(), c, org), "Inicio de sesión único activo. Quien tenga un dominio admitido ya puede entrar con él.")
}

func (s *Server) ssoDeactivate(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.ssoLoad(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	s.finish(w, r, ssoBase(org), s.accounts.DeactivateSSO(r.Context(), c, org), "Conexión desactivada: quedó en borrador.")
}

func (s *Server) ssoDelete(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.ssoLoad(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	s.finish(w, r, ssoBase(org), s.accounts.DeleteSSO(r.Context(), c, org), "Conexión borrada.")
}

func (s *Server) ssoRequire(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.ssoLoad(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	on := formVal(r, "exigir") == "si"
	msg := "Ya no se exige el inicio de sesión único."
	if on {
		msg = "Desde ahora los miembros solo abren la organización con una sesión de inicio de sesión único reciente. Sus tokens dejan de valer aquí hasta que los autoricen."
	}
	back := ssoBase(org)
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
	s.finish(w, r, ssoBase(org), s.accounts.RotateSSOEntryKey(r.Context(), c, org), "Dirección de entrada nueva. La anterior ya no abre la entrada: reparte esta.")
}

func (s *Server) ssoDomainAdd(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.ssoLoad(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	_, err := s.accounts.AddOrgDomain(r.Context(), c, org, formVal(r, "dominio"))
	s.finish(w, r, ssoBase(org), err, "Dominio añadido. Publica el registro TXT que ves abajo y pulsa «Verificar».")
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
		s.finish(w, r, ssoBase(org), err, "")
	case verified:
		s.finish(w, r, ssoBase(org), nil, "Dominio verificado.")
	default:
		s.avisoSet(w, "aviso", "Todavía no vemos el registro TXT. El DNS puede tardar unos minutos en propagarse: vuelve a verificar en un rato.")
		http.Redirect(w, r, ssoBase(org), http.StatusSeeOther)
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
	s.finish(w, r, ssoBase(org), s.accounts.RemoveOrgDomain(r.Context(), c, org, id), "Dominio quitado.")
}

// ssoAvailable dice si hay alguna conexión activa (para mostrar el botón «Entrar con SSO» en la pantalla de entrada).
func (s *Server) ssoAvailable(ctx context.Context) bool {
	ok, err := s.q.AnyActiveSSOConnection(ctx, s.auth.EnterpriseAdminOnly)
	return err == nil && ok
}

// ssoDisc es el resumen del descubrimiento que muestra la prueba del proveedor.
type ssoDisc = sso.Discovery

func ssoBaseOf(vm SSOSettingsVM) string { return ssoBase(vm.Org) }

func ssoSecretHint(f SSOForm) string {
	if f.HasSecret {
		return "Ya hay uno guardado (cifrado). Déjalo vacío para conservarlo; escribe uno para cambiarlo."
	}
	return "Lo da el proveedor al crear la aplicación. Se guarda cifrado y no vuelve a mostrarse."
}

func ssoRoleLabel(role string) string { return authz.Role(role).Label() }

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
		return "Inicio de sesión único", true
	}
	org, err := s.q.GetOrg(ctx, conn.OrgID)
	if err != nil {
		return conn.Name, true
	}
	return conn.Name + " · " + org.Name, true
}
