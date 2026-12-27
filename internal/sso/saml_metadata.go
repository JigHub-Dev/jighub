package sso

import (
	"bytes"
	"context"
	"encoding/xml"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	dsigtypes "github.com/russellhaering/goxmldsig/types"
	"jighub/third_party/gosaml2/types"

	"jighub/internal/idioma"
	"jighub/internal/netguard"
	"jighub/internal/textos"
)

// Metadatos SAML: los del proveedor (se leen) y los del SP (se publican).

const (
	bindingRedirect = "urn:oasis:names:tc:SAML:2.0:bindings:HTTP-Redirect"
	bindingPost     = "urn:oasis:names:tc:SAML:2.0:bindings:HTTP-POST"
	protocolNS      = "urn:oasis:names:tc:SAML:2.0:protocol"

	// MaxMetadata es lo más grande que se acepta de unos metadatos (los de un proveedor suelen ocupar 5 a 20 KiB).
	MaxMetadata = 512 << 10
)

// IDPMetadata es lo que se necesita de los metadatos de un proveedor.
type IDPMetadata struct {
	EntityID   string
	SSOURL     string // SingleSignOnService con HTTP-Redirect
	Certs      []IDPCert
	WantsSigns bool // el proveedor pide que las peticiones vayan firmadas
	ValidUntil time.Time
}

// rejectDTD frena cualquier XML con DTD o entidades: ni los metadatos ni las respuestas SAML las necesitan, y son la puerta de
// XXE y de las bombas de entidades. encoding/xml no las expande, pero no se confía en eso.
func rejectDTD(raw []byte) error {
	low := bytes.ToLower(raw)
	if bytes.Contains(low, []byte("<!doctype")) || bytes.Contains(low, []byte("<!entity")) {
		return idioma.NuevoError(textos.EnjambreAccesoMetaDTD)
	}
	return nil
}

// ParseIDPMetadata lee los metadatos de UN proveedor. Una federación (EntitiesDescriptor con varios) no se admite: elegir el
// primero que aparezca sería confiar en quien armó la lista.
func ParseIDPMetadata(raw []byte) (IDPMetadata, error) {
	if len(raw) > MaxMetadata { // antes de recortar: el relleno también cuenta, y una descarga cortada no pasa por entera
		return IDPMetadata{}, idioma.NuevoError(textos.EnjambreAccesoMetaGrandes)
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return IDPMetadata{}, idioma.NuevoError(textos.EnjambreAccesoMetaVacios)
	}
	if err := rejectDTD(raw); err != nil {
		return IDPMetadata{}, err
	}
	if root := rootElement(raw); root.Local == "EntitiesDescriptor" {
		return IDPMetadata{}, idioma.NuevoError(textos.EnjambreAccesoMetaFederacion)
	}
	var ed types.EntityDescriptor
	if err := xml.NewDecoder(bytes.NewReader(raw)).Decode(&ed); err != nil {
		return IDPMetadata{}, idioma.NuevoError(textos.EnjambreAccesoMetaNoSAML)
	}
	if strings.TrimSpace(ed.EntityID) == "" {
		return IDPMetadata{}, idioma.NuevoError(textos.EnjambreAccesoMetaSinEntityID)
	}
	idp := ed.IDPSSODescriptor
	if idp == nil {
		return IDPMetadata{}, idioma.NuevoError(textos.EnjambreAccesoMetaSinIdP)
	}
	out := IDPMetadata{EntityID: strings.TrimSpace(ed.EntityID), WantsSigns: idp.WantAuthnRequestsSigned, ValidUntil: ed.ValidUntil}
	for _, s := range idp.SingleSignOnServices {
		if s.Binding == bindingRedirect && strings.TrimSpace(s.Location) != "" {
			out.SSOURL = strings.TrimSpace(s.Location)
			break
		}
	}
	if out.SSOURL == "" {
		return IDPMetadata{}, idioma.NuevoError(textos.EnjambreAccesoMetaSinRedirect)
	}
	var b64s []string
	for _, kd := range idp.KeyDescriptors {
		if kd.Use != "" && kd.Use != "signing" {
			continue
		}
		for _, c := range kd.KeyInfo.X509Data.X509Certificates {
			b64s = append(b64s, c.Data)
		}
	}
	if len(b64s) == 0 {
		return IDPMetadata{}, idioma.NuevoError(textos.EnjambreAccesoMetaSinCert)
	}
	certs, err := parseCertList(b64s)
	if err != nil {
		return IDPMetadata{}, err
	}
	out.Certs = certs
	return out, nil
}

// rootElement es el nombre del primer elemento del XML (vacío si no se puede leer).
func rootElement(raw []byte) xml.Name {
	dec := xml.NewDecoder(bytes.NewReader(raw))
	for {
		tok, err := dec.Token()
		if err != nil {
			return xml.Name{}
		}
		if se, ok := tok.(xml.StartElement); ok {
			return se.Name
		}
	}
}

// checkFetchURL valida la dirección de unos metadatos antes de pedirlos. A diferencia del issuer de OIDC, puede llevar parámetros
// (Entra los usa: ?appid=…), pero nunca usuario y clave ni una red privada.
func (c *Client) checkFetchURL(raw string) (*url.URL, error) {
	if len(raw) > 2048 {
		return nil, idioma.NuevoError(textos.EnjambreAccesoMetaDirLarga)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" {
		return nil, idioma.NuevoError(textos.EnjambreAccesoMetaDirMala)
	}
	if u.Scheme != "https" && !(c.allowPrivate && u.Scheme == "http") {
		return nil, idioma.NuevoError(textos.EnjambreAccesoMetaDirHttps)
	}
	if !c.allowPrivate {
		h := strings.ToLower(u.Hostname())
		if ip := net.ParseIP(h); ip != nil && netguard.Internal(ip) {
			return nil, idioma.NuevoError(textos.EnjambreAccesoMetaRedPrivada)
		}
		if netguard.LocalName(h) {
			return nil, idioma.NuevoError(textos.EnjambreAccesoMetaLocal)
		}
	}
	return u, nil
}

// CheckSSOURL valida la dirección de inicio de sesión del proveedor. El servidor no la llama (la visita el navegador), pero se
// guarda y se manda a la persona, así que se exige https y que no lleve usuario ni fragmento.
func (c *Client) CheckSSOURL(raw string) error {
	if len(raw) > 2048 {
		return idioma.NuevoError(textos.EnjambreAccesoSsoDirLarga)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" {
		return idioma.NuevoError(textos.EnjambreAccesoSsoDirMala)
	}
	if u.Scheme != "https" && !(c.allowPrivate && u.Scheme == "http") {
		return idioma.NuevoError(textos.EnjambreAccesoSsoDirHttps)
	}
	return nil
}

// FetchIDPMetadata descarga y lee los metadatos de una dirección, con la misma defensa contra SSRF que el descubrimiento de OIDC.
func (c *Client) FetchIDPMetadata(ctx context.Context, raw string) (IDPMetadata, error) {
	u, err := c.checkFetchURL(strings.TrimSpace(raw))
	if err != nil {
		return IDPMetadata{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return IDPMetadata{}, err
	}
	req.Header.Set("Accept", "application/samlmetadata+xml, application/xml, text/xml")
	resp, err := c.http.Do(req)
	if err != nil {
		return IDPMetadata{}, &errDato{say: func(ctx context.Context) string { return textos.EnjambreAccesoMetaNoDescargo.T(ctx, u.Host) }, cause: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return IDPMetadata{}, &errDato{say: func(ctx context.Context) string { return textos.EnjambreAccesoMetaContesto.T(ctx, resp.StatusCode) }}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxMetadata+1))
	if err != nil {
		return IDPMetadata{}, &errDato{say: func(ctx context.Context) string { return textos.EnjambreAccesoMetaNoLei.T(ctx, u.Host) }, cause: err}
	}
	return ParseIDPMetadata(body)
}

// ---- metadatos del SP ----

// SPMetadataXML son los metadatos del SP de una conexión: entityID, dirección de retorno (ACS) y el certificado actual y el
// siguiente (la rotación se publica antes de usarse, para que el proveedor ya lo conozca).
func SPMetadataXML(cfg SAMLConfig, now time.Time) ([]byte, error) {
	if cfg.Key == nil {
		return nil, idioma.NuevoError(textos.EnjambreAccesoMetaSinCertSP)
	}
	var kds []types.KeyDescriptor
	for _, k := range []*SPKey{cfg.Key, cfg.Next} {
		if k == nil {
			continue
		}
		info := dsigtypes.KeyInfo{X509Data: dsigtypes.X509Data{X509Certificates: []dsigtypes.X509Certificate{{Data: k.CertB64()}}}}
		kds = append(kds,
			types.KeyDescriptor{Use: "signing", KeyInfo: info},
			types.KeyDescriptor{Use: "encryption", KeyInfo: info, EncryptionMethods: []types.EncryptionMethod{
				{Algorithm: types.MethodAES128GCM}, {Algorithm: types.MethodAES256GCM}, {Algorithm: types.MethodAES128CBC}, {Algorithm: types.MethodAES256CBC}}})
	}
	ed := types.EntityDescriptor{
		ValidUntil: now.UTC().Add(30 * 24 * time.Hour),
		EntityID:   cfg.SPEntityID,
		SPSSODescriptor: &types.SPSSODescriptor{
			AuthnRequestsSigned:        cfg.SignRequests,
			WantAssertionsSigned:       true,
			ProtocolSupportEnumeration: protocolNS,
			KeyDescriptors:             kds,
			NameIDFormats: []string{
				"urn:oasis:names:tc:SAML:1.1:nameid-format:emailAddress",
				"urn:oasis:names:tc:SAML:2.0:nameid-format:persistent",
				"urn:oasis:names:tc:SAML:1.1:nameid-format:unspecified",
			},
			AssertionConsumerServices: []types.IndexedEndpoint{{Binding: bindingPost, Location: cfg.ACSURL, Index: 0}},
		},
	}
	body, err := xml.MarshalIndent(ed, "", "  ")
	if err != nil {
		return nil, err
	}
	return append([]byte(xml.Header), body...), nil
}
