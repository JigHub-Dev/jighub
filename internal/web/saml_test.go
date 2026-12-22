package web_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"jighub/internal/auth"
	"jighub/internal/sso"
	"jighub/internal/sso/samltest"
)

// samlEnv es el servidor con el SSO listo para hablar con un proveedor SAML falso en proceso.
type samlEnv struct {
	*ssoEnv
	saml *samltest.IdP
}

func newSAMLEnv(t *testing.T) *samlEnv {
	t.Helper()
	return &samlEnv{ssoEnv: newSSOEnv(t), saml: samltest.New(t)}
}

const (
	samlACS    = origin + "/sso/" + ssoRef + "/saml/acs"
	samlSP     = origin + "/sso/" + ssoRef + "/saml/metadata"
	samlManage = "/orgs/equipo/seguridad/sso/saml"
)

// form es el formulario de una conexión SAML con los datos del proveedor a mano.
func (e *samlEnv) form() url.Values {
	return url.Values{"nombre": {"Okta de Acme"}, "entity_id": {e.saml.EntityID()}, "sso_url": {e.saml.SSOURL()}, "certificados": {e.saml.CertPEM()},
		"dominio": {"empresa.test"}, "rol": {"contributor"}, "alta": {"si"}, "amr": {"mfa"}, "horas": {"168"}}
}

// verifyDomain deja empresa.test verificado por la web, como lo haría su dueño.
func (e *samlEnv) verifyDomain(t *testing.T, ana *http.Cookie) {
	t.Helper()
	org := mustOrg(t, e.env)
	expect(t, e.do(t, "POST", "/orgs/equipo/seguridad/sso/dominios", url.Values{"dominio": {"empresa.test"}}, ana), 303)
	doms, err := e.q.ListOrgDomains(context.Background(), org.ID)
	if err != nil || len(doms) != 1 {
		t.Fatalf("dominios: %+v %v", doms, err)
	}
	e.dns[sso.ChallengeHost("empresa.test")] = []string{sso.ChallengeValue(doms[0].Token)}
	expect(t, e.do(t, "POST", "/orgs/equipo/seguridad/sso/dominios/"+doms[0].ID.String()+"/verificar", url.Values{}, ana), 303)
}

// post es do con encabezados de más (Origin, Sec-Fetch-Site…): el POST del proveedor al ACS viene de otro sitio.
func (e *samlEnv) post(t *testing.T, path string, form url.Values, hdr map[string]string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, origin+path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	n := e.n.Add(1)
	r.RemoteAddr = fmt.Sprintf("10.%d.%d.%d:4000", (n>>16)&255, (n>>8)&255, n&255)
	for _, c := range cookies {
		if c != nil {
			r.AddCookie(c)
		}
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

// flow recorre la entrada: abre start, lee la AuthnRequest como lo haría el proveedor, contesta con una respuesta (ajustable con
// tweak) y la entrega al ACS con la cookie de la ceremonia. Devuelve la respuesta del ACS y el campo SAMLResponse usado.
func (e *samlEnv) flow(t *testing.T, start string, tweak func(req samltest.Request, o *samltest.Options), cookies ...*http.Cookie) (*httptest.ResponseRecorder, string, *http.Cookie) {
	t.Helper()
	w := e.empezar(t, start, cookies...)
	loc, cer := hacia(t, w)
	if !strings.HasPrefix(loc, e.saml.SSOURL()+"?") {
		t.Fatalf("empezar %s: %d %s", start, w.Code, loc)
	}
	if !cer.HttpOnly {
		t.Fatal("la ceremonia viaja en una cookie HttpOnly")
	}
	req := e.saml.ReadRequest(t, loc, nil)
	if req.ACS != samlACS || req.Issuer != samlSP {
		t.Fatalf("la petición declara ACS %q y emisor %q", req.ACS, req.Issuer)
	}
	o := samltest.Options{ACS: samlACS, SPEntityID: samlSP, InResponseTo: req.ID, Sign: samltest.SignAssertion}
	if tweak != nil {
		tweak(req, &o)
	}
	resp := e.saml.Response(t, o)
	return e.deliver(t, resp, req.RelayState, append(cookies, cer)...), resp, cer
}

// deliver entrega una respuesta al ACS como el navegador de la persona: mismo origen, con sus cookies.
func (e *samlEnv) deliver(t *testing.T, resp, relay string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	return e.post(t, "/sso/"+ssoRef+"/saml/acs", url.Values{"SAMLResponse": {resp}, "RelayState": {relay}}, map[string]string{"Origin": origin, "Sec-Fetch-Site": "same-origin"}, cookies...)
}

// arm deja el SSO SAML activo por la web: dominio, conexión, entrada de prueba y activación.
func (e *samlEnv) arm(t *testing.T) {
	t.Helper()
	e.login(t)
	e.configure(t, e.form())
}

// configure es arm con la sesión de ana ya abierta.
func (e *samlEnv) configure(t *testing.T, form url.Values) {
	t.Helper()
	ana := e.cookie
	e.verifyDomain(t, ana)
	expect(t, e.do(t, "POST", samlManage, form, ana), 303)
	if c := e.conn(t); c.Protocol != "saml" || c.State != "draft" {
		t.Fatalf("la conexión nace SAML en borrador: %+v", c)
	}
	cb, _, _ := e.flow(t, "/sso/"+ssoRef+"/saml/entrar?prueba=1", nil, ana)
	if cb.Code != 303 || cb.Header().Get("Location") != "/orgs/equipo/seguridad/sso" {
		t.Fatalf("entrada de prueba: %d %s", cb.Code, cb.Header().Get("Location"))
	}
	expect(t, e.do(t, "POST", "/orgs/equipo/seguridad/sso/activar", url.Values{}, ana), 303)
	if c := e.conn(t); c.State != "active" {
		t.Fatalf("la conexión debe quedar activa: %+v", c)
	}
}

func TestSAMLPantallaMetadatosYRotacion(t *testing.T) {
	e := newSAMLEnv(t)
	e.login(t)
	ana := e.cookie
	ctx := context.Background()
	e.verifyDomain(t, ana)

	// Sin conexión: se elige protocolo y la pantalla de SAML da los dos datos que pide el proveedor.
	expect(t, e.get(t, "/orgs/equipo/seguridad/sso"), 200, "Protocolo de la conexión", "Conexión OIDC")
	expect(t, e.do(t, "GET", "/orgs/equipo/seguridad/sso?protocolo=saml", nil, ana), 200, "Conexión SAML", samlSP, samlACS, "Disponibles al guardar la conexión")
	expect(t, e.get(t, "/sso/"+ssoRef+"/saml/metadata"), 404)

	// «Leer los datos» con los metadatos del proveedor: enseña lo que entendió y no guarda.
	f := e.form()
	f.Del("entity_id")
	f.Del("sso_url")
	f.Del("certificados")
	f.Set("metadatos_xml", string(e.saml.MetadataXML()))
	expect(t, e.do(t, "POST", samlManage+"/leer", f, ana), 200, e.saml.EntityID(), e.saml.SSOURL(), "1 de firma")
	if _, err := e.q.GetSSOConnectionOfOrg(ctx, mustOrg(t, e.env).ID); err == nil {
		t.Fatal("leer no guarda")
	}
	// También desde su dirección (el servidor la descarga; el proveedor falso está en 127.0.0.1, permitido en las pruebas).
	f.Del("metadatos_xml")
	f.Set("metadatos_url", e.saml.MetadataURL())
	expect(t, e.do(t, "POST", samlManage+"/leer", f, ana), 200, e.saml.EntityID())

	// Un dominio sin verificar no se admite, y los datos escritos se conservan.
	bad := e.form()
	bad.Set("dominio", "sinverificar.test")
	expect(t, e.do(t, "POST", samlManage, bad, ana), 200, "no está verificado", "Okta de Acme")

	// Guardar con los metadatos pegados: nace en borrador con su par de claves del SP cifrado.
	w := e.do(t, "POST", samlManage, f, ana)
	expect(t, w, 303)
	page := expect(t, e.flashGet(t, w, "/orgs/equipo/seguridad/sso", ana), 200, "Conexión guardada", "Borrador", "Conexión SAML", "Certificado del SP", "Preparar un certificado nuevo",
		`data-copiar="`+samlSP+`"`, `data-copiar="`+samlACS+`"`, "Descargar el XML")
	conn := e.conn(t)
	if conn.Protocol != "saml" || conn.Issuer != e.saml.EntityID() || conn.SamlSsoUrl != e.saml.SSOURL() || len(conn.SamlIdpCerts) != 1 || conn.SamlSpCert == "" || len(conn.SamlSpKeySealed) == 0 {
		t.Fatalf("la conexión guardada: %+v", conn)
	}
	if strings.Contains(string(conn.SamlSpKeySealed), "PRIVATE KEY") || strings.Contains(page, "PRIVATE KEY") {
		t.Fatal("la clave privada del SP se guarda cifrada y no se muestra")
	}
	if conn.SamlIdpInitiated || conn.SamlSignRequests {
		t.Fatal("IdP-initiated y firma de peticiones nacen apagados")
	}
	if e.count(t, `SELECT count(*) FROM audit_events WHERE action = 'sso.connection.created' AND detail::text LIKE '%PRIVATE%'`) != 0 {
		t.Fatal("la auditoría no lleva claves")
	}

	// Los metadatos del SP son públicos: entityID, ACS y el certificado.
	md := e.get(t, "/sso/"+ssoRef+"/saml/metadata")
	body := expect(t, md, 200, samlSP, samlACS, "SPSSODescriptor")
	if !strings.Contains(md.Header().Get("Content-Type"), "xml") || strings.Contains(body, "PRIVATE") {
		t.Fatalf("metadatos: %s", md.Header().Get("Content-Type"))
	}
	if !strings.Contains(body, conn.SamlSpCert) {
		t.Fatal("los metadatos llevan el certificado actual del SP")
	}
	// El enlace de descarga de los ajustes baja el archivo, y su nombre no dice de qué organización es.
	expect(t, e.get(t, "/orgs/equipo/seguridad/sso"), 200, `/saml/metadata?descargar=1`)
	if cd := e.do(t, "GET", "/sso/"+ssoRef+"/saml/metadata?descargar=1", nil).Header().Get("Content-Disposition"); !strings.Contains(cd, `jighub-saml-metadata.xml`) {
		t.Fatalf("descarga de los metadatos: %q", cd)
	}
	// /sso/{ref}/entrar manda a la entrada SAML conservando la prueba; el callback de OIDC no existe para esta conexión.
	if w := e.do(t, "GET", "/sso/"+ssoRef+"/entrar?prueba=1", nil, ana); w.Code != 303 || w.Header().Get("Location") != "/sso/"+ssoRef+"/saml/entrar?prueba=1" {
		t.Fatalf("entrar: %d %s", w.Code, w.Header().Get("Location"))
	}
	expect(t, e.do(t, "GET", "/sso/"+ssoRef+"/callback?code=x&state=y", nil), 404)
	// No se mezclan protocolos: con una conexión SAML no se guarda una OIDC.
	expect(t, e.do(t, "POST", "/orgs/equipo/seguridad/sso", e.ssoForm(), ana), 200, "ya tiene una conexión SAML")
	// El proveedor (entityID) no cambia.
	other := e.form()
	other.Set("entity_id", "https://otro.example/entity")
	expect(t, e.do(t, "POST", samlManage, other, ana), 200, "no se cambia")

	// Activar pide la entrada de prueba; cambiar los certificados o los atributos la borra.
	cb, _, _ := e.flow(t, "/sso/"+ssoRef+"/saml/entrar?prueba=1", nil, ana)
	expect(t, e.flashGet(t, cb, "/orgs/equipo/seguridad/sso", ana), 200, "Prueba superada", "ana@empresa.test")
	if !e.conn(t).TestedAt.Valid {
		t.Fatal("la prueba queda anotada")
	}
	f = e.form()
	f.Set("attr_correo", "mail")
	expect(t, e.do(t, "POST", samlManage, f, ana), 303)
	if e.conn(t).TestedAt.Valid {
		t.Fatal("cambiar un atributo borra la prueba")
	}
	expect(t, e.do(t, "POST", samlManage, e.form(), ana), 303)

	// Rotación del certificado del SP: preparar (ya sale en los metadatos), no se prepara dos veces, activar o descartar.
	old := e.conn(t).SamlSpCert
	expect(t, e.do(t, "POST", samlManage+"/certificado/preparar", url.Values{}, ana), 303)
	conn = e.conn(t)
	if conn.SamlSpNextCert == "" || conn.SamlSpCert != old {
		t.Fatalf("preparado: %+v", conn)
	}
	if b := expect(t, e.get(t, "/sso/"+ssoRef+"/saml/metadata"), 200); !strings.Contains(b, conn.SamlSpNextCert) || !strings.Contains(b, old) {
		t.Fatal("los metadatos publican el certificado actual y el siguiente")
	}
	w = e.do(t, "POST", samlManage+"/certificado/preparar", url.Values{}, ana)
	expect(t, e.flashGet(t, w, "/orgs/equipo/seguridad/sso", ana), 200, "Ya hay un certificado nuevo preparado")
	expect(t, e.do(t, "POST", samlManage+"/certificado/descartar", url.Values{}, ana), 303)
	if e.conn(t).SamlSpNextCert != "" {
		t.Fatal("descartado")
	}
	expect(t, e.do(t, "POST", samlManage+"/certificado/preparar", url.Values{}, ana), 303)
	next := e.conn(t).SamlSpNextCert
	expect(t, e.do(t, "POST", samlManage+"/certificado/activar", url.Values{}, ana), 303)
	conn = e.conn(t)
	if conn.SamlSpCert != next || conn.SamlSpNextCert != "" || conn.TestedAt.Valid {
		t.Fatalf("activado: el nuevo es el actual y se pide otra prueba: %+v", conn)
	}
	for _, a := range []string{"sso.saml.key.prepared", "sso.saml.key.activated", "sso.saml.key.discarded"} {
		if e.audited(t, a) == 0 {
			t.Errorf("falta %s en la auditoría", a)
		}
	}

	// Solo dueños.
	reader := e.addUser(t, "lola", "reader", false)
	lola := e.loginAs(t, reader.Handle)
	expect(t, e.do(t, "POST", samlManage+"/certificado/preparar", url.Values{}, lola), 404)
	expect(t, e.do(t, "POST", samlManage, e.form(), lola), 404)
}

func TestSAMLMetadatosGrandesEnElFormulario(t *testing.T) {
	e := newSAMLEnv(t)
	e.login(t)
	ana := e.cookie
	e.verifyDomain(t, ana)

	// Cerca de 512 KiB de XML que al codificarse casi se triplica: pasa del tope de formularios y entra igual.
	padded := func(size int) url.Values {
		md := string(e.saml.MetadataXML())
		f := e.form()
		f.Set("metadatos_xml", md+"<!--"+strings.Repeat("<\n", (size-len(md)-7)/2)+"-->")
		return f
	}
	big := padded(sso.MaxMetadata)
	if n := len(big.Encode()); n <= 3*sso.MaxMetadata-64<<10 || n > 3*sso.MaxMetadata+64<<10 {
		t.Fatalf("el formulario de la prueba ocupa %d", n)
	}
	expect(t, e.do(t, "POST", samlManage+"/leer", big, ana), 200, e.saml.EntityID(), "1 de firma")
	expect(t, e.do(t, "POST", samlManage+"/leer", padded(sso.MaxMetadata+1024), ana), 200, "no pueden pasar de 512 KiB")
	expect(t, e.do(t, "POST", samlManage, big, ana), 303)
}

func TestSAMLEntradaYAltaAlPrimerAcceso(t *testing.T) {
	e := newSAMLEnv(t)
	e.arm(t)
	ctx := context.Background()

	// Primera entrada de alguien sin cuenta: cuenta nueva, rol de la conexión, sesión marcada como SSO.
	cb, _, cer := e.flow(t, "/sso/"+ssoRef+"/saml/entrar", func(_ samltest.Request, o *samltest.Options) {
		o.NameID, o.Email, o.Name = "nora@empresa.test", "nora@empresa.test", "Nora Ejemplo"
	})
	if cb.Code != http.StatusSeeOther || cb.Header().Get("Location") != "/orgs/equipo/proyectos" {
		t.Fatalf("acs: %d %s", cb.Code, cb.Header().Get("Location"))
	}
	ses := cookieOf(cb, auth.CookieName)
	if ses == nil || !ses.HttpOnly {
		t.Fatal("debe abrirse una sesión con cookie HttpOnly")
	}
	if cookieOf(cb, auth.CeremonyCookie) != nil {
		t.Fatal("la cookie de la ceremonia se borra al terminar")
	}
	nora, err := e.q.GetUserByHandle(ctx, "nora")
	if err != nil {
		t.Fatalf("la cuenta nueva: %v", err)
	}
	if e.count(t, `SELECT count(*) FROM sessions WHERE user_id = $1 AND sso_connection_id IS NOT NULL`, nora.ID) != 1 {
		t.Fatal("la sesión queda marcada como SSO")
	}
	if e.audited(t, "sso.jit") != 1 || e.audited(t, "sso.login") != 1 {
		t.Fatal("el alta y la entrada se auditan")
	}
	// La ceremonia es de un solo uso: repetir la petición con la misma cookie no entra.
	again := e.deliver(t, "x", "y", cer)
	if again.Code != 303 || again.Header().Get("Location") != "/entrar" || cookieOf(again, auth.CookieName) != nil {
		t.Fatalf("la ceremonia ya se usó: %d %s", again.Code, again.Header().Get("Location"))
	}

	// Segunda entrada: la misma cuenta, sin alta.
	cb, _, _ = e.flow(t, "/sso/"+ssoRef+"/saml/entrar", func(_ samltest.Request, o *samltest.Options) {
		o.NameID, o.Email, o.Name = "nora@empresa.test", "nora@empresa.test", "Nora Ejemplo"
	})
	if cb.Code != 303 || cookieOf(cb, auth.CookieName) == nil || e.count(t, `SELECT count(*) FROM users WHERE handle = 'nora'`) != 1 || e.audited(t, "sso.jit") != 1 {
		t.Fatalf("segunda entrada: %d", cb.Code)
	}

	// Con una sesión abierta (la de Ana, de arm) y su consentimiento, la entrada vincula esa cuenta (misma persona, otra identidad).
	users := e.count(t, `SELECT count(*) FROM users`)
	form := e.pantalla(t, "/sso/"+ssoRef+"/saml/entrar", e.cookie)
	loc, cerAna := hacia(t, e.do(t, http.MethodPost, "/sso/"+ssoRef+"/vincular", form, e.cookie))
	req := e.saml.ReadRequest(t, loc, nil)
	cb = e.deliver(t, e.saml.Response(t, samltest.Options{ACS: samlACS, SPEntityID: samlSP, InResponseTo: req.ID, Sign: samltest.SignAssertion}), req.RelayState, e.cookie, cerAna)
	if cb.Code != 303 || cb.Header().Get("Location") == "/entrar" {
		t.Fatalf("vincular: %d %s", cb.Code, cb.Header().Get("Location"))
	}
	if e.count(t, `SELECT count(*) FROM users`) != users || e.count(t, `SELECT count(*) FROM identities WHERE user_id = $1 AND provider = $2`,
		mustUser(t, e.env, "ana").ID, auth.SSOProvider(e.conn(t).ID)) != 1 {
		t.Fatal("la identidad queda ligada a Ana y no nace otra cuenta")
	}
}

func TestSAMLRechazosEnLaWeb(t *testing.T) {
	e := newSAMLEnv(t)
	e.arm(t)
	ctx := context.Background()
	users := e.count(t, `SELECT count(*) FROM users`)
	failed := e.audited(t, "sso.login.failed")

	rechazada := func(t *testing.T, cb *httptest.ResponseRecorder, why string) {
		t.Helper()
		if cb.Code != http.StatusSeeOther || cb.Header().Get("Location") != "/entrar" {
			t.Fatalf("%d %s", cb.Code, cb.Header().Get("Location"))
		}
		if cookieOf(cb, auth.CookieName) != nil {
			t.Fatal("no debe abrirse sesión")
		}
		if e.count(t, `SELECT count(*) FROM users`) != users {
			t.Fatal("no debe crearse una cuenta")
		}
		failed++
		if got := e.audited(t, "sso.login.failed"); got != failed {
			t.Fatalf("sso.login.failed: %d, se esperaba %d", got, failed)
		}
		if why != "" {
			expect(t, e.flashGet(t, cb, "/entrar"), 200, why)
		}
	}
	malo := func(o *samltest.Options) { o.NameID, o.Email = "malo@empresa.test", "malo@empresa.test" }
	run := func(name, why string, tweak func(req samltest.Request, o *samltest.Options)) {
		t.Run(name, func(t *testing.T) {
			cb, _, _ := e.flow(t, "/sso/"+ssoRef+"/saml/entrar", func(req samltest.Request, o *samltest.Options) {
				malo(o)
				if tweak != nil {
					tweak(req, o)
				}
			})
			rechazada(t, cb, why)
		})
	}

	run("firma de otra clave", "", func(_ samltest.Request, o *samltest.Options) { o.Signer = e.saml.Other })
	run("aserción sin firmar", "", func(_ samltest.Request, o *samltest.Options) { o.Sign = samltest.SignNone })
	run("InResponseTo desconocido", "", func(_ samltest.Request, o *samltest.Options) { o.InResponseTo = "_de-otra-peticion" })
	run("audiencia ajena", "", func(_ samltest.Request, o *samltest.Options) { o.Audience = "https://otro.example/sp" })
	run("destino ajeno", "", func(_ samltest.Request, o *samltest.Options) { o.Destination = "https://otro.example/acs" })
	run("recipient ajeno", "", func(_ samltest.Request, o *samltest.Options) { o.Recipient = "https://otro.example/acs" })
	run("aserción vencida", "", func(_ samltest.Request, o *samltest.Options) {
		o.Now = time.Now().Add(-2 * time.Hour)
		o.NotBefore, o.NotOnOrAfter, o.SubjectNotOnOrAfter = o.Now.Add(-time.Minute), o.Now.Add(5*time.Minute), o.Now.Add(5*time.Minute)
	})
	run("dominio que la conexión no admite", "dominio verificado", func(_ samltest.Request, o *samltest.Options) { o.NameID, o.Email = "malo@otra.test", "malo@otra.test" })

	t.Run("RelayState ajeno", func(t *testing.T) {
		w := e.do(t, "GET", "/sso/"+ssoRef+"/saml/entrar", nil)
		cer := cookieOf(w, auth.CeremonyCookie)
		req := e.saml.ReadRequest(t, w.Header().Get("Location"), nil)
		o := samltest.Options{ACS: samlACS, SPEntityID: samlSP, InResponseTo: req.ID}
		malo(&o)
		rechazada(t, e.deliver(t, e.saml.Response(t, o), "otro-relay", cer), "")
	})
	t.Run("sin ceremonia y sin IdP-initiated", func(t *testing.T) {
		o := samltest.Options{ACS: samlACS, SPEntityID: samlSP}
		malo(&o)
		rechazada(t, e.deliver(t, e.saml.Response(t, o), ""), "")
	})
	t.Run("repetir la aserción", func(t *testing.T) {
		fixed := func(_ samltest.Request, o *samltest.Options) {
			o.AssertionID = "_aserción-fija-1"
			o.NameID, o.Email = "fijo@empresa.test", "fijo@empresa.test"
		}
		cb, resp, _ := e.flow(t, "/sso/"+ssoRef+"/saml/entrar", fixed)
		if cb.Code != 303 || cb.Header().Get("Location") != "/orgs/equipo/proyectos" {
			t.Fatalf("la primera vale: %d %s", cb.Code, cb.Header().Get("Location"))
		}
		// La primera entrega es legítima (alta automática): es la única cuenta que puede aparecer.
		users++
		if e.count(t, `SELECT count(*) FROM users`) != users || e.count(t, `SELECT count(*) FROM users WHERE email = 'fijo@empresa.test'`) != 1 {
			t.Fatal("la primera entrega da de alta solo a fijo@empresa.test")
		}
		// Otra ceremonia, la misma respuesta: la aserción ya se usó (su InResponseTo tampoco corresponde).
		w := e.do(t, "GET", "/sso/"+ssoRef+"/saml/entrar", nil)
		cer := cookieOf(w, auth.CeremonyCookie)
		req := e.saml.ReadRequest(t, w.Header().Get("Location"), nil)
		rechazada(t, e.deliver(t, resp, req.RelayState, cer), "")
		if e.count(t, `SELECT count(*) FROM sso_saml_assertions WHERE assertion_id = '_aserción-fija-1'`) != 1 {
			t.Fatal("el ID de la aserción queda anotado una vez")
		}
		// Misma aserción con la petición correcta: se rechaza por repetida, no por otra cosa.
		cb, _, _ = e.flow(t, "/sso/"+ssoRef+"/saml/entrar", fixed)
		rechazada(t, cb, "ya se usó")
	})
	t.Run("desde otro sitio se reenvía y no se procesa", func(t *testing.T) {
		loc, cer := hacia(t, e.empezar(t, "/sso/"+ssoRef+"/saml/entrar"))
		req := e.saml.ReadRequest(t, loc, nil)
		o := samltest.Options{ACS: samlACS, SPEntityID: samlSP, InResponseTo: req.ID, NameID: "xsite@empresa.test", Email: "xsite@empresa.test"}
		resp := e.saml.Response(t, o)
		before := e.audited(t, "sso.login")
		// Sin la cookie (SameSite=Lax no viaja en un POST de otro sitio) y con el Origin del proveedor.
		x := e.post(t, "/sso/"+ssoRef+"/saml/acs", url.Values{"SAMLResponse": {resp}, "RelayState": {req.RelayState}}, map[string]string{"Origin": e.saml.Server.URL, "Sec-Fetch-Site": "cross-site"})
		body := expect(t, x, 200, `name="SAMLResponse"`, "saml-reenvio", "Continuar")
		if !strings.Contains(body, `action="/sso/`+ssoRef+`/saml/acs"`) || cookieOf(x, auth.CookieName) != nil || e.audited(t, "sso.login") != before {
			t.Fatal("el reenvío no entra a nadie")
		}
		if csp := x.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "form-action "+origin+"/sso/"+ssoRef+"/saml/acs;") {
			t.Fatalf("el formulario del reenvío solo puede ir al ACS: %s", csp)
		}
		// La segunda petición, ya desde jighub y con la cookie de la ceremonia, sí entra.
		nu := cookieOf(e.deliver(t, resp, req.RelayState, cer), auth.CookieName)
		if nu == nil {
			t.Fatal("tras el reenvío entra (dominio verificado, alta automática)")
		}
		users++
		if e.count(t, `SELECT count(*) FROM users`) != users || e.count(t, `SELECT count(*) FROM users WHERE email = 'xsite@empresa.test'`) != 1 {
			t.Fatal("el reenvío da de alta solo a xsite@empresa.test")
		}
	})
	t.Run("respuesta enorme", func(t *testing.T) {
		w := e.do(t, "GET", "/sso/"+ssoRef+"/saml/entrar", nil)
		cer := cookieOf(w, auth.CeremonyCookie)
		req := e.saml.ReadRequest(t, w.Header().Get("Location"), nil)
		// Por encima del tope del ACS la corta la capa de entrada (413) antes de leerla.
		big := e.deliver(t, strings.Repeat("A", 2<<20), req.RelayState, cer)
		if big.Code != http.StatusRequestEntityTooLarge || cookieOf(big, auth.CookieName) != nil || e.count(t, `SELECT count(*) FROM users`) != users {
			t.Fatalf("2 MiB: %d", big.Code)
		}
		// Dentro del tope del ACS pero con un SAMLResponse de más de 1 MiB: llega al verificador, que la rechaza y queda auditada.
		rechazada(t, e.deliver(t, strings.Repeat("A", 1<<20+8<<10), req.RelayState, cer), "")
	})
	t.Run("conexión en borrador", func(t *testing.T) {
		conn := e.conn(t)
		if _, err := e.pl.Exec(ctx, `UPDATE sso_connections SET state = 'draft' WHERE id = $1`, conn.ID); err != nil {
			t.Fatal(err)
		}
		defer e.pl.Exec(ctx, `UPDATE sso_connections SET state = 'active' WHERE id = $1`, conn.ID)
		w := e.do(t, "GET", "/sso/"+ssoRef+"/saml/entrar", nil)
		if w.Code != 303 || w.Header().Get("Location") != "/entrar" || strings.Contains(w.Header().Get("Location"), e.saml.SSOURL()) {
			t.Fatalf("en borrador no se entra: %d %s", w.Code, w.Header().Get("Location"))
		}
		failed++
	})
	t.Run("rutas de otra organización o sin SAML: 404", func(t *testing.T) {
		nadie := strings.Repeat("0", 32) // con la forma de sso_ref, pero de ninguna organización
		for _, ref := range []string{"no-existe", nadie} {
			for _, p := range []string{"/sso/" + ref + "/saml/entrar", "/sso/" + ref + "/saml/metadata"} {
				if w := e.do(t, "GET", p, nil); w.Code != 404 {
					t.Errorf("%s: %d", p, w.Code)
				}
			}
		}
		propio := map[string]string{"Origin": origin, "Sec-Fetch-Site": "same-origin"}
		acs := func(ref string, hdr map[string]string, want int) {
			t.Helper()
			w := e.post(t, "/sso/"+ref+"/saml/acs", url.Values{"SAMLResponse": {"x"}}, hdr)
			if w.Code != want || strings.Contains(w.Body.String(), "saml-reenvio") {
				t.Errorf("acs %s (%v): %d, se esperaba %d", ref, hdr, w.Code, want)
			}
		}
		acs(nadie, nil, 404)
		acs(nadie, propio, 404)
		// «no-existe» no tiene la forma de sso_ref: su ruta no es un ACS y sin origen se rechaza como cualquier POST. Lo decide
		// la forma sola, sin mirar la base, así que no dice nada de ninguna organización.
		acs("no-existe", nil, 403)
		acs("no-existe", propio, 404)
	})
}

// Un {ref} que no tiene la forma de sso_ref no llega a la página de reenvío: su action se envía solo y el navegador, con las cookies
// de la persona, lee "\\" como "/", resuelve los ".." y corta en "?" o "#", así que apuntaría a otra ruta de jighub. Se prueba desde
// otro origen y con el Origin propio (la forma se mira también en samlACS, no solo en la excepción de origen).
func TestSAMLReenvioSoloAlACS(t *testing.T) {
	e := newSAMLEnv(t)
	refs := []string{
		`x%5C..%5Cnada`, `x%5c..%5cnada`,
		`..%5C..%5Cacme%5Cweb%5Caprobaciones%5C1%5Caprobar%3F`, `..%5C..%5Cajustes%5Csesiones%5Ccerrar-otras%23`,
		`..%2F..%2Fcuenta`, "x%3F", "x%23", ssoRef + "%3F", ssoRef + "%23", ssoRef + `%5C..`, "no-existe", strings.ToUpper(ssoRef),
	}
	for _, origen := range []string{"https://ajeno.example", origin} {
		for _, ref := range refs {
			w := e.post(t, "/sso/"+ref+"/saml/acs", url.Values{"SAMLResponse": {"x"}}, map[string]string{"Origin": origen, "Sec-Fetch-Site": "cross-site"})
			if w.Code == http.StatusOK || strings.Contains(w.Body.String(), "saml-reenvio") {
				t.Errorf("%s desde %s: %d %s", ref, origen, w.Code, w.Body.String())
			}
		}
	}
}

// Un identificador válido que no es de nadie responde igual que el de una organización con SAML: el reenvío no mira la base y, ya
// desde jighub, una organización privada contesta el mismo 404.
func TestSAMLReenvioNoDelataSiExiste(t *testing.T) {
	e := newSAMLEnv(t)
	e.arm(t)
	nadie := strings.Repeat("0", 32)
	nonce := regexp.MustCompile(`nonce="[^"]*"`)
	pedir := func(ref, origen, sitio string) (int, string) {
		w := e.post(t, "/sso/"+ref+"/saml/acs", url.Values{"SAMLResponse": {"x"}, "RelayState": {"y"}}, map[string]string{"Origin": origen, "Sec-Fetch-Site": sitio})
		return w.Code, strings.ReplaceAll(nonce.ReplaceAllString(w.Body.String(), ""), ref, "REF")
	}
	comparar := func(paso, origen, sitio string, want int) {
		code, body := pedir(ssoRef, origen, sitio)
		otroCode, otroBody := pedir(nadie, origen, sitio)
		if code != want || otroCode != want || body != otroBody {
			t.Errorf("%s: existe %d, no existe %d, mismo cuerpo %v", paso, code, otroCode, body == otroBody)
		}
	}
	comparar("reenvío", "https://ajeno.example", "cross-site", http.StatusOK)
	if _, err := e.pl.Exec(context.Background(), `UPDATE organizations SET private = true WHERE slug = 'equipo'`); err != nil {
		t.Fatal(err)
	}
	comparar("reenvío de una privada", "https://ajeno.example", "cross-site", http.StatusOK)
	comparar("desde jighub, privada", origin, "same-origin", http.StatusNotFound)
}

func TestSAMLIniciadaPorElProveedor(t *testing.T) {
	e := newSAMLEnv(t)
	e.arm(t)
	ctx := context.Background()
	conn := e.conn(t)
	o := samltest.Options{ACS: samlACS, SPEntityID: samlSP, NameID: "idp@empresa.test", Email: "idp@empresa.test", Name: "Entra Desde Panel"}

	// Apagado (lo normal): sin ceremonia no entra nadie.
	if w := e.deliver(t, e.saml.Response(t, o), ""); w.Code != 303 || cookieOf(w, auth.CookieName) != nil {
		t.Fatalf("apagado: %d", w.Code)
	}
	// Encendido, con la conexión probada y activa: se acepta si la respuesta no pretende contestar a una petición, pero la
	// sesión no se abre hasta pulsar el botón (quien controla el proveedor podría estar metiendo a otra persona).
	f := e.form()
	f.Set("iniciada", "si")
	expect(t, e.do(t, "POST", samlManage, f, e.cookie), 303)
	if _, err := e.pl.Exec(ctx, `UPDATE sso_connections SET tested_at = now(), state = 'active' WHERE id = $1`, conn.ID); err != nil {
		t.Fatal(err)
	}
	w := e.deliver(t, e.saml.Response(t, o), "")
	expect(t, w, 200, "Confirma la entrada", "Entrar como", "Cancelar")
	if cookieOf(w, auth.CookieName) != nil {
		t.Fatal("iniciada por el proveedor: no abre sesión sin preguntar")
	}
	if ok := e.aceptar(t, w); ok.Code != 303 || cookieOf(ok, auth.CookieName) == nil {
		t.Fatalf("iniciada por el proveedor, aceptada: %d %s", ok.Code, ok.Header().Get("Location"))
	}
	// Con un InResponseTo que no corresponde a ninguna petición de esta persona, no.
	o.InResponseTo = "_inventado"
	o.AssertionID = ""
	if w := e.deliver(t, e.saml.Response(t, o), ""); cookieOf(w, auth.CookieName) != nil {
		t.Fatal("una respuesta que dice contestar a una petición necesita esa ceremonia")
	}
}

// Con otra sesión abierta, la entrada empezada en el panel del proveedor no la cambia sin preguntar.
func TestSAMLIniciadaPorElProveedorPreguntaAntesDeCambiarDeCuenta(t *testing.T) {
	e := newSAMLEnv(t)
	e.arm(t)
	ctx := context.Background()
	conn := e.conn(t)
	f := e.form()
	f.Set("iniciada", "si")
	expect(t, e.do(t, "POST", samlManage, f, e.cookie), 303)
	if _, err := e.pl.Exec(ctx, `UPDATE sso_connections SET tested_at = now(), state = 'active' WHERE id = $1`, conn.ID); err != nil {
		t.Fatal(err)
	}
	ana := e.cookie
	o := samltest.Options{ACS: samlACS, SPEntityID: samlSP, NameID: "otra@empresa.test", Email: "otra@empresa.test", Name: "Otra Persona"}

	w := e.deliver(t, e.saml.Response(t, o), "", ana)
	if cookieOf(w, auth.CookieName) != nil {
		t.Fatal("no debe cambiar la sesión sin preguntar")
	}
	pending := cookieOf(w, "jighub_cambio_sso")
	expect(t, w, 200, `action="/sso/cambiar"`, "Entrar como", "Seguir como")
	if pending == nil || !pending.HttpOnly {
		t.Fatal("la sesión pendiente viaja en una cookie HttpOnly")
	}
	hdr := map[string]string{"Origin": origin, "Sec-Fetch-Site": "same-origin"}
	// Aceptar abre la sesión que estaba pendiente.
	yes := e.post(t, "/sso/cambiar", url.Values{"accion": {"entrar"}, "org": {"equipo"}}, hdr, ana, pending)
	if c := cookieOf(yes, auth.CookieName); yes.Code != 303 || c == nil || !strings.HasSuffix(pending.Value, "."+c.Value) {
		t.Fatalf("entrar: %d", yes.Code)
	}
	// Rechazar la cierra: ya no sirve.
	o.AssertionID = ""
	w = e.deliver(t, e.saml.Response(t, o), "", ana)
	pending = cookieOf(w, "jighub_cambio_sso")
	if pending == nil {
		t.Fatalf("segunda entrada: %d", w.Code)
	}
	no := e.post(t, "/sso/cambiar", url.Values{"accion": {"seguir"}, "org": {"equipo"}}, hdr, ana, pending)
	if no.Code != 303 || cookieOf(no, auth.CookieName) != nil {
		t.Fatalf("seguir: %d", no.Code)
	}
	_, token, _ := strings.Cut(pending.Value, ".")
	if e.viva(t, token) {
		t.Error("la sesión descartada sigue valiendo")
	}
	// Ignorada, dura minutos; y salir la cierra.
	o.AssertionID = ""
	w = e.deliver(t, e.saml.Response(t, o), "", ana)
	pending = cookieOf(w, "jighub_cambio_sso")
	_, token, _ = strings.Cut(pending.Value, ".")
	var long bool
	if err := e.pl.QueryRow(ctx, `SELECT expires_at > now() + interval '15 minutes' FROM sessions ORDER BY created_at DESC LIMIT 1`).Scan(&long); err != nil || long {
		t.Errorf("la sesión pendiente debe caducar pronto (%v)", err)
	}
	e.post(t, "/salir", url.Values{}, hdr, ana, pending)
	if e.viva(t, token) {
		t.Error("salir deja viva la sesión pendiente")
	}
}
