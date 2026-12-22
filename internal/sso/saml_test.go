package sso_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/beevik/etree"
	"jighub/third_party/gosaml2/types"

	"jighub/internal/sso"
	"jighub/internal/sso/samltest"
)

// Pruebas del SSO SAML sin base de datos: un proveedor falso que firma aserciones (samltest) frente a sso.VerifySAMLResponse.

const samlBase = "https://jighub.example"

var (
	spOnce sync.Once
	spKey  sso.SPKey
)

func samlSP(t *testing.T) *sso.SPKey {
	t.Helper()
	spOnce.Do(func() {
		k, err := sso.GenerateSPKey("acme", time.Now())
		if err != nil {
			t.Fatal(err)
		}
		spKey = k
	})
	if spKey.Key == nil {
		t.Fatal("no se pudo generar la clave del SP")
	}
	return &spKey
}

func samlCfg(t *testing.T, idp *samltest.IdP) sso.SAMLConfig {
	return sso.SAMLConfig{IDPEntityID: idp.EntityID(), SSOURL: idp.SSOURL(), IDPCerts: []string{idp.CertB64()}, SPEntityID: sso.SPEntityID(samlBase, "acme"),
		ACSURL: sso.SPACS(samlBase, "acme"), Key: samlSP(t)}
}

const reqID = "_peticion-1"

func samlOpts(cfg sso.SAMLConfig) samltest.Options {
	return samltest.Options{ACS: cfg.ACSURL, SPEntityID: cfg.SPEntityID, InResponseTo: reqID}
}

func reason(t *testing.T, err error) string {
	t.Helper()
	var rj *sso.SAMLRejection
	if !errors.As(err, &rj) {
		t.Fatalf("se esperaba un SAMLRejection y llegó %T: %v", err, err)
	}
	return rj.Reason
}

func TestSAMLCasoFeliz(t *testing.T) {
	idp := samltest.New(t)
	cfg := samlCfg(t, idp)
	for name, mode := range map[string]samltest.Sign{"firma la aserción": samltest.SignAssertion, "firma la respuesta": samltest.SignResponse, "firma las dos": samltest.SignBoth} {
		t.Run(name, func(t *testing.T) {
			o := samlOpts(cfg)
			o.Sign = mode
			o.AuthnClass = "urn:oasis:names:tc:SAML:2.0:ac:classes:MobileTwoFactorContract"
			o.Attrs = map[string][]string{"amr": {"hwk"}}
			res, err := sso.VerifySAMLResponse(cfg, idp.Response(t, o), reqID)
			if err != nil {
				t.Fatal(err)
			}
			cl := res.Claims
			if cl.Subject != "ana@empresa.test" || cl.Email != "ana@empresa.test" || cl.Name != "Ana Prueba" || cl.Issuer != idp.EntityID() {
				t.Fatalf("claims: %+v", cl)
			}
			if !sso.HasAMR(cl.AMR, []string{"mfa"}) || !sso.HasAMR(cl.AMR, []string{"hwk"}) || sso.HasAMR(cl.AMR, []string{"otp"}) {
				t.Fatalf("amr: %v", cl.AMR)
			}
			if res.AssertionID == "" || res.InResponseTo != reqID || !res.ExpiresAt.After(time.Now()) {
				t.Fatalf("resultado: %+v", res)
			}
		})
	}
}

func TestSAMLIniciadaPorElProveedor(t *testing.T) {
	idp := samltest.New(t)
	cfg := samlCfg(t, idp)
	o := samlOpts(cfg)
	o.InResponseTo = ""
	if _, err := sso.VerifySAMLResponse(cfg, idp.Response(t, o), ""); err != nil {
		t.Fatalf("una respuesta sin InResponseTo se admite cuando la conexión la acepta: %v", err)
	}
	o.InResponseTo = reqID
	_, err := sso.VerifySAMLResponse(cfg, idp.Response(t, o), "")
	if !strings.Contains(reason(t, err), "que jighub no hizo") {
		t.Fatalf("una respuesta a una petición ajena se rechaza: %v", err)
	}
}

func TestSAMLTolerancia(t *testing.T) {
	idp := samltest.New(t)
	cfg := samlCfg(t, idp)
	now := time.Now()
	o := samlOpts(cfg)
	o.NotBefore, o.NotOnOrAfter, o.SubjectNotOnOrAfter = now.Add(30*time.Second), now.Add(5*time.Minute), now.Add(5*time.Minute)
	if _, err := sso.VerifySAMLResponse(cfg, idp.Response(t, o), reqID); err != nil {
		t.Fatalf("30 s de adelanto caben en la tolerancia: %v", err)
	}
	o = samlOpts(cfg)
	o.NotBefore, o.NotOnOrAfter, o.SubjectNotOnOrAfter = now.Add(-5*time.Minute), now.Add(-30*time.Second), now.Add(-30*time.Second)
	if _, err := sso.VerifySAMLResponse(cfg, idp.Response(t, o), reqID); err != nil {
		t.Fatalf("30 s de retraso caben en la tolerancia: %v", err)
	}
}

func walk(e *etree.Element, fn func(*etree.Element)) {
	fn(e)
	for _, c := range e.ChildElements() {
		walk(c, fn)
	}
}

func b64(der []byte) string { return base64.StdEncoding.EncodeToString(der) }

func evilOf(legit *etree.Element) *etree.Element {
	evil := legit.Copy()
	if sig := evil.SelectElement("Signature"); sig != nil {
		evil.RemoveChild(sig)
	}
	evil.SelectElement("Subject").SelectElement("NameID").SetText("jefe@empresa.test")
	return evil
}

func TestSAMLRechazos(t *testing.T) {
	idp := samltest.New(t)
	cfg := samlCfg(t, idp)
	now := time.Now()
	cases := []struct {
		name string
		mod  func(o *samltest.Options)
		want string // fragmento del motivo; vacío: basta con que se rechace
	}{
		{"sin firmar", func(o *samltest.Options) { o.Sign = samltest.SignNone }, "firma"},
		{"firmada con la clave de otro", func(o *samltest.Options) { o.Signer = idp.Other }, ""},
		{"XSW: aserción falsa sin firma antes de la firmada", func(o *samltest.Options) {
			o.Tamper = func(r *etree.Element) {
				legit := r.SelectElement("Assertion")
				r.InsertChildAt(legit.Index(), evilOf(legit))
			}
		}, ""},
		{"XSW: aserción añadida a una respuesta firmada", func(o *samltest.Options) {
			o.Sign = samltest.SignResponse
			o.Tamper = func(r *etree.Element) { r.AddChild(evilOf(r.SelectElement("Assertion"))) }
		}, ""},
		{"XSW: la firmada escondida en Extensions y la falsa a la vista", func(o *samltest.Options) {
			o.Tamper = func(r *etree.Element) {
				legit := r.SelectElement("Assertion")
				evil := evilOf(legit)
				r.RemoveChild(legit)
				ext := etree.NewElement("samlp:Extensions")
				ext.AddChild(legit)
				r.AddChild(ext)
				r.AddChild(evil)
			}
		}, ""},
		{"dos aserciones, las dos firmadas", func(o *samltest.Options) {
			o.Tamper = func(r *etree.Element) { r.AddChild(r.SelectElement("Assertion").Copy()) }
		}, ""},
		{"modificada después de firmar", func(o *samltest.Options) {
			o.Tamper = func(r *etree.Element) {
				r.SelectElement("Assertion").SelectElement("Subject").SelectElement("NameID").SetText("jefe@empresa.test")
			}
		}, ""},
		{"firma SHA-1", func(o *samltest.Options) {
			o.Tamper = func(r *etree.Element) {
				walk(r, func(e *etree.Element) {
					if e.Tag == "SignatureMethod" {
						e.CreateAttr("Algorithm", "http://www.w3.org/2000/09/xmldsig#rsa-sha1")
					}
				})
			}
		}, "SHA-1"},
		{"Destination ajeno", func(o *samltest.Options) { o.Destination = "https://otro.example/sso/acme/saml/acs" }, "Destination"},
		{"sin Destination", func(o *samltest.Options) { o.OmitDestination = true }, "Destination"},
		{"Recipient ajeno", func(o *samltest.Options) { o.Recipient = "https://otro.example/sso/acme/saml/acs" }, "Recipient"},
		{"audiencia ajena", func(o *samltest.Options) { o.Audience = "https://otro.example/sso/otra/saml/metadata" }, "audiencia"},
		{"sin restricción de audiencia", func(o *samltest.Options) { o.NoAudience = true }, "audiencia"},
		{"emisor ajeno", func(o *samltest.Options) { o.Issuer = "https://otro-idp.example" }, "emisor"},
		{"el proveedor dijo que no", func(o *samltest.Options) { o.Status = "urn:oasis:names:tc:SAML:2.0:status:Requester" }, "estado"},
		{"vencida", func(o *samltest.Options) {
			o.NotBefore, o.NotOnOrAfter, o.SubjectNotOnOrAfter = now.Add(-20*time.Minute), now.Add(-10*time.Minute), now.Add(-10*time.Minute)
		}, "venció"},
		{"todavía no vale", func(o *samltest.Options) {
			o.NotBefore, o.NotOnOrAfter = now.Add(10*time.Minute), now.Add(15*time.Minute)
		}, "todavía"},
		{"vale demasiado tiempo", func(o *samltest.Options) { o.NotOnOrAfter = now.Add(48 * time.Hour) }, "demasiado"},
		{"sin ventana de validez", func(o *samltest.Options) { o.OmitConditions = true }, "ventana"},
		{"InResponseTo de otra petición", func(o *samltest.Options) { o.InResponseTo = "_otra-peticion" }, "InResponseTo"},
		{"sin InResponseTo", func(o *samltest.Options) { o.InResponseTo = "" }, "InResponseTo"},
		{"NameID transitorio", func(o *samltest.Options) { o.NameIDFormat = samltest.NameIDTransient }, "transitorio"},
		{"con DTD", func(o *samltest.Options) {
			o.RawTamper = func(b []byte) []byte { return append([]byte(`<!DOCTYPE x [<!ENTITY e "v">]>`), b...) }
		}, "DTD"},
		{"comprimida", func(o *samltest.Options) { o.RawTamper = samltest.Deflate }, "no es XML"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			o := samlOpts(cfg)
			tc.mod(&o)
			res, err := sso.VerifySAMLResponse(cfg, idp.Response(t, o), reqID)
			if err == nil {
				t.Fatalf("se aceptó la respuesta: %+v", res)
			}
			if got := reason(t, err); !strings.Contains(got, tc.want) {
				t.Fatalf("motivo %q, se esperaba que dijera %q (%v)", got, tc.want, err)
			}
		})
	}
}

func TestSAMLEntradasMalas(t *testing.T) {
	idp := samltest.New(t)
	cfg := samlCfg(t, idp)
	for name, in := range map[string]string{"vacía": "  \n", "no es base64": "%%%no%%%", "demasiado grande": strings.Repeat("A", (1<<20)+8)} {
		if _, err := sso.VerifySAMLResponse(cfg, in, reqID); err == nil {
			t.Errorf("%s: se aceptó", name)
		}
	}
	// base64 con saltos de línea, como lo parten algunos proveedores
	enc := idp.Response(t, samlOpts(cfg))
	var wrapped strings.Builder
	for i := 0; i < len(enc); i += 76 {
		wrapped.WriteString(enc[i:min(i+76, len(enc))] + "\r\n")
	}
	if _, err := sso.VerifySAMLResponse(cfg, wrapped.String(), reqID); err != nil {
		t.Fatalf("base64 partido en líneas: %v", err)
	}
}

func TestSAMLIdentidad(t *testing.T) {
	idp := samltest.New(t)
	cfg := samlCfg(t, idp)
	run := func(t *testing.T, cfg sso.SAMLConfig, mod func(o *samltest.Options)) sso.Claims {
		t.Helper()
		o := samlOpts(cfg)
		mod(&o)
		res, err := sso.VerifySAMLResponse(cfg, idp.Response(t, o), reqID)
		if err != nil {
			t.Fatal(err)
		}
		return res.Claims
	}
	t.Run("correo desde el NameID", func(t *testing.T) {
		cl := run(t, cfg, func(o *samltest.Options) { o.NoEmail = true; o.NameID = "Beto@Empresa.test" })
		if cl.Email != "beto@empresa.test" || cl.Subject != "Beto@Empresa.test" {
			t.Fatalf("%+v", cl)
		}
	})
	t.Run("sin correo en ningún lado", func(t *testing.T) {
		cl := run(t, cfg, func(o *samltest.Options) {
			o.NoEmail = true
			o.NameID = "u-1234"
			o.NameIDFormat = samltest.NameIDPersistent
		})
		if cl.Email != "" || cl.Subject != "u-1234" {
			t.Fatalf("%+v", cl)
		}
	})
	t.Run("atributo de correo elegido por la conexión", func(t *testing.T) {
		c := cfg
		c.AttrEmail = "correo_corporativo"
		cl := run(t, c, func(o *samltest.Options) {
			o.Attrs = map[string][]string{"correo_corporativo": {" JEFE@Empresa.test "}}
		})
		if cl.Email != "jefe@empresa.test" {
			t.Fatalf("%+v", cl)
		}
	})
	t.Run("el atributo elegido manda aunque haya otros", func(t *testing.T) {
		c := cfg
		c.AttrEmail = "no_existe"
		cl := run(t, c, func(o *samltest.Options) { o.NameID = "x"; o.NameIDFormat = samltest.NameIDPersistent })
		if cl.Email != "" {
			t.Fatalf("no se debe caer a otros atributos si la conexión eligió uno: %+v", cl)
		}
	})
	t.Run("nombre con nombre y apellido", func(t *testing.T) {
		cl := run(t, cfg, func(o *samltest.Options) {
			o.NoName = true
			o.Attrs = map[string][]string{"http://schemas.xmlsoap.org/ws/2005/05/identity/claims/givenname": {"Ana"}, "http://schemas.xmlsoap.org/ws/2005/05/identity/claims/surname": {"Prueba"}}
		})
		if cl.Name != "Ana Prueba" {
			t.Fatalf("%+v", cl)
		}
	})
	t.Run("amr de Entra", func(t *testing.T) {
		cl := run(t, cfg, func(o *samltest.Options) {
			o.Attrs = map[string][]string{"http://schemas.microsoft.com/claims/authnmethodsreferences": {"http://schemas.microsoft.com/claims/multipleauthn"}}
		})
		if !sso.HasAMR(cl.AMR, []string{"mfa"}) {
			t.Fatalf("amr: %v", cl.AMR)
		}
	})
	t.Run("sin segundo factor declarado", func(t *testing.T) {
		if cl := run(t, cfg, func(o *samltest.Options) {}); len(cl.AMR) != 0 {
			t.Fatalf("amr: %v", cl.AMR)
		}
	})
}

func TestSAMLPeticion(t *testing.T) {
	idp := samltest.New(t)
	cfg := samlCfg(t, idp)
	for _, signed := range []bool{false, true} {
		cfg.SignRequests = signed
		ar, err := sso.BuildSAMLRequest(cfg, "relevo-1")
		if err != nil {
			t.Fatal(err)
		}
		req := idp.ReadRequest(t, ar.URL, cfg.Key.CertDER)
		if req.ID != ar.ID || req.ACS != cfg.ACSURL || req.Issuer != cfg.SPEntityID || req.RelayState != "relevo-1" || req.Signed != signed {
			t.Fatalf("firmada=%v: %+v (id %s)", signed, req, ar.ID)
		}
		// cada petición lleva un ID nuevo
		ar2, _ := sso.BuildSAMLRequest(cfg, "relevo-2")
		if ar2.ID == ar.ID {
			t.Fatal("el ID de la petición se repitió")
		}
	}
}

func TestSAMLClaveSiguiente(t *testing.T) {
	idp := samltest.New(t)
	cfg := samlCfg(t, idp)
	next, err := sso.GenerateSPKey("acme", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	cfg.Next = &next
	xmlBytes, err := sso.SPMetadataXML(cfg, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var ed types.EntityDescriptor
	if err := xml.Unmarshal(xmlBytes, &ed); err != nil {
		t.Fatalf("metadatos del SP: %v\n%s", err, xmlBytes)
	}
	sp := ed.SPSSODescriptor
	if ed.EntityID != cfg.SPEntityID || sp == nil || len(sp.AssertionConsumerServices) != 1 || sp.AssertionConsumerServices[0].Location != cfg.ACSURL ||
		sp.AssertionConsumerServices[0].Binding != "urn:oasis:names:tc:SAML:2.0:bindings:HTTP-POST" || !sp.WantAssertionsSigned {
		t.Fatalf("metadatos del SP: %+v", ed)
	}
	var certs []string
	for _, kd := range sp.KeyDescriptors {
		if kd.Use == "signing" {
			certs = append(certs, kd.KeyInfo.X509Data.X509Certificates[0].Data)
		}
	}
	if len(certs) != 2 || certs[0] != cfg.Key.CertB64() || certs[1] != next.CertB64() {
		t.Fatalf("el certificado actual va primero y el siguiente después: %v", certs)
	}
}

func TestSAMLMetadatosDelProveedor(t *testing.T) {
	idp := samltest.New(t)
	md, err := sso.ParseIDPMetadata(idp.MetadataXML())
	if err != nil {
		t.Fatal(err)
	}
	if md.EntityID != idp.EntityID() || md.SSOURL != idp.SSOURL() || len(md.Certs) != 1 || md.Certs[0].B64 != idp.CertB64() {
		t.Fatalf("%+v", md)
	}
	good := string(idp.MetadataXML())
	cases := map[string]string{
		"con DTD":            `<!DOCTYPE x [<!ENTITY e "v">]>` + good,
		"una federación":     strings.Replace(strings.Replace(good, "<md:EntityDescriptor ", `<md:EntitiesDescriptor xmlns:md="urn:oasis:names:tc:SAML:2.0:metadata"><md:EntityDescriptor `, 1), "</md:EntityDescriptor>", "</md:EntityDescriptor></md:EntitiesDescriptor>", 1),
		"solo HTTP-POST":     strings.Replace(good, "HTTP-Redirect", "HTTP-Artifact", 1),
		"sin certificado":    strings.Replace(good, idp.CertB64(), "", 1),
		"no es XML de SAML":  `<html><body>hola</body></html>`,
		"vacío":              "",
		"demasiado grande":   good + strings.Repeat(" ", 600<<10),
		"certificado basura": strings.Replace(good, idp.CertB64(), "AAAA", 1),
	}
	for name, in := range cases {
		if _, err := sso.ParseIDPMetadata([]byte(in)); err == nil {
			t.Errorf("%s: se aceptaron los metadatos", name)
		}
	}
}

func TestSAMLDescargaDeMetadatos(t *testing.T) {
	idp := samltest.New(t)
	md, err := sso.NewClient(true).FetchIDPMetadata(context.Background(), idp.MetadataURL())
	if err != nil || md.EntityID != idp.EntityID() {
		t.Fatalf("%+v %v", md, err)
	}
	// Una instalación pública no llama a redes privadas: el proveedor de la prueba está en 127.0.0.1.
	if _, err := sso.NewClient(false).FetchIDPMetadata(context.Background(), idp.MetadataURL()); err == nil {
		t.Fatal("se descargaron metadatos de una dirección de bucle local")
	}
	for _, raw := range []string{"http://idp.example/metadata", "https://user:pass@idp.example/metadata", "https://169.254.169.254/latest", "https://10.0.0.5/m", "ftp://idp.example/m", "https://idp.example/m#x"} {
		if _, err := sso.NewClient(false).FetchIDPMetadata(context.Background(), raw); err == nil {
			t.Errorf("%s: se aceptó la dirección", raw)
		}
	}
	c := sso.NewClient(false)
	if err := c.CheckSSOURL("https://acme.okta.com/app/x/sso/saml?a=1"); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"http://acme.okta.com/sso", "https://u:p@acme.okta.com/sso", "https://acme.okta.com/sso#f", "javascript:alert(1)"} {
		if err := c.CheckSSOURL(raw); err == nil {
			t.Errorf("%s: se aceptó la dirección de inicio de sesión", raw)
		}
	}
}

func TestSAMLCertificados(t *testing.T) {
	idp := samltest.New(t)
	certs, err := sso.ParseCerts(idp.CertPEM() + "\n" + idp.CertPEM())
	if err != nil || len(certs) != 1 || certs[0].B64 != idp.CertB64() {
		t.Fatalf("PEM repetido se junta en uno: %+v %v", certs, err)
	}
	if certs, err = sso.ParseCerts(idp.CertB64()); err != nil || len(certs) != 1 {
		t.Fatalf("base64 sin cabecera: %+v %v", certs, err)
	}
	if fp := certs[0].Fingerprint; len(fp) != 95 || strings.Count(fp, ":") != 31 {
		t.Fatalf("huella: %s", fp)
	}
	if _, err := sso.ParseCerts("no soy un certificado"); err == nil {
		t.Fatal("texto cualquiera aceptado")
	}
	weak, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sso.ParseCerts(sso.CertPEM(b64(samltest.CertFor(t, weak)))); err == nil || !strings.Contains(err.Error(), "1024") {
		t.Fatalf("una clave RSA de 1024 bits se rechaza: %v", err)
	}
}

func TestSAMLClavesDelSP(t *testing.T) {
	k := samlSP(t)
	der, err := k.PrivateDER()
	if err != nil {
		t.Fatal(err)
	}
	back, err := sso.ParseSPKey(der, k.CertB64())
	if err != nil || !back.Key.Equal(k.Key) || back.Expires.Before(time.Now().Add(365*24*time.Hour)) {
		t.Fatalf("ida y vuelta: %v %+v", err, back.Expires)
	}
	other, err := sso.GenerateSPKey("otra", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sso.ParseSPKey(der, other.CertB64()); err == nil {
		t.Fatal("un certificado que no es de la clave se aceptó")
	}
	if !strings.HasPrefix(sso.CertPEM(k.CertB64()), "-----BEGIN CERTIFICATE-----") {
		t.Fatal("PEM")
	}
}

// Una aserción cifrada como la manda Keycloak (rsa-oaep con SHA-256 y MGF1-SHA256, identificadores de XML Encryption) y como la
// manda quien usa rsa-oaep-mgf1p (MGF1 siempre SHA-1). La biblioteca sin el parche de third_party/gosaml2 no abre ninguna.
func TestSAMLAsercionCifrada(t *testing.T) {
	idp := samltest.New(t)
	cfg := samlCfg(t, idp)
	for name, enc := range map[string]samltest.Encryption{
		"rsa-oaep SHA-256 (Keycloak)": {Bits: 256},
		"rsa-oaep SHA-512":            {Bits: 512},
		"rsa-oaep-mgf1p SHA-256":      {MGF1P: true, Bits: 256},
	} {
		for mode, sign := range map[string]samltest.Sign{"firma la aserción": samltest.SignAssertion, "firma las dos": samltest.SignBoth} {
			t.Run(name+", "+mode, func(t *testing.T) {
				o := samlOpts(cfg)
				o.Sign = sign
				e := enc
				e.CertDER = cfg.Key.CertDER
				o.Encrypt = &e
				res, err := sso.VerifySAMLResponse(cfg, idp.Response(t, o), reqID)
				if err != nil {
					t.Fatal(err)
				}
				if res.Claims.Email != "ana@empresa.test" {
					t.Fatalf("claims: %+v", res.Claims)
				}
			})
		}
	}
	// Cifrada para otra clave: no se abre.
	o := samlOpts(cfg)
	o.Encrypt = &samltest.Encryption{CertDER: samltest.CertFor(t, idp.Other), Bits: 256}
	if _, err := sso.VerifySAMLResponse(cfg, idp.Response(t, o), reqID); err == nil || reason(t, err) != "no pude descifrar la aserción con el certificado del SP" {
		t.Fatalf("cifrada para otra clave: %v", err)
	}
}
