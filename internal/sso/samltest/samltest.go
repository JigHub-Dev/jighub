// Package samltest es un proveedor de identidad SAML 2.0 falso que corre en el proceso de la prueba: firma aserciones y
// respuestas con goxmldsig y sirve sus metadatos por HTTP (httptest). Sirve para probar el SSO SAML de punta a punta sin red.
// Cada respuesta se arma con Options, que permite fabricar también las malas (firma ajena, sin firma, ventana vencida,
// audiencia o destino equivocados, envolturas de firma XSW…).
package samltest

import (
	"bytes"
	"compress/flate"
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/binary"
	"encoding/pem"
	"fmt"
	"hash"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/beevik/etree"
	dsig "github.com/russellhaering/goxmldsig"
)

const (
	NameIDEmail      = "urn:oasis:names:tc:SAML:1.1:nameid-format:emailAddress"
	NameIDPersistent = "urn:oasis:names:tc:SAML:2.0:nameid-format:persistent"
	NameIDTransient  = "urn:oasis:names:tc:SAML:2.0:nameid-format:transient"
	statusSuccess    = "urn:oasis:names:tc:SAML:2.0:status:Success"
)

// Sign dice qué va firmado en la respuesta.
type Sign int

const (
	SignAssertion Sign = iota // solo la aserción (lo que hace Entra por omisión)
	SignBoth
	SignResponse
	SignNone
)

// IdP es el proveedor falso.
type IdP struct {
	Server  *httptest.Server
	Key     *rsa.PrivateKey
	CertDER []byte
	// Other es una clave que el SP no conoce, para firmar «con la clave de otro».
	Other *rsa.PrivateKey
}

// New arranca el proveedor. Se apaga solo al terminar la prueba.
func New(t testing.TB) *IdP {
	t.Helper()
	key, der := newKey(t, 2048)
	other, _ := newKey(t, 2048)
	p := &IdP{Key: key, CertDER: der, Other: other}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /metadata", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/samlmetadata+xml")
		_, _ = w.Write(p.MetadataXML())
	})
	p.Server = httptest.NewServer(mux)
	t.Cleanup(p.Server.Close)
	return p
}

func newKey(t testing.TB, bits int) (*rsa.PrivateKey, []byte) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, bits)
	if err != nil {
		t.Fatal(err)
	}
	return key, CertFor(t, key)
}

// CertFor hace un certificado autofirmado de esa clave.
func CertFor(t testing.TB, key *rsa.PrivateKey) []byte {
	t.Helper()
	serial, _ := rand.Int(rand.Reader, big.NewInt(1<<62))
	tpl := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "idp-falso"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return der
}

func (p *IdP) EntityID() string    { return p.Server.URL + "/entity" }
func (p *IdP) SSOURL() string      { return p.Server.URL + "/sso" }
func (p *IdP) MetadataURL() string { return p.Server.URL + "/metadata" }
func (p *IdP) CertB64() string     { return base64.StdEncoding.EncodeToString(p.CertDER) }
func (p *IdP) CertPEM() string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: p.CertDER}))
}

// MetadataXML son los metadatos del proveedor, con HTTP-Redirect y HTTP-POST.
func (p *IdP) MetadataXML() []byte {
	return []byte(fmt.Sprintf(`<?xml version="1.0"?>
<md:EntityDescriptor xmlns:md="urn:oasis:names:tc:SAML:2.0:metadata" xmlns:ds="http://www.w3.org/2000/09/xmldsig#" entityID=%q>
  <md:IDPSSODescriptor WantAuthnRequestsSigned="false" protocolSupportEnumeration="urn:oasis:names:tc:SAML:2.0:protocol">
    <md:KeyDescriptor use="signing"><ds:KeyInfo><ds:X509Data><ds:X509Certificate>%s</ds:X509Certificate></ds:X509Data></ds:KeyInfo></md:KeyDescriptor>
    <md:NameIDFormat>%s</md:NameIDFormat>
    <md:SingleSignOnService Binding="urn:oasis:names:tc:SAML:2.0:bindings:HTTP-POST" Location=%q/>
    <md:SingleSignOnService Binding="urn:oasis:names:tc:SAML:2.0:bindings:HTTP-Redirect" Location=%q/>
  </md:IDPSSODescriptor>
</md:EntityDescriptor>`, p.EntityID(), p.CertB64(), NameIDEmail, p.SSOURL()+"-post", p.SSOURL()))
}

// ---- lo que manda el SP ----

// Request es lo que se lee de la AuthnRequest que armó el SP.
type Request struct {
	ID          string
	ACS         string
	Destination string
	Issuer      string
	RelayState  string
	Signed      bool
}

// ReadRequest hace lo que haría el proveedor al recibir al navegador: lee la AuthnRequest de la dirección (HTTP-Redirect), comprueba
// que llega a su SSO y la devuelve. Con spCertDER comprueba también la firma desprendida (si hay).
func (p *IdP) ReadRequest(t testing.TB, redirect string, spCertDER []byte) Request {
	t.Helper()
	u, err := url.Parse(redirect)
	if err != nil {
		t.Fatal(err)
	}
	if got := u.Scheme + "://" + u.Host + u.Path; got != p.SSOURL() {
		t.Fatalf("la petición va a %s, no al SSO del proveedor %s", got, p.SSOURL()) // idioma: no
	}
	q := u.Query()
	raw, err := base64.StdEncoding.DecodeString(q.Get("SAMLRequest"))
	if err != nil {
		t.Fatalf("SAMLRequest no es base64: %v", err) // idioma: no
	}
	xmlBytes, err := io.ReadAll(flate.NewReader(bytes.NewReader(raw)))
	if err != nil {
		t.Fatalf("SAMLRequest no está comprimido con DEFLATE: %v", err) // idioma: no
	}
	doc := etree.NewDocument()
	if err := doc.ReadFromBytes(xmlBytes); err != nil {
		t.Fatal(err)
	}
	root := doc.Root()
	if root == nil || root.Tag != "AuthnRequest" {
		t.Fatalf("no es una AuthnRequest: %s", xmlBytes) // idioma: no
	}
	req := Request{ID: root.SelectAttrValue("ID", ""), ACS: root.SelectAttrValue("AssertionConsumerServiceURL", ""), Destination: root.SelectAttrValue("Destination", ""),
		RelayState: q.Get("RelayState"), Signed: q.Get("Signature") != ""}
	if iss := root.SelectElement("Issuer"); iss != nil {
		req.Issuer = iss.Text()
	}
	if req.ID == "" || req.Destination != p.SSOURL() {
		t.Fatalf("AuthnRequest incompleta: %+v", req)
	}
	if req.Signed {
		if spCertDER == nil {
			t.Fatal("la petición va firmada y no se dio el certificado del SP") // idioma: no
		}
		cert, err := x509.ParseCertificate(spCertDER)
		if err != nil {
			t.Fatal(err)
		}
		sig, err := base64.StdEncoding.DecodeString(q.Get("Signature"))
		if err != nil {
			t.Fatal(err)
		}
		in := "SAMLRequest=" + url.QueryEscape(q.Get("SAMLRequest"))
		if rs := q.Get("RelayState"); rs != "" {
			in += "&RelayState=" + url.QueryEscape(rs)
		}
		in += "&SigAlg=" + url.QueryEscape(q.Get("SigAlg"))
		sum := sha256.Sum256([]byte(in))
		if err := rsa.VerifyPKCS1v15(cert.PublicKey.(*rsa.PublicKey), crypto.SHA256, sum[:], sig); err != nil {
			t.Fatalf("la firma de la petición no es válida: %v", err) // idioma: no
		}
	}
	return req
}

// ---- lo que contesta el proveedor ----

// Options arma una respuesta. Lo que se deja vacío toma el valor de una respuesta buena.
type Options struct {
	ACS          string // dirección de retorno del SP (obligatoria)
	SPEntityID   string // audiencia por omisión (obligatoria)
	InResponseTo string

	NameID       string // por omisión, el correo
	NameIDFormat string // por omisión, correo
	Email        string // atributo «email»; vacío: ana@empresa.test
	NoEmail      bool   // sin atributo de correo
	NoName       bool   // sin atributo de nombre
	Name         string // atributo «displayName»; vacío: Ana Prueba
	Attrs        map[string][]string
	AuthnClass   string

	Sign   Sign
	Signer *rsa.PrivateKey // firmar con otra clave (por omisión la del proveedor)

	AssertionID string
	ResponseID  string
	Issuer      string // emisor (por omisión el del proveedor)
	Status      string

	Now                                 time.Time // la hora «de ahora» del proveedor (por omisión time.Now)
	NotBefore                           time.Time // por omisión Now-1 min
	NotOnOrAfter                        time.Time // por omisión Now+5 min
	SubjectNotOnOrAfter                 time.Time // por omisión Now+5 min
	Destination                         string    // por omisión el ACS
	OmitDestination                     bool
	Recipient                           string // por omisión el ACS
	Audience                            string // por omisión SPEntityID
	NoAudience                          bool   // sin AudienceRestriction
	OmitConditions                      bool
	OmitSubjectConfirmationInResponseTo bool

	// Encrypt cifra la aserción (ya firmada) para ese certificado, antes de firmar la respuesta.
	Encrypt *Encryption

	// Tamper cambia el XML ya firmado (envolturas XSW, cambios posteriores a la firma). RawTamper cambia los bytes serializados.
	Tamper    func(resp *etree.Element)
	RawTamper func([]byte) []byte
}

func ts(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// Response arma el campo SAMLResponse (base64) de una respuesta.
func (p *IdP) Response(t testing.TB, o Options) string {
	t.Helper()
	if o.ACS == "" || o.SPEntityID == "" {
		t.Fatal("samltest: Options pide ACS y SPEntityID") // idioma: no
	}
	now := o.Now
	if now.IsZero() {
		now = time.Now()
	}
	def := func(v *time.Time, d time.Time) {
		if v.IsZero() {
			*v = d
		}
	}
	def(&o.NotBefore, now.Add(-time.Minute))
	def(&o.NotOnOrAfter, now.Add(5*time.Minute))
	def(&o.SubjectNotOnOrAfter, now.Add(5*time.Minute))
	str := func(v *string, d string) {
		if *v == "" {
			*v = d
		}
	}
	str(&o.NameID, "ana@empresa.test")
	str(&o.NameIDFormat, NameIDEmail)
	str(&o.Email, "ana@empresa.test")
	str(&o.Name, "Ana Prueba")
	str(&o.Destination, o.ACS)
	str(&o.Recipient, o.ACS)
	str(&o.Audience, o.SPEntityID)
	str(&o.Issuer, p.EntityID())
	str(&o.Status, statusSuccess)
	str(&o.AssertionID, fmt.Sprintf("_a%d", time.Now().UnixNano()))
	str(&o.ResponseID, fmt.Sprintf("_r%d", time.Now().UnixNano()))
	str(&o.AuthnClass, "urn:oasis:names:tc:SAML:2.0:ac:classes:PasswordProtectedTransport")

	signer := o.Signer
	if signer == nil {
		signer = p.Key
	}
	cert := p.CertDER
	if signer != p.Key {
		cert = CertFor(t, signer)
	}
	sctx, err := dsig.NewSigningContext(signer, [][]byte{cert})
	if err != nil {
		t.Fatal(err)
	}
	sctx.Canonicalizer = dsig.MakeC14N10ExclusiveCanonicalizerWithPrefixList("")

	// Aserción.
	a := etree.NewElement("saml:Assertion")
	a.CreateAttr("xmlns:saml", "urn:oasis:names:tc:SAML:2.0:assertion")
	a.CreateAttr("ID", o.AssertionID)
	a.CreateAttr("Version", "2.0")
	a.CreateAttr("IssueInstant", ts(now))
	a.CreateElement("saml:Issuer").SetText(o.Issuer)
	subj := a.CreateElement("saml:Subject")
	nid := subj.CreateElement("saml:NameID")
	nid.CreateAttr("Format", o.NameIDFormat)
	nid.SetText(o.NameID)
	sc := subj.CreateElement("saml:SubjectConfirmation")
	sc.CreateAttr("Method", "urn:oasis:names:tc:SAML:2.0:cm:bearer")
	scd := sc.CreateElement("saml:SubjectConfirmationData")
	scd.CreateAttr("NotOnOrAfter", ts(o.SubjectNotOnOrAfter))
	scd.CreateAttr("Recipient", o.Recipient)
	if o.InResponseTo != "" && !o.OmitSubjectConfirmationInResponseTo {
		scd.CreateAttr("InResponseTo", o.InResponseTo)
	}
	if !o.OmitConditions {
		cond := a.CreateElement("saml:Conditions")
		cond.CreateAttr("NotBefore", ts(o.NotBefore))
		cond.CreateAttr("NotOnOrAfter", ts(o.NotOnOrAfter))
		if !o.NoAudience {
			cond.CreateElement("saml:AudienceRestriction").CreateElement("saml:Audience").SetText(o.Audience)
		}
	}
	authn := a.CreateElement("saml:AuthnStatement")
	authn.CreateAttr("AuthnInstant", ts(now))
	authn.CreateAttr("SessionIndex", "_sesion1")
	authn.CreateElement("saml:AuthnContext").CreateElement("saml:AuthnContextClassRef").SetText(o.AuthnClass)
	attrs := map[string][]string{}
	if !o.NoEmail {
		attrs["email"] = []string{o.Email}
	}
	if !o.NoName {
		attrs["displayName"] = []string{o.Name}
	}
	for k, v := range o.Attrs {
		attrs[k] = v
	}
	st := a.CreateElement("saml:AttributeStatement")
	for _, k := range sortedKeys(attrs) {
		at := st.CreateElement("saml:Attribute")
		at.CreateAttr("Name", k)
		for _, v := range attrs[k] {
			at.CreateElement("saml:AttributeValue").SetText(v)
		}
	}
	if o.Sign == SignAssertion || o.Sign == SignBoth {
		sig, err := sctx.ConstructSignature(a, true)
		if err != nil {
			t.Fatal(err)
		}
		insertAfterIssuer(a, sig)
	}

	// Respuesta.
	r := etree.NewElement("samlp:Response")
	r.CreateAttr("xmlns:samlp", "urn:oasis:names:tc:SAML:2.0:protocol")
	r.CreateAttr("xmlns:saml", "urn:oasis:names:tc:SAML:2.0:assertion")
	r.CreateAttr("ID", o.ResponseID)
	r.CreateAttr("Version", "2.0")
	r.CreateAttr("IssueInstant", ts(now))
	if !o.OmitDestination {
		r.CreateAttr("Destination", o.Destination)
	}
	if o.InResponseTo != "" {
		r.CreateAttr("InResponseTo", o.InResponseTo)
	}
	r.CreateElement("saml:Issuer").SetText(o.Issuer)
	r.CreateElement("samlp:Status").CreateElement("samlp:StatusCode").CreateAttr("Value", o.Status)
	if o.Encrypt != nil {
		r.AddChild(encrypt(t, a, *o.Encrypt))
	} else {
		r.AddChild(a)
	}
	if o.Sign == SignResponse || o.Sign == SignBoth {
		sig, err := sctx.ConstructSignature(r, true)
		if err != nil {
			t.Fatal(err)
		}
		insertAfterIssuer(r, sig)
	}
	if o.Tamper != nil {
		o.Tamper(r)
	}
	doc := etree.NewDocument()
	doc.SetRoot(r)
	out, err := doc.WriteToBytes()
	if err != nil {
		t.Fatal(err)
	}
	if o.RawTamper != nil {
		out = o.RawTamper(out)
	}
	return base64.StdEncoding.EncodeToString(out)
}

// Encryption dice cómo cifra el proveedor la aserción: AES-256-GCM con la clave envuelta en RSA-OAEP.
type Encryption struct {
	CertDER []byte // certificado del SP
	// MGF1P usa rsa-oaep-mgf1p (MGF1 siempre SHA-1); si no, el rsa-oaep de XML Encryption 1.1 con su elemento MGF.
	MGF1P bool
	// Bits del resumen de OAEP: 256 o 512, con los identificadores de XML Encryption (los de Keycloak).
	Bits int
}

// encrypt arma la EncryptedAssertion como la manda Keycloak.
func encrypt(t testing.TB, a *etree.Element, e Encryption) *etree.Element {
	t.Helper()
	cert, err := x509.ParseCertificate(e.CertDER)
	if err != nil {
		t.Fatal(err)
	}
	doc := etree.NewDocument()
	doc.SetRoot(a.Copy())
	plain, err := doc.WriteToBytes()
	if err != nil {
		t.Fatal(err)
	}
	key := make([]byte, 32)
	iv := make([]byte, 12)
	_, _ = rand.Read(key)
	_, _ = rand.Read(iv)
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	digest, mgf := sha256.New(), crypto.SHA256
	if e.Bits == 512 {
		digest, mgf = sha512.New(), crypto.SHA512
	}
	method := "http://www.w3.org/2009/xmlenc11#rsa-oaep"
	if e.MGF1P {
		method, mgf = "http://www.w3.org/2001/04/xmlenc#rsa-oaep-mgf1p", crypto.SHA1
	}
	wrapped, err := rsaOAEP(cert.PublicKey.(*rsa.PublicKey), key, digest, mgf)
	if err != nil {
		t.Fatal(err)
	}

	enc := etree.NewElement("saml:EncryptedAssertion")
	enc.CreateAttr("xmlns:saml", "urn:oasis:names:tc:SAML:2.0:assertion")
	data := enc.CreateElement("xenc:EncryptedData")
	data.CreateAttr("xmlns:xenc", "http://www.w3.org/2001/04/xmlenc#")
	data.CreateAttr("Type", "http://www.w3.org/2001/04/xmlenc#Element")
	data.CreateElement("xenc:EncryptionMethod").CreateAttr("Algorithm", "http://www.w3.org/2009/xmlenc11#aes256-gcm")
	info := data.CreateElement("ds:KeyInfo")
	info.CreateAttr("xmlns:ds", "http://www.w3.org/2000/09/xmldsig#")
	ek := info.CreateElement("xenc:EncryptedKey")
	em := ek.CreateElement("xenc:EncryptionMethod")
	em.CreateAttr("Algorithm", method)
	em.CreateElement("ds:DigestMethod").CreateAttr("Algorithm", fmt.Sprintf("http://www.w3.org/2001/04/xmlenc#sha%d", max(e.Bits, 256)))
	if !e.MGF1P {
		m := em.CreateElement("xenc11:MGF")
		m.CreateAttr("xmlns:xenc11", "http://www.w3.org/2009/xmlenc11#")
		m.CreateAttr("Algorithm", fmt.Sprintf("http://www.w3.org/2009/xmlenc11#mgf1sha%d", max(e.Bits, 256)))
	}
	ek.CreateElement("xenc:CipherData").CreateElement("xenc:CipherValue").SetText(base64.StdEncoding.EncodeToString(wrapped))
	data.CreateElement("xenc:CipherData").CreateElement("xenc:CipherValue").SetText(base64.StdEncoding.EncodeToString(gcm.Seal(iv, iv, plain, nil)))
	return enc
}

// rsaOAEP cifra con RSA-OAEP cuando el hash de MGF1 puede no ser el del resumen (la biblioteca estándar solo cifra con el mismo).
func rsaOAEP(pub *rsa.PublicKey, msg []byte, digest hash.Hash, mgf crypto.Hash) ([]byte, error) {
	k, h := pub.Size(), digest.Size()
	if len(msg) > k-2*h-2 {
		return nil, rsa.ErrMessageTooLong
	}
	em := make([]byte, k)
	seed, db := em[1:1+h], em[1+h:]
	copy(db, digest.Sum(nil)) // etiqueta vacía
	db[len(db)-len(msg)-1] = 1
	copy(db[len(db)-len(msg):], msg)
	if _, err := rand.Read(seed); err != nil {
		return nil, err
	}
	mask := func(out, from []byte) {
		for counter, done := uint32(0), 0; done < len(out); counter++ {
			m := mgf.New()
			m.Write(from)
			m.Write(binary.BigEndian.AppendUint32(nil, counter))
			for _, b := range m.Sum(nil) {
				if done == len(out) {
					break
				}
				out[done] ^= b
				done++
			}
		}
	}
	mask(db, seed)
	mask(seed, db)
	c := new(big.Int).Exp(new(big.Int).SetBytes(em), big.NewInt(int64(pub.E)), pub.N)
	return c.FillBytes(make([]byte, k)), nil
}

func sortedKeys(m map[string][]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	return keys
}

// insertAfterIssuer pone la firma justo después del Issuer, que es donde la pide el esquema.
func insertAfterIssuer(el, sig *etree.Element) {
	var kids []etree.Token
	for i, c := range el.Child {
		kids = append(kids, c)
		if ce, ok := c.(*etree.Element); ok && ce.Tag == "Issuer" {
			kids = append(kids, sig)
			kids = append(kids, el.Child[i+1:]...)
			el.Child = kids
			return
		}
	}
	el.AddChild(sig)
}

// Deflate comprime con DEFLATE (para fabricar una respuesta comprimida, que el POST no admite).
func Deflate(raw []byte) []byte {
	var buf bytes.Buffer
	w, _ := flate.NewWriter(&buf, flate.DefaultCompression)
	_, _ = w.Write(raw)
	_ = w.Close()
	return buf.Bytes()
}
