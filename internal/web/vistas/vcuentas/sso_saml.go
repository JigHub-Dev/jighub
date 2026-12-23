package vcuentas

import (
	"github.com/a-h/templ"
	"jighub/internal/authz"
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

func CertWhen(cv *CertView) string {
	if cv == nil {
		return ""
	}
	switch {
	case cv.Expired:
		return "Venció el " + vbase.Fecha(cv.Expires)
	case cv.Soon:
		return "Vence el " + vbase.Fecha(cv.Expires) + " (pronto)"
	}
	return "Vence el " + vbase.Fecha(cv.Expires)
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

func ssoPolicyOIDC(f SSOForm) ssoPolicy {
	return ssoPolicy{Domains: f.Domains, Role: f.Role, JIT: f.JIT, AMR: f.AMR, Hours: f.Hours, AMRExample: "mfa, hwk",
		AMRHint: "Valores de amr del id_token con los que tu proveedor da fe de un segundo factor. Vacío: quien tenga verificación en dos pasos en jighub la sigue usando también aquí."}
}

func ssoPolicySAML(f SAMLForm) ssoPolicy {
	return ssoPolicy{Domains: f.Domains, Role: f.Role, JIT: f.JIT, AMR: f.AMR, Hours: f.Hours, AMRExample: "mfa, otp",
		AMRHint: "Valores con los que tu proveedor da fe de un segundo factor: mfa, otp, sc… (jighub los lee del contexto de autenticación de la aserción y de un atributo amr). Vacío: quien tenga verificación en dos pasos en jighub la sigue usando también aquí."}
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
	Subject, Fingerprint, When, Kind string
}

func samlMetaURLHint(f SAMLForm) string {
	if f.MetadataURL != "" {
		return "Se leyeron de " + f.MetadataURL + ". Escribe una dirección para volver a leerlos (por ejemplo cuando el proveedor rota su certificado)."
	}
	return "jighub la descarga desde el servidor (solo https, nunca direcciones internas)."
}

func ssoProtoLabel(p string) string {
	if p == "saml" {
		return "SAML"
	}
	return "OIDC"
}

func ssoTestIntro(p string) string {
	if p == "saml" {
		return "Antes de activarla, entra una vez de prueba: pasas por tu proveedor y jighub comprueba la firma, la audiencia, el destino y las reglas de dominio, sin crear cuentas ni sesiones. Se vuelve a pedir si cambias la dirección de inicio de sesión, los certificados, los atributos o las opciones de firma."
	}
	return "Antes de activarla, entra una vez de prueba: pasas por tu proveedor y jighub comprueba el id_token y las reglas de dominio, sin crear cuentas ni sesiones. Se vuelve a pedir si cambias el cliente o su secreto."
}

func ssoTestHref(vm SSOSettingsVM) string {
	if vm.Protocol == "saml" {
		return SsoPath(vm.Org) + "/saml/entrar?prueba=1"
	}
	return SsoPath(vm.Org) + "/entrar?prueba=1"
}
