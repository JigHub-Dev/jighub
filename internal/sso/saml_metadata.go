package sso

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	dsigtypes "github.com/russellhaering/goxmldsig/types"
	"jighub/third_party/gosaml2/types"

	"jighub/internal/netguard"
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
		return errors.New("el XML lleva una definición de tipo de documento (DTD) o entidades, que no se admiten")
	}
	return nil
}

// ParseIDPMetadata lee los metadatos de UN proveedor. Una federación (EntitiesDescriptor con varios) no se admite: elegir el
// primero que aparezca sería confiar en quien armó la lista.
func ParseIDPMetadata(raw []byte) (IDPMetadata, error) {
	if len(raw) > MaxMetadata { // antes de recortar: el relleno también cuenta, y una descarga cortada no pasa por entera
		return IDPMetadata{}, errors.New("los metadatos no pueden pasar de 512 KiB")
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return IDPMetadata{}, errors.New("los metadatos están vacíos")
	}
	if err := rejectDTD(raw); err != nil {
		return IDPMetadata{}, err
	}
	if root := rootElement(raw); root.Local == "EntitiesDescriptor" {
		return IDPMetadata{}, errors.New("son metadatos de una federación con varios proveedores: pega los de uno solo (un EntityDescriptor)")
	}
	var ed types.EntityDescriptor
	if err := xml.NewDecoder(bytes.NewReader(raw)).Decode(&ed); err != nil {
		return IDPMetadata{}, errors.New("no son metadatos SAML (se esperaba un EntityDescriptor)")
	}
	if strings.TrimSpace(ed.EntityID) == "" {
		return IDPMetadata{}, errors.New("los metadatos no traen el entityID del proveedor")
	}
	idp := ed.IDPSSODescriptor
	if idp == nil {
		return IDPMetadata{}, errors.New("los metadatos no describen a un proveedor de identidad (falta IDPSSODescriptor)")
	}
	out := IDPMetadata{EntityID: strings.TrimSpace(ed.EntityID), WantsSigns: idp.WantAuthnRequestsSigned, ValidUntil: ed.ValidUntil}
	for _, s := range idp.SingleSignOnServices {
		if s.Binding == bindingRedirect && strings.TrimSpace(s.Location) != "" {
			out.SSOURL = strings.TrimSpace(s.Location)
			break
		}
	}
	if out.SSOURL == "" {
		return IDPMetadata{}, errors.New("el proveedor no publica un inicio de sesión con HTTP-Redirect, que es el que usa jighub")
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
		return IDPMetadata{}, errors.New("los metadatos no traen un certificado de firma del proveedor")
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
		return nil, errors.New("la dirección de los metadatos es demasiado larga")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" {
		return nil, errors.New("la dirección de los metadatos no es válida")
	}
	if u.Scheme != "https" && !(c.allowPrivate && u.Scheme == "http") {
		return nil, errors.New("la dirección de los metadatos debe empezar por https://")
	}
	if !c.allowPrivate {
		h := strings.ToLower(u.Hostname())
		if ip := net.ParseIP(h); ip != nil && netguard.Internal(ip) {
			return nil, errors.New("esa dirección es de una red privada; esta instalación solo admite proveedores públicos")
		}
		if netguard.LocalName(h) {
			return nil, errors.New("esa dirección es local; esta instalación solo admite proveedores públicos")
		}
	}
	return u, nil
}

// CheckSSOURL valida la dirección de inicio de sesión del proveedor. El servidor no la llama (la visita el navegador), pero se
// guarda y se manda a la persona, así que se exige https y que no lleve usuario ni fragmento.
func (c *Client) CheckSSOURL(raw string) error {
	if len(raw) > 2048 {
		return errors.New("la dirección de inicio de sesión del proveedor es demasiado larga")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" {
		return errors.New("la dirección de inicio de sesión del proveedor no es válida")
	}
	if u.Scheme != "https" && !(c.allowPrivate && u.Scheme == "http") {
		return errors.New("la dirección de inicio de sesión del proveedor debe empezar por https://")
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
		return IDPMetadata{}, fmt.Errorf("no pude descargar los metadatos de %s: %w", u.Host, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return IDPMetadata{}, fmt.Errorf("el proveedor contestó %d al pedir los metadatos", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxMetadata+1))
	if err != nil {
		return IDPMetadata{}, fmt.Errorf("no pude leer los metadatos de %s: %w", u.Host, err)
	}
	return ParseIDPMetadata(body)
}

// ---- metadatos del SP ----

// SPMetadataXML son los metadatos del SP de una conexión: entityID, dirección de retorno (ACS) y el certificado actual y el
// siguiente (la rotación se publica antes de usarse, para que el proveedor ya lo conozca).
func SPMetadataXML(cfg SAMLConfig, now time.Time) ([]byte, error) {
	if cfg.Key == nil {
		return nil, errors.New("la conexión no tiene certificado del SP")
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
