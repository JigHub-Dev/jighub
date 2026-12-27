package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/a-h/templ"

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
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
)

// SSO SAML 2.0: rutas de entrada (/sso/{ref}/saml/...) y las acciones de la pantalla Organización → Seguridad → Inicio de sesión
// único cuando la conexión es SAML. La conexión, las claves del SP y su rotación viven en internal/accounts/saml.go; la red, la
// firma y la verificación, en internal/sso (saml*.go); el anti-replay y el alta al primer acceso, en internal/auth.
//
// El ACS recibe un POST que viene de otro sitio (el proveedor): no lleva el Origin de jighub y las cookies SameSite=Lax no viajan
// con él. Por eso (a) sameOrigin lo deja pasar (isSAMLACS) y (b) si la petición es de otro sitio, no se procesa: se contesta con una
// página que reenvía la misma respuesta desde jighub (mismo sitio, con sus cookies) y esa segunda petición es la que se verifica.
// Lo que protege de forzar una entrada ajena no es el Origin sino que la respuesta tiene que contestar a la petición (InResponseTo)
// de la ceremonia que la cookie del navegador de esta persona lleva.

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("GET /sso/{ref}/saml/metadata", s.samlMetadata)
		g.HandleFunc("GET /sso/{ref}/saml/entrar", s.samlStart)
		g.HandleFunc("POST /sso/{ref}/saml/acs", s.onceReturn(s.samlACS))

		g.HandleFunc("POST /orgs/{org}/seguridad/sso/saml", s.acct(s.fresh(s.samlSave)))
		g.HandleFunc("POST /orgs/{org}/seguridad/sso/saml/leer", s.acct(s.samlProbe))
		g.HandleFunc("POST /orgs/{org}/seguridad/sso/saml/certificado/preparar", s.acct(s.fresh(s.samlKeyPrepare)))
		g.HandleFunc("POST /orgs/{org}/seguridad/sso/saml/certificado/activar", s.acct(s.fresh(s.samlKeyActivate)))
		g.HandleFunc("POST /orgs/{org}/seguridad/sso/saml/certificado/descartar", s.acct(s.fresh(s.samlKeyDiscard)))
	})
	for k, v := range map[string]string{
		audit.SSOSAMLKeyPrepared:  textos.CuentasEmpresaSAMLAuditPreparo.En(idioma.ES),
		audit.SSOSAMLKeyActivated: textos.CuentasEmpresaSAMLAuditActivo.En(idioma.ES),
		audit.SSOSAMLKeyDiscarded: textos.CuentasEmpresaSAMLAuditDescarto.En(idioma.ES),
	} {
		vbase.AuditLabels[k] = v
	}
}

// isSAMLACS dice si la ruta es el ACS de una organización: /sso/{ref}/saml/acs.
func isSAMLACS(path string) bool {
	segs := strings.Split(strings.Trim(path, "/"), "/")
	return len(segs) == 4 && segs[0] == "sso" && isSSORef(segs[1]) && segs[2] == "saml" && segs[3] == "acs"
}

// isSSORef dice si ref tiene la forma de organizations.sso_ref (un uuid sin guiones). La ruta llega descodificada: sin esta
// comprobación, un %5C o un %3F en {ref} acababan en el action del reenvío, que el navegador lee como otra ruta de jighub.
func isSSORef(ref string) bool {
	if len(ref) != 32 {
		return false
	}
	return strings.Trim(ref, "0123456789abcdef") == ""
}

// maxSAMLForm es el tope del formulario de la conexión: unos metadatos de sso.MaxMetadata pueden triplicarse al codificarse
// (`<` viaja como `%3C`), más el resto de los campos.
const maxSAMLForm = 3*sso.MaxMetadata + 64<<10

// isSAMLForm dice si la ruta guarda o lee ese formulario: /orgs/{org}/seguridad/sso/saml y …/saml/leer.
func isSAMLForm(path string) bool {
	segs := strings.Split(strings.Trim(path, "/"), "/")
	if len(segs) == 6 && segs[5] == "leer" {
		segs = segs[:5]
	}
	return len(segs) == 5 && segs[0] == "orgs" && segs[2] == "seguridad" && segs[3] == "sso" && segs[4] == "saml"
}

// samlWhy es un motivo de rechazo que redactamos para la persona. Error() da el español, que es lo que guarda la auditoría;
// auth.Mensaje da el de quien mira, y errors.As lo sigue encontrando como errString.
type samlWhy func(context.Context) string

func (f samlWhy) Mensaje(ctx context.Context) string { return f(ctx) }

func (f samlWhy) Error() string { return f(idioma.Con(context.Background(), string(idioma.ES))) }

func (f samlWhy) As(target any) bool {
	p, ok := target.(*errString)
	if ok {
		*p = errString(f.Error())
	}
	return ok
}

// ---- modelo de la pantalla ----

func certView(b64 string, at time.Time) *vcuentas.CertView {
	if b64 == "" {
		return nil
	}
	cv := &vcuentas.CertView{Fingerprint: sso.Fingerprint(b64), Expires: at}
	now := time.Now()
	cv.Expired = !at.IsZero() && at.Before(now)
	cv.Soon = !at.IsZero() && !cv.Expired && at.Before(now.Add(60*24*time.Hour))
	return cv
}

func certsPEM(b64s []string) string {
	parts := make([]string, 0, len(b64s))
	for _, b := range b64s {
		if p := sso.CertPEM(b); p != "" {
			parts = append(parts, strings.TrimSpace(p))
		}
	}
	return strings.Join(parts, "\n")
}

func (s *Server) samlVM(org store.Organization, st accounts.SSOState) vcuentas.SAMLVM {
	vm := vcuentas.SAMLVM{SPEntityID: sso.SPEntityID(s.cfg.BaseURL, org.SsoRef), ACS: sso.SPACS(s.cfg.BaseURL, org.SsoRef)}
	vm.Metadata = vm.SPEntityID
	vm.Form = vcuentas.SAMLForm{Role: authz.RoleReader, JIT: true, Hours: 168, Domains: map[string]bool{}}
	cn := st.Connection
	if cn == nil || cn.Protocol != "saml" {
		return vm
	}
	vm.Form = vcuentas.SAMLForm{Name: cn.Name, EntityID: cn.Issuer, SSOURL: cn.SamlSsoUrl, Certs: certsPEM(cn.SamlIdpCerts), AttrEmail: cn.SamlAttrEmail, AttrName: cn.SamlAttrName,
		AMR: strings.Join(cn.AcceptedAmr, ", "), Domains: map[string]bool{}, Role: authz.Role(cn.DefaultRole), JIT: cn.JitEnabled, SignRequests: cn.SamlSignRequests,
		IdPInitiated: cn.SamlIdpInitiated, Hours: int(cn.SessionHours), MetadataURL: cn.SamlMetadataUrl, Exists: true, EntityLocked: true}
	for _, d := range cn.AllowedDomains {
		vm.Form.Domains[d] = true
	}
	for _, c := range sso.DescribeCerts(cn.SamlIdpCerts) {
		vm.IDPCerts = append(vm.IDPCerts, certRow(c))
	}
	vm.SPCert = certView(cn.SamlSpCert, cn.SamlSpCertExpires.Time)
	vm.NextCert = certView(cn.SamlSpNextCert, cn.SamlSpNextExpires.Time)
	return vm
}

// ---- entrada ----

// samlEntry es ssoEntry para las rutas SAML: una conexión que no es SAML da el mismo 404 que una organización sin SSO.
func (s *Server) samlEntry(w http.ResponseWriter, r *http.Request) (store.Organization, store.SsoConnection, bool) {
	org, conn, ok := s.ssoEntry(w, r)
	if ok && (conn.Protocol != "saml" || s.accounts.SSOClient() == nil) {
		s.notFound(w, r)
		return org, conn, false
	}
	return org, conn, ok
}

// samlMetadata publica los metadatos del SP (entityID, ACS y certificados). El proveedor los descarga por su dirección al configurar
// la aplicación y puede volver a leerlos cuando quiera: no piden clave (cambiarla no puede romper el proveedor) y no nombran a la
// organización; quien tiene la dirección ya sabe lo único que dicen.
func (s *Server) samlMetadata(w http.ResponseWriter, r *http.Request) {
	if s.entryLimited(w, r) {
		return
	}
	org, conn, ok := s.ssoLookup(r)
	if !ok || conn.Protocol != "saml" || s.accounts.SSOClient() == nil {
		s.notFound(w, r)
		return
	}
	cfg, err := s.accounts.SAMLConfig(conn, org.SsoRef)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasEmpresaSAMLNoMetadatos.T(r.Context()), auth.Mensaje(r.Context(), err))
		return
	}
	body, err := sso.SPMetadataXML(cfg, time.Now())
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasEmpresaSAMLNoMetadatos.T(r.Context()), auth.Mensaje(r.Context(), err))
		return
	}
	w.Header().Set("Content-Type", "application/samlmetadata+xml; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	if r.URL.Query().Get("descargar") == "1" {
		w.Header().Set("Content-Disposition", `attachment; filename="jighub-saml-metadata.xml"`)
	}
	_, _ = w.Write(body)
}

// samlStart es la dirección de entrada de una conexión SAML.
func (s *Server) samlStart(w http.ResponseWriter, r *http.Request) {
	if s.entryLimited(w, r) {
		return
	}
	org, conn, ok := s.samlEntry(w, r)
	if !ok {
		return
	}
	s.samlBegin(w, r, org, conn, false, ssoScreen(r, org))
}

// samlBegin manda a la persona al proveedor con una AuthnRequest. Igual que en OIDC (ssoBegin): vincular la cuenta que ya entró
// exige consent; con ?prueba=1 y siendo dueño es la entrada de prueba de una conexión en borrador.
func (s *Server) samlBegin(w http.ResponseWriter, r *http.Request, org store.Organization, conn store.SsoConnection, consent bool, screen vcuentas.SSOLinkVM) {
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
	cfg, err := s.accounts.SAMLConfig(conn, org.SsoRef)
	if err != nil {
		s.ssoFailed(w, r, org, conn, "/entrar", err, "claves")
		return
	}
	st := social.NewState()
	ar, err := sso.BuildSAMLRequest(cfg, st.State)
	if err != nil {
		s.ssoFailed(w, r, org, conn, "/entrar", err, "petición") // idioma: no
		return
	}
	// State es el RelayState que el proveedor devuelve; Nonce guarda el ID de la petición, que la respuesta tiene que contestar.
	d := auth.OAuthData{Provider: auth.SSOProvider(conn.ID), State: st.State, Nonce: ar.ID, SSOTest: test}
	if logged {
		d.LinkUser, d.SSOConsent = &cu.ID, consent && !test
	}
	d.Clicked = r.Method == http.MethodPost
	id, err := s.auth.BeginOAuth(ctx, d)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasEmpresaSAMLNoEntrada.T(r.Context()), auth.Mensaje(r.Context(), err))
		return
	}
	s.auth.SetCookie(w, auth.CeremonyCookie, id.String(), 10*time.Minute)
	s.sendOut(w, r, ar.URL, textos.CuentasEmpresaSAMLLlevamos.T(r.Context()))
}

// crossSite dice si la petición viene de otro sitio (Sec-Fetch-Site) o, sin ese encabezado, de otro origen.
func (s *Server) crossSite(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "cross-site":
		return true
	case "":
		o := r.Header.Get("Origin")
		return o != "" && o != s.origin
	}
	return false
}

// maxACSBody es lo más que se lee del POST del proveedor (SAMLResponse en base64 hasta 1 MiB más el RelayState).
const maxACSBody = 1536 << 10

// samlACS termina la entrada: reenvía si viene de otro sitio, comprueba la ceremonia, verifica la respuesta (firma, audiencia,
// destino, InResponseTo, vigencia), anota el ID de la aserción (anti-replay) y deja entrar o, en una prueba, dice qué habría pasado.
func (s *Server) samlACS(w http.ResponseWriter, r *http.Request) {
	if s.entryLimited(w, r) {
		return
	}
	ref := r.PathValue("ref")
	if !isSSORef(ref) {
		s.notFound(w, r)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxACSBody)
	formErr := r.ParseForm()
	response, relay := r.PostForm.Get("SAMLResponse"), r.PostForm.Get("RelayState")
	if formErr == nil && s.crossSite(r) { // el reenvío sale igual para cualquier organización, exista o no
		noStore(w)
		action := "/sso/" + ref + "/saml/acs"
		// La página se envía sola: su formulario solo puede ir a esta dirección, no a cualquiera de jighub.
		w.Header().Set("Content-Security-Policy", contentPolicy(templ.GetNonce(r.Context()), s.origin+action))
		s.render(w, r, http.StatusOK, vcuentas.SamlBouncePage(vcuentas.SAMLBounceVM{AuthPage: vbase.AuthPage{Title: textos.CuentasEmpresaSAMLTerminando.T(r.Context()), Origin: s.origin}, Action: action, Response: response, RelayState: relay}))
		return
	}

	ctx := r.Context()
	// La ceremonia se consume antes de buscar nada: se gasta igual exista la organización o no.
	var d auth.OAuthData
	var takeErr error
	id, cerr := s.ceremonyID(r)
	if cerr == nil {
		d, takeErr = s.auth.TakeOAuth(ctx, id)
		s.auth.SetCookie(w, auth.CeremonyCookie, "", -1)
	}
	org, conn, ok := s.ssoLookup(r)
	if !ok || conn.Protocol != "saml" || s.accounts.SSOClient() == nil {
		s.notFound(w, r)
		return
	}
	exposed := cerr == nil && takeErr == nil && d.Provider == auth.SSOProvider(conn.ID) || s.ssoExposed(r, org)
	cu, logged := s.currentUser(r)
	back := "/entrar"
	// reject dice el motivo solo a quien ya puede saber que la organización existe; a los demás, el 404 de siempre.
	reject := func(to string, why error, stage string) {
		if !exposed {
			s.ssoAuditFail(r, org, conn, why, stage)
			s.notFound(w, r)
			return
		}
		s.ssoFailed(w, r, org, conn, to, why, stage)
	}
	if ok, err := s.auth.SSOAllowed(ctx, conn); err != nil || !ok {
		reject(back, accounts.EnterpriseClosed(s.cfg.AbuseContact), "empresas")
		return
	}
	if formErr != nil {
		reject(back, samlWhy(textos.CuentasEmpresaSAMLRespGrande.T), "formulario")
		return
	}

	var want string // ID de la petición que la respuesta debe contestar; vacío si la inició el proveedor
	switch {
	case cerr == nil:
		if takeErr == nil {
			back = s.ssoBack(ctx, org, cu, logged, d)
		}
		switch {
		case takeErr != nil:
			if !s.alreadyIn(w, r) {
				reject(back, takeErr, "ceremonia")
			}
			return
		case d.Provider != auth.SSOProvider(conn.ID) || d.State == "" || d.Nonce == "" || relay != d.State:
			reject(back, samlWhy(textos.CuentasEmpresaSAMLRelay.T), "relay")
			return
		}
		want = d.Nonce
	case conn.SamlIdpInitiated && conn.State == "active":
		// Respuesta que el proveedor mandó por su cuenta (desde su panel de aplicaciones): sin ceremonia, sin vincular ni probar.
		d = auth.OAuthData{Provider: auth.SSOProvider(conn.ID), IdPInitiated: true}
	default:
		if !s.alreadyIn(w, r) {
			reject(back, cerr, "ceremonia")
		}
		return
	}

	if d.LinkUser != nil && (!logged || cu.ID != *d.LinkUser) {
		reject("/entrar", samlWhy(textos.CuentasEmpresaSAMLOtraCuenta.T), "cuenta")
		return
	}
	cfg, err := s.accounts.SAMLConfig(conn, org.SsoRef)
	if err != nil {
		reject(back, err, "claves")
		return
	}
	res, err := sso.VerifySAMLResponse(cfg, response, want)
	if err != nil {
		if d.SSOTest { // quien prueba es dueño: el motivo le sirve para arreglar la configuración
			if rj, isRj := err.(*sso.SAMLRejection); isRj {
				slog.WarnContext(ctx, "sso: la respuesta SAML de prueba no es válida", "org", org.Slug, "error", rj) // con el detalle técnico
				reject(back, samlWhy(func(ctx context.Context) string { return textos.CuentasEmpresaSAMLPruebaNoValida.T(ctx, rj.Reason) }), "respuesta")
				return
			}
		}
		reject(back, err, "respuesta")
		return
	}
	if err := s.auth.ConsumeSAMLAssertion(ctx, conn, res.AssertionID, res.ExpiresAt); err != nil {
		if errors.Is(err, auth.ErrSAMLReplay) && d.LinkUser == nil && !d.SSOTest {
			s.auth.NoteSSOReplay(conn, res.Claims.Subject, clientIP(r))
		}
		s.ssoFailed(w, r, org, conn, back, err, "replay")
		return
	}
	s.ssoComplete(w, r, org, conn, cu, d, res.Claims, back)
}

// ---- acciones de la pantalla ----

// samlForm lee un formulario que puede traer unos metadatos pegados; el tope del XML lo comprueba sso.ParseIDPMetadata.
func (s *Server) samlForm(w http.ResponseWriter, r *http.Request) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxSAMLForm)
	if err := r.ParseForm(); err != nil {
		var big *http.MaxBytesError
		if errors.As(err, &big) {
			obs.CountBodyTooLarge()
			s.fail(w, r, http.StatusRequestEntityTooLarge, textos.CuentasEmpresaSAMLFormGrande.T(r.Context()), textos.CuentasEmpresaSAMLMetaGrande.T(r.Context()))
			return false
		}
		s.fail(w, r, http.StatusBadRequest, textos.CuentasEmpresaSAMLFormNo.T(r.Context()), textos.CuentasEmpresaSAMLRecarga.T(r.Context()))
		return false
	}
	return true
}

func samlInput(r *http.Request) accounts.SAMLInput {
	hours, _ := strconv.Atoi(formVal(r, "horas"))
	return accounts.SAMLInput{Name: formVal(r, "nombre"), MetadataXML: r.PostFormValue("metadatos_xml"), MetadataURL: formVal(r, "metadatos_url"),
		EntityID: formVal(r, "entity_id"), SSOURL: formVal(r, "sso_url"), Certs: r.PostFormValue("certificados"), AttrEmail: formVal(r, "attr_correo"), AttrName: formVal(r, "attr_nombre"),
		AllowedDomains: r.PostForm["dominio"], DefaultRole: authz.Role(formVal(r, "rol")), JIT: formVal(r, "alta") == "si", AcceptedAMR: formVal(r, "amr"), SessionHours: hours,
		SignRequests: formVal(r, "firmar") == "si", IdPInitiated: formVal(r, "iniciada") == "si"}
}

// samlKeep deja en el formulario lo que la persona escribió (los metadatos pegados incluidos).
func samlKeep(vm *vcuentas.SSOSettingsVM, in accounts.SAMLInput) {
	f := &vm.SAML.Form
	f.Name, f.AttrEmail, f.AttrName, f.AMR, f.JIT, f.SignRequests, f.IdPInitiated = in.Name, in.AttrEmail, in.AttrName, in.AcceptedAMR, in.JIT, in.SignRequests, in.IdPInitiated
	if !f.EntityLocked {
		f.EntityID = in.EntityID
	}
	f.SSOURL, f.Certs = in.SSOURL, in.Certs
	if in.DefaultRole.Valid() && in.DefaultRole != authz.RoleOwner {
		f.Role = in.DefaultRole
	}
	f.Domains = map[string]bool{}
	for _, d := range in.AllowedDomains {
		f.Domains[d] = true
	}
	if in.SessionHours > 0 {
		f.Hours = in.SessionHours
	}
	vm.SAML.MetaInput, vm.SAML.MetaURL = in.MetadataXML, in.MetadataURL
}

func (s *Server) samlRender(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, org store.Organization, in accounts.SAMLInput, fn func(vm *vcuentas.SSOSettingsVM)) {
	st, err := s.accounts.SSOState(r.Context(), c, org)
	if err != nil {
		s.finish(w, r, vcuentas.SsoBase(org), err, "")
		return
	}
	vm := s.ssoVM(w, r, u, c, org, st)
	vm.Protocol = "saml"
	vm.SAML = s.samlVM(org, st)
	samlKeep(&vm, in)
	fn(&vm)
	noStore(w)
	s.render(w, r, http.StatusOK, vcuentas.SsoSettingsPage(vm))
}

func (s *Server) samlSave(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.ssoLoad(w, r, c)
	if !ok || !s.samlForm(w, r) {
		return
	}
	in := samlInput(r)
	conn, err := s.accounts.SaveSAMLConnection(r.Context(), c, org, in)
	if accounts.KindOf(err) == accounts.KindInvalid { // un dato mal escrito: el formulario vuelve con lo escrito y el motivo
		s.samlRender(w, r, u, c, org, in, func(vm *vcuentas.SSOSettingsVM) { vm.FormErr = auth.Mensaje(r.Context(), err) })
		return
	}
	s.finish(w, r, vcuentas.SsoBase(org), err, ssoSavedMessage(r.Context(), conn))
}

// samlProbe lee los datos del proveedor (metadatos o campos) y enseña lo que entendió, sin guardar nada.
func (s *Server) samlProbe(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.ssoLoad(w, r, c)
	if !ok || !s.samlForm(w, r) {
		return
	}
	in := samlInput(r)
	probe, err := s.accounts.ProbeSAML(r.Context(), c, org, in)
	s.samlRender(w, r, u, c, org, in, func(vm *vcuentas.SSOSettingsVM) {
		if err != nil {
			vm.ProbeErr = auth.Mensaje(r.Context(), err)
			if !isUserFacing(err) {
				vm.ProbeErr = textos.CuentasEmpresaSAMLNoLeidos.T(r.Context())
			}
			return
		}
		pv := vcuentas.SamlProbeView{EntityID: probe.EntityID, SSOURL: probe.SSOURL, WantsSigned: probe.WantsSigned}
		for _, ce := range probe.Certs {
			pv.Certs = append(pv.Certs, certRow(ce))
		}
		vm.SAML.Probe = &pv
		// Lo leído de los metadatos rellena los campos a mano para revisarlos y guardar.
		if !vm.SAML.Form.EntityLocked {
			vm.SAML.Form.EntityID = probe.EntityID
		}
		vm.SAML.Form.SSOURL = probe.SSOURL
		vm.SAML.Form.Certs = ""
		for _, ce := range probe.Certs {
			vm.SAML.Form.Certs += strings.TrimSpace(sso.CertPEM(ce.B64)) + "\n"
		}
		vm.SAML.Form.Certs = strings.TrimSpace(vm.SAML.Form.Certs)
	})
}

func (s *Server) samlKeyPrepare(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.ssoLoad(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	s.finish(w, r, vcuentas.SsoBase(org), s.accounts.PrepareSAMLKey(r.Context(), c, org),
		textos.CuentasEmpresaSAMLPreparado.T(r.Context()))
}

func (s *Server) samlKeyActivate(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.ssoLoad(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	s.finish(w, r, vcuentas.SsoBase(org), s.accounts.ActivateSAMLKey(r.Context(), c, org), textos.CuentasEmpresaSAMLActivado.T(r.Context()))
}

func (s *Server) samlKeyDiscard(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.ssoLoad(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	s.finish(w, r, vcuentas.SsoBase(org), s.accounts.DiscardSAMLKey(r.Context(), c, org), textos.CuentasEmpresaSAMLDescartado.T(r.Context()))
}

// ---- ayudas de las plantillas ----

// ---- política compartida y textos que dependen del protocolo ----

func certRow(c sso.IDPCert) vcuentas.SamlCertRow {
	cv := certView(c.B64, c.NotAfter)
	return vcuentas.SamlCertRow{Subject: c.Subject, Fingerprint: c.Fingerprint, Cert: cv, Kind: vcuentas.CertPillKind(cv)}
}
