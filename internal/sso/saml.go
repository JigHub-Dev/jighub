package sso

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/jonboulle/clockwork"
	dsig "github.com/russellhaering/goxmldsig"
	saml2 "jighub/third_party/gosaml2"
	"jighub/third_party/gosaml2/types"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// SAML 2.0 como segundo protocolo del SSO por organización. jighub es el SP (proveedor de servicio): manda a la persona al
// proveedor de identidad (IdP) con una AuthnRequest por HTTP-Redirect y recibe la respuesta por HTTP-POST en el ACS.
//
// La firma y el XML los verifica russellhaering/gosaml2 con goxmldsig (por qué esa librería: docs/DECISIONES.md). Lo que esa
// librería deja al llamador, y se hace aquí, es: InResponseTo ligado a la petición, Destination obligatorio, una sola aserción,
// al menos un elemento firmado y validado, audiencia obligatoria, tolerancia de reloj pequeña y propia, ventana de validez
// acotada, rechazo de SHA-1, del DTD y de lo comprimido, y la identidad (NameID estable, correo, nombre, `amr`). El anti-replay
// del ID de la aserción lo guarda quien llama (internal/auth) en Postgres.

// SAMLSkew es la tolerancia de reloj entre jighub y el proveedor, hacia los dos lados.
const SAMLSkew = 90 * time.Second

const (
	// maxSAMLResponse es lo más grande que se acepta del campo SAMLResponse (base64): una respuesta con muchos grupos puede pasar de 100 KiB.
	maxSAMLResponse = 1 << 20
	// maxAssertionLife es lo más que puede durar la ventana de una aserción. Guardar su ID hasta que venza solo es seguro si la ventana es corta.
	maxAssertionLife = 24 * time.Hour
)

// SAMLConfig es lo que hace falta para hablar con el proveedor de una conexión SAML.
type SAMLConfig struct {
	IDPEntityID  string
	SSOURL       string
	IDPCerts     []string // base64 DER
	SPEntityID   string   // la dirección de los metadatos del SP
	ACSURL       string
	Key          *SPKey // actual
	Next         *SPKey // siguiente (rotación), puede ser nil
	SignRequests bool
	// ForceAuthn pide en la AuthnRequest que el proveedor vuelva a identificar a la persona («confirma que eres tú»).
	ForceAuthn bool
	AttrEmail  string
	AttrName   string
	AttrGroups string
	// Now permite fijar la hora en las pruebas; vacío es time.Now.
	Now func() time.Time
}

func (c SAMLConfig) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// SAMLRejection es el rechazo de una respuesta SAML. Reason es un texto corto y seguro de mostrar a quien administra la
// conexión (en la entrada de prueba); Err es el detalle técnico, que solo va al registro y a la auditoría.
type SAMLRejection struct {
	Reason string // en español: registro y auditoría; la web usa Mensaje
	Err    error
	say    func(context.Context) string
}

// Mensaje es Reason en el idioma de ctx.
func (r *SAMLRejection) Mensaje(ctx context.Context) string {
	if r.say == nil {
		return r.Reason
	}
	return r.say(ctx)
}

func (r *SAMLRejection) Error() string {
	if r.Err != nil {
		return r.Reason + ": " + r.Err.Error()
	}
	return r.Reason
}
func (r *SAMLRejection) Unwrap() error { return r.Err }

func reject(say func(context.Context) string, err error) *SAMLRejection {
	return &SAMLRejection{Reason: say(idioma.Con(context.Background(), "es")), Err: err, say: say}
}

// errDato es un error con datos dicho en los dos idiomas: Error va en español (registro y API) y Mensaje en el de ctx.
type errDato struct {
	say   func(context.Context) string
	cause error
}

func (e *errDato) Error() string { return e.Mensaje(idioma.Con(context.Background(), "es")) }
func (e *errDato) Unwrap() error { return e.cause }

// Mensaje es el error en el idioma de ctx, con su causa técnica detrás si la tiene.
func (e *errDato) Mensaje(ctx context.Context) string {
	if e.cause != nil {
		return e.say(ctx) + ": " + e.cause.Error()
	}
	return e.say(ctx)
}

// Mensaje es lo que hay que enseñar de un error de este paquete en el idioma de ctx.
func Mensaje(ctx context.Context, err error) string {
	var own interface{ Mensaje(context.Context) string }
	if errors.As(err, &own) {
		return own.Mensaje(ctx)
	}
	return idioma.Mensaje(ctx, err)
}

// SAMLResult es una respuesta ya verificada.
type SAMLResult struct {
	Claims       Claims
	AssertionID  string
	ExpiresAt    time.Time // hasta cuándo hay que recordar el ID de la aserción
	InResponseTo string    // vacío en una respuesta iniciada por el proveedor
	NameIDFormat string
}

// provider arma el SP de gosaml2. skewed pone el reloj de gosaml2 atrasado SAMLSkew: tolera una respuesta que llega un poco
// tarde a los vencimientos que gosaml2 comprueba por su cuenta (el de la confirmación del sujeto).
func (c SAMLConfig) provider(key *SPKey, skewed bool) (*saml2.SAMLServiceProvider, error) {
	var roots []*x509.Certificate
	for _, b := range c.IDPCerts {
		_, cert, err := ParseCert(b)
		if err != nil {
			return nil, err
		}
		roots = append(roots, cert)
	}
	if len(roots) == 0 {
		return nil, idioma.NuevoError(textos.EnjambreAccesoSamlSinCertificados)
	}
	sp := &saml2.SAMLServiceProvider{
		IdentityProviderSSOURL:      c.SSOURL,
		IdentityProviderSSOBinding:  bindingRedirect,
		IdentityProviderIssuer:      c.IDPEntityID,
		ServiceProviderIssuer:       c.SPEntityID,
		AssertionConsumerServiceURL: c.ACSURL,
		AudienceURI:                 c.SPEntityID,
		IDPCertificateStore:         &dsig.MemoryX509CertificateStore{Roots: roots},
		SignAuthnRequests:           c.SignRequests,
		ForceAuthn:                  c.ForceAuthn,
		AllowMissingAttributes:      true,
		MaximumDecompressedBodySize: 1 << 20,
		MaximumXMLTokens:            20000,
	}
	var base clockwork.Clock = clockwork.NewRealClock()
	if c.Now != nil {
		base = clockwork.NewFakeClockAt(c.Now())
	}
	var lag time.Duration
	if skewed {
		lag = SAMLSkew
	}
	sp.Clock = dsig.NewFakeClock(lagClock{base, lag})
	if key != nil {
		if err := sp.SetSPKeyStore(&saml2.KeyStore{Signer: key.Key, Cert: key.CertDER}); err != nil {
			return nil, err
		}
		// gosaml2 descifra con SPKeyStore (el campo), no con el que fija SetSPKeyStore.
		sp.SPKeyStore = dsig.TLSCertKeyStore(tls.Certificate{Certificate: [][]byte{key.CertDER}, PrivateKey: key.Key})
	}
	return sp, nil
}

// lagClock es un reloj real atrasado.
type lagClock struct {
	clockwork.Clock
	lag time.Duration
}

func (l lagClock) Now() time.Time { return l.Clock.Now().Add(-l.lag) }

// SAMLAuthRequest es la dirección a la que se manda al navegador y el ID de la petición, que la respuesta tiene que devolver.
type SAMLAuthRequest struct {
	URL string
	ID  string
}

// BuildSAMLRequest arma la AuthnRequest (HTTP-Redirect). Con SignRequests va firmada con la clave del SP (firma desprendida en la
// dirección, como pide el binding).
func BuildSAMLRequest(cfg SAMLConfig, relayState string) (SAMLAuthRequest, error) {
	if cfg.Key == nil {
		return SAMLAuthRequest{}, idioma.NuevoError(textos.EnjambreAccesoSamlSinClaves)
	}
	sp, err := cfg.provider(cfg.Key, false)
	if err != nil {
		return SAMLAuthRequest{}, err
	}
	doc, err := sp.BuildAuthRequestDocumentNoSig()
	if err != nil {
		return SAMLAuthRequest{}, err
	}
	id := doc.Root().SelectAttrValue("ID", "")
	if id == "" {
		return SAMLAuthRequest{}, idioma.NuevoError(textos.EnjambreAccesoSamlPeticionSinID)
	}
	u, err := sp.BuildAuthURLRedirect(relayState, doc)
	if err != nil {
		return SAMLAuthRequest{}, err
	}
	return SAMLAuthRequest{URL: u, ID: id}, nil
}

// SHA-1 en firmas o resúmenes: roto para firmas; los proveedores actuales usan SHA-256.
var sha1Alg = regexp.MustCompile(`(?i)Algorithm\s*=\s*["'][^"']*(rsa-sha1|ecdsa-sha1|#sha1)["']`)

// VerifySAMLResponse verifica la respuesta que el navegador entregó al ACS (el campo SAMLResponse, en base64). wantInResponseTo es
// el ID de la petición que jighub mandó; vacío significa «respuesta iniciada por el proveedor» y solo se llama así si la conexión
// la admite (y entonces la respuesta no puede traer InResponseTo).
func VerifySAMLResponse(cfg SAMLConfig, encoded, wantInResponseTo string) (*SAMLResult, error) {
	encoded = strings.Map(func(r rune) rune {
		if r == ' ' || r == '\n' || r == '\r' || r == '\t' {
			return -1
		}
		return r
	}, encoded)
	switch {
	case encoded == "":
		return nil, reject(textos.EnjambreAccesoSamlVacia.T, nil)
	case len(encoded) > maxSAMLResponse:
		return nil, reject(textos.EnjambreAccesoSamlGrande.T, nil)
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, reject(textos.EnjambreAccesoSamlNoBase64.T, err)
	}
	// Por HTTP-POST el XML viaja sin comprimir. Exigirlo evita que gosaml2 pruebe a descomprimir lo que no es XML.
	if t := strings.TrimLeft(string(raw[:min(len(raw), 8)]), "\xef\xbb\xbf \t\r\n"); !strings.HasPrefix(t, "<") {
		return nil, reject(textos.EnjambreAccesoSamlNoXML.T, nil)
	}
	if err := rejectDTD(raw); err != nil {
		return nil, reject(textos.EnjambreAccesoSamlDTD.T, err)
	}
	if sha1Alg.Match(raw) {
		return nil, reject(textos.EnjambreAccesoSamlSha1.T, nil)
	}
	if cfg.Key == nil {
		return nil, idioma.NuevoError(textos.EnjambreAccesoSamlSinClaves)
	}

	sp, err := cfg.provider(cfg.Key, true)
	if err != nil {
		return nil, err
	}
	resp, err := sp.ValidateEncodedResponse(encoded)
	if err != nil && cfg.Next != nil && strings.Contains(err.Error(), "decrypt") {
		// Una aserción cifrada con el certificado nuevo (rotación a medias): se prueba con él.
		var sp2 *saml2.SAMLServiceProvider
		if sp2, err = cfg.provider(cfg.Next, true); err == nil {
			resp, err = sp2.ValidateEncodedResponse(encoded)
		}
	}
	if err != nil {
		return nil, reject(describeSAMLError(err), err)
	}
	return checkSAMLResponse(cfg, sp, resp, wantInResponseTo)
}

// describeSAMLError traduce los fallos habituales de la librería a algo que un administrador pueda arreglar.
func describeSAMLError(err error) func(context.Context) string {
	var iv saml2.ErrInvalidValue
	if errors.As(err, &iv) {
		switch iv.Key {
		case saml2.DestinationAttr:
			return textos.EnjambreAccesoSamlDestination.T
		case saml2.RecipientAttr:
			return textos.EnjambreAccesoSamlRecipient.T
		case saml2.IssuerTag:
			return textos.EnjambreAccesoSamlEmisorRespuesta.T
		case saml2.StatusCodeTag:
			status := shortStatus(iv.Actual)
			return func(ctx context.Context) string { return textos.EnjambreAccesoSamlSinAutorizar.T(ctx, status) }
		case saml2.NotOnOrAfterAttr:
			return textos.EnjambreAccesoSamlVencida.T
		}
	}
	if errors.Is(err, dsig.ErrMissingSignature) {
		return textos.EnjambreAccesoSamlSinFirma.T
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "decrypt"):
		return textos.EnjambreAccesoSamlNoDescifra.T
	case strings.Contains(msg, "certificate"):
		return textos.EnjambreAccesoSamlFirmaAjena.T
	case strings.Contains(msg, "signature") || strings.Contains(msg, "digest"):
		return textos.EnjambreAccesoSamlFirmaMala.T
	}
	return textos.EnjambreAccesoSamlNoValida.T
}

func shortStatus(s string) string {
	if i := strings.LastIndex(s, ":"); i >= 0 && i+1 < len(s) {
		s = s[i+1:]
	}
	if len(s) > 40 {
		s = s[:40]
	}
	return s
}

// checkSAMLResponse hace las comprobaciones que gosaml2 deja al llamador y extrae la identidad.
func checkSAMLResponse(cfg SAMLConfig, sp *saml2.SAMLServiceProvider, resp *types.Response, want string) (*SAMLResult, error) {
	now := cfg.now()

	// Destination: gosaml2 lo compara solo si viene; aquí es obligatorio.
	if resp.Destination == "" {
		return nil, reject(textos.EnjambreAccesoSamlSinDestination.T, nil)
	}
	if len(resp.Assertions) != 1 || len(resp.EncryptedAssertions) != 0 {
		return nil, reject(textos.EnjambreAccesoSamlUnaAsercion.T, nil)
	}
	a := resp.Assertions[0]
	// Algo firmado y validado: la respuesta entera o la aserción. gosaml2 ya descartó lo no firmado que viniera aparte.
	if !resp.SignatureValidated && !a.SignatureValidated {
		return nil, reject(textos.EnjambreAccesoSamlNadaFirmado.T, nil)
	}
	if a.ID == "" || len(a.ID) > 512 {
		return nil, reject(textos.EnjambreAccesoSamlSinIDValido.T, nil)
	}
	if a.Subject == nil || a.Subject.SubjectConfirmation == nil || a.Subject.SubjectConfirmation.SubjectConfirmationData == nil {
		return nil, reject(textos.EnjambreAccesoSamlSinConfirmacion.T, nil)
	}
	scd := a.Subject.SubjectConfirmation.SubjectConfirmationData
	// gosaml2 ya comprobó el método (bearer), el Recipient y el vencimiento de la confirmación.

	// InResponseTo ligado a la petición. Lo único autenticado cuando la respuesta no va firmada es el de la confirmación del sujeto
	// (dentro de la aserción firmada); el de la respuesta solo cuenta si la respuesta lo está.
	if want == "" {
		if resp.InResponseTo != "" || scd.InResponseTo != "" {
			return nil, reject(textos.EnjambreAccesoSamlNoPedida.T, nil)
		}
	} else {
		bound := (resp.SignatureValidated && resp.InResponseTo == want) || scd.InResponseTo == want
		conflict := (resp.InResponseTo != "" && resp.InResponseTo != want) || (scd.InResponseTo != "" && scd.InResponseTo != want)
		if !bound || conflict {
			return nil, reject(textos.EnjambreAccesoSamlInResponseTo.T, nil)
		}
	}

	// Ventana de la aserción.
	c := a.Conditions
	if c == nil || c.NotBefore == "" || c.NotOnOrAfter == "" {
		return nil, reject(textos.EnjambreAccesoSamlSinVentana.T, nil)
	}
	nb, err1 := time.Parse(time.RFC3339, c.NotBefore)
	na, err2 := time.Parse(time.RFC3339, c.NotOnOrAfter)
	if err1 != nil || err2 != nil {
		return nil, reject(textos.EnjambreAccesoSamlVentanaIlegible.T, nil)
	}
	switch {
	case now.Add(SAMLSkew).Before(nb):
		return nil, reject(textos.EnjambreAccesoSamlAunNo.T, nil)
	case !now.Add(-SAMLSkew).Before(na):
		return nil, reject(textos.EnjambreAccesoSamlVencida.T, nil)
	case na.Sub(nb) > maxAssertionLife || na.After(now.Add(maxAssertionLife)):
		return nil, reject(textos.EnjambreAccesoSamlDemasiadoLarga.T, nil)
	}
	if !a.IssueInstant.IsZero() && a.IssueInstant.After(now.Add(SAMLSkew)) {
		return nil, reject(textos.EnjambreAccesoSamlFutura.T, nil)
	}
	// Audiencia: al menos una restricción y todas nombran al SP.
	if len(c.AudienceRestrictions) == 0 {
		return nil, reject(textos.EnjambreAccesoSamlSinAudiencia.T, nil)
	}
	for _, ar := range c.AudienceRestrictions {
		ok := false
		for _, au := range ar.Audiences {
			if strings.TrimSpace(au.Value) == cfg.SPEntityID {
				ok = true
			}
		}
		if !ok {
			return nil, reject(textos.EnjambreAccesoSamlAudiencia.T, nil)
		}
	}
	if st := a.AuthnStatement; st != nil && st.AuthnInstant != nil && st.AuthnInstant.After(now.Add(SAMLSkew)) {
		return nil, reject(textos.EnjambreAccesoSamlAutenticacionFutura.T, nil)
	}
	if a.Issuer == nil || strings.TrimSpace(a.Issuer.Value) != cfg.IDPEntityID {
		return nil, reject(textos.EnjambreAccesoSamlEmisorAsercion.T, nil)
	}

	// Identidad.
	if a.Subject.NameID == nil || strings.TrimSpace(a.Subject.NameID.Value) == "" {
		return nil, reject(textos.EnjambreAccesoSamlSinNameID.T, nil)
	}
	nid := a.Subject.NameID
	if nid.Format == saml2.NameIdFormatTransient {
		return nil, reject(textos.EnjambreAccesoSamlTransitorio.T, nil)
	}
	subject := strings.TrimSpace(nid.Value)
	if len(subject) > 512 {
		return nil, reject(textos.EnjambreAccesoSamlNameIDLargo.T, nil)
	}
	names := attrIndex(&a)
	email := firstAttr(names, cfg.AttrEmail, emailAttrs)
	unspecified := nid.Format == "" || nid.Format == saml2.NameIdFormatUnspecified
	if email == "" && (nid.Format == saml2.NameIdFormatEmailAddress || (unspecified && looksLikeEmail(subject))) {
		email = subject
	}
	email = strings.ToLower(strings.TrimSpace(email))
	if len(email) > 254 {
		email = ""
	}
	name := firstAttr(names, cfg.AttrName, nameAttrs)
	if name == "" && cfg.AttrName == "" {
		name = strings.TrimSpace(firstAttr(names, "", givenAttrs) + " " + firstAttr(names, "", surnameAttrs))
	}
	if len(name) > 200 {
		name = name[:200]
	}
	cl := Claims{Issuer: cfg.IDPEntityID, Subject: subject, Email: email, Name: strings.TrimSpace(name), AMR: samlAMR(&a, names), Groups: samlGroups(names, cfg.AttrGroups)}
	if st := a.AuthnStatement; st != nil && st.AuthnInstant != nil {
		cl.AuthTime = *st.AuthnInstant
	}
	return &SAMLResult{Claims: cl, AssertionID: a.ID, ExpiresAt: na.Add(SAMLSkew), InResponseTo: want, NameIDFormat: nid.Format}, nil
}

// ---- atributos ----

var (
	emailAttrs = []string{"http://schemas.xmlsoap.org/ws/2005/05/identity/claims/emailaddress", "urn:oid:0.9.2342.19200300.100.1.3", "email", "mail",
		"emailAddress", "Email", "User.email", "urn:mace:dir:attribute-def:mail"}
	nameAttrs = []string{"http://schemas.microsoft.com/identity/claims/displayname", "displayName", "urn:oid:2.16.840.1.113730.3.1.241",
		"http://schemas.xmlsoap.org/ws/2005/05/identity/claims/name", "name", "cn", "urn:oid:2.5.4.3"}
	givenAttrs   = []string{"http://schemas.xmlsoap.org/ws/2005/05/identity/claims/givenname", "firstName", "givenName", "urn:oid:2.5.4.42", "User.FirstName"}
	surnameAttrs = []string{"http://schemas.xmlsoap.org/ws/2005/05/identity/claims/surname", "lastName", "sn", "surname", "urn:oid:2.5.4.4", "User.LastName"}
)

// attrIndex indexa los valores de los atributos por Name y por FriendlyName (en minúsculas).
func attrIndex(a *types.Assertion) map[string][]string {
	out := map[string][]string{}
	if a.AttributeStatement == nil {
		return out
	}
	for _, at := range a.AttributeStatement.Attributes {
		var vals []string
		for _, v := range at.Values {
			s := strings.TrimSpace(v.Value)
			if s == "" && v.NameID != nil {
				s = strings.TrimSpace(v.NameID.Value)
			}
			if s != "" {
				vals = append(vals, s)
			}
		}
		for _, k := range []string{at.Name, at.FriendlyName} {
			if k != "" {
				out[strings.ToLower(k)] = append(out[strings.ToLower(k)], vals...)
			}
		}
	}
	return out
}

// firstAttr devuelve el primer valor del atributo elegido (si la conexión lo fijó) o del primero de la lista que exista.
func firstAttr(idx map[string][]string, chosen string, defaults []string) string {
	cands := defaults
	if chosen != "" {
		cands = []string{chosen}
	}
	for _, n := range cands {
		if v := idx[strings.ToLower(n)]; len(v) > 0 {
			return v[0]
		}
	}
	return ""
}

func looksLikeEmail(s string) bool {
	i := strings.IndexByte(s, '@')
	return i > 0 && i == strings.LastIndexByte(s, '@') && i < len(s)-1 && !strings.ContainsAny(s, " \t\r\n<>")
}

// amrOfClass traduce las clases de contexto de autenticación habituales a valores de `amr` (RFC 8176) para reutilizar «segundo
// factor que acepta el proveedor». Las que no están aquí no cuentan.
var amrOfClass = map[string]string{
	"urn:oasis:names:tc:saml:2.0:ac:classes:mobiletwofactorcontract": "mfa",
	"urn:oasis:names:tc:saml:2.0:ac:classes:timesynctoken":           "otp",
	"urn:oasis:names:tc:saml:2.0:ac:classes:smartcard":               "sc",
	"urn:oasis:names:tc:saml:2.0:ac:classes:smartcardpki":            "sc",
	"http://schemas.microsoft.com/claims/multipleauthn":              "mfa",
}

// samlAMR saca los métodos de autenticación que el proveedor declara: la clase del AuthnContext, el atributo de Entra
// (authnmethodsreferences) y un atributo `amr` si el proveedor lo manda.
func samlAMR(a *types.Assertion, idx map[string][]string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(v string) {
		v = strings.ToLower(strings.TrimSpace(v))
		if v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	if st := a.AuthnStatement; st != nil && st.AuthnContext != nil && st.AuthnContext.AuthnContextClassRef != nil {
		add(amrOfClass[strings.ToLower(strings.TrimSpace(st.AuthnContext.AuthnContextClassRef.Value))])
	}
	for _, v := range idx["http://schemas.microsoft.com/claims/authnmethodsreferences"] {
		add(amrOfClass[strings.ToLower(v)])
	}
	for _, v := range idx["amr"] {
		add(v)
	}
	return out
}

// ---- utilidades ----

// SPEntityID y SPACS son las direcciones del SP de una organización (las que se registran en el proveedor).
func SPEntityID(baseURL, ref string) string {
	return strings.TrimRight(baseURL, "/") + "/sso/" + url.PathEscape(ref) + "/saml/metadata"
}

func SPACS(baseURL, ref string) string {
	return strings.TrimRight(baseURL, "/") + "/sso/" + url.PathEscape(ref) + "/saml/acs"
}
