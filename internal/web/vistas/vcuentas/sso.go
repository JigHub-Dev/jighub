package vcuentas

import (
	"context"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/sso"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// SSOFindVM es la pantalla «Entrar con SSO»: pide el correo para encontrar la organización por su dominio.
type SSOFindVM struct {
	vbase.AuthPage
	Email string
}

// SSOLinkVM es la pantalla que pide el consentimiento antes de vincular el SSO de una organización a la cuenta que ya entró.
type SSOLinkVM struct {
	vbase.Page
	Account store.User
	OrgName string // vacío si a esta persona no se le puede nombrar la organización
	Domain  string // con qué dominio la buscó, en «Entrar con SSO»
	Email   string // lo que escribió allí: el formulario lo vuelve a mandar
	Action  string
	// AsksFirst: en la nube vincular no suma a nadie (entrar en la organización se acepta aparte) y la sesión vale solo en ella.
	AsksFirst bool
}

// Who nombra a la organización hasta donde esta persona puede saber de ella.
func (v SSOLinkVM) Who(ctx context.Context) string {
	if v.OrgName != "" {
		return v.OrgName
	}
	return textos.CuentasEmpresaSSOOrgDelDominio.T(ctx, v.Domain)
}

// SSOWallVM es lo que ve quien abre una organización que exige SSO sin una sesión SSO reciente.
type SSOWallVM struct {
	vbase.Page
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
	vbase.OrgVM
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

// ssoPath es la base de las rutas de entrada de una organización.
func SsoPath(org store.Organization) string { return "/sso/" + vbase.Escape(org.SsoRef) }

// SSOSwitchVM pregunta antes de abrir la sesión que trae el proveedor o de cambiar a ella.
type SSOSwitchVM struct {
	vbase.AuthPage
	Org      store.Organization
	From, To string // identificadores de la cuenta abierta (vacío si no hay) y de la que trae el proveedor
}

func SsoBase(org store.Organization) string {
	return "/orgs/" + vbase.Escape(org.Slug) + "/seguridad/sso"
}

// ssoVariant da el estilo de un botón: el paso que toca ahora es el primario.
func ssoVariant(primary bool) string {
	if primary {
		return "primario"
	}
	return "secundario"
}

// ssoDisc es el resumen del descubrimiento que muestra la prueba del proveedor.
type ssoDisc = sso.Discovery

func ssoBaseOf(vm SSOSettingsVM) string { return SsoBase(vm.Org) }

func ssoSecretHint(ctx context.Context, f SSOForm) string {
	if f.HasSecret {
		return textos.CuentasEmpresaSSOSecretoHay.T(ctx)
	}
	return textos.CuentasEmpresaSSOSecretoDa.T(ctx)
}

func ssoRoleLabel(ctx context.Context, role string) string { return roleName(ctx, authz.Role(role)) }
