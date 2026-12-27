package vcuentas

import (
	"context"
	"github.com/a-h/templ"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"time"
)

// SAMLForm son los valores del formulario de la conexión SAML.
type SAMLForm struct {
	Name         string
	EntityID     string
	SSOURL       string
	Certs        string // PEM
	AttrEmail    string
	AttrName     string
	AMR          string
	Domains      map[string]bool
	Role         authz.Role
	JIT          bool
	SignRequests bool
	IdPInitiated bool
	Hours        int
	MetadataURL  string // de dónde se leyeron los datos del proveedor, si fue de una dirección
	Exists       bool
	EntityLocked bool // el proveedor (entityID) no cambia en una conexión que ya existe
}

// CertView es un certificado del SP para mostrarlo.
type CertView struct {
	Fingerprint string
	Expires     time.Time
	Expired     bool
	Soon        bool // vence en menos de 60 días
}

// SAMLVM es lo propio de la pantalla de una conexión SAML.
type SAMLVM struct {
	Form       SAMLForm
	SPEntityID string
	ACS        string
	Metadata   string // dirección de los metadatos del SP
	SPCert     *CertView
	NextCert   *CertView
	IDPCerts   []SamlCertRow
	Probe      *SamlProbeView
	MetaInput  string // XML pegado (se conserva si el formulario vuelve con un error)
	MetaURL    string // dirección escrita
}

// SAMLBounceVM es la página que reenvía la respuesta del proveedor desde jighub.
type SAMLBounceVM struct {
	vbase.AuthPage
	Action     string
	Response   string
	RelayState string
}

func samlBaseOf(vm SSOSettingsVM) string { return SsoBase(vm.Org) + "/saml" }

func CertWhen(ctx context.Context, cv *CertView) string {
	if cv == nil {
		return ""
	}
	day := vbase.Fecha(cv.Expires)
	if !cv.Expires.IsZero() {
		day = idioma.Dia(ctx, cv.Expires.Local())
	}
	switch {
	case cv.Expired:
		return textos.CuentasEmpresaSAMLVencio.T(ctx, day)
	case cv.Soon:
		return textos.CuentasEmpresaSAMLVencePronto.T(ctx, day)
	}
	return textos.CuentasEmpresaSAMLVence.T(ctx, day)
}

func CertPillKind(cv *CertView) string {
	switch {
	case cv.Expired:
		return "peligro"
	case cv.Soon:
		return "aviso"
	}
	return "ok"
}

// ssoPolicy son los campos de política que comparten OIDC y SAML (dominios, rol, alta automática, segundo factor, horas).
type ssoPolicy struct {
	Domains    map[string]bool
	Role       authz.Role
	JIT        bool
	AMR        string
	Hours      int
	AMRExample string
	AMRHint    string
}

func ssoPolicyOIDC(ctx context.Context, f SSOForm) ssoPolicy {
	return ssoPolicy{Domains: f.Domains, Role: f.Role, JIT: f.JIT, AMR: f.AMR, Hours: f.Hours, AMRExample: "mfa, hwk",
		AMRHint: textos.CuentasEmpresaSAMLAMROIDC.T(ctx)}
}

func ssoPolicySAML(ctx context.Context, f SAMLForm) ssoPolicy {
	return ssoPolicy{Domains: f.Domains, Role: f.Role, JIT: f.JIT, AMR: f.AMR, Hours: f.Hours, AMRExample: "mfa, otp",
		AMRHint: textos.CuentasEmpresaSAMLAMRSAML.T(ctx)}
}

func ssoTabAttrs(current bool) templ.Attributes {
	if current {
		return templ.Attributes{"aria-current": "page"}
	}
	return nil
}

// samlProbeView es lo que se leyó de los datos del proveedor, listo para mostrar.
type SamlProbeView struct {
	EntityID, SSOURL string
	Certs            []SamlCertRow
	WantsSigned      bool
}

// samlCertRow es un certificado del proveedor listo para mostrar.
type SamlCertRow struct {
	Subject, Fingerprint, Kind string
	Cert                       *CertView
}

func samlMetaURLHint(ctx context.Context, f SAMLForm) string {
	if f.MetadataURL != "" {
		return textos.CuentasEmpresaSAMLSeLeyeron.T(ctx, f.MetadataURL)
	}
	return textos.CuentasEmpresaSAMLDescarga.T(ctx)
}

func ssoProtoLabel(p string) string {
	if p == "saml" {
		return "SAML"
	}
	return "OIDC"
}

func ssoTestIntro(ctx context.Context, p string) string {
	if p == "saml" {
		return textos.CuentasEmpresaSAMLIntroSAML.T(ctx)
	}
	return textos.CuentasEmpresaSAMLIntroOIDC.T(ctx)
}

func ssoTestHref(vm SSOSettingsVM) string {
	if vm.Protocol == "saml" {
		return SsoPath(vm.Org) + "/saml/entrar?prueba=1"
	}
	return SsoPath(vm.Org) + "/entrar?prueba=1"
}
