package vcuentas

import (
	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/web/vistas/vbase"
)

// AccessReportVM es el informe en pantalla. Base es la ruta de la que cuelgan las descargas; Query, sus filtros.
type AccessReportVM struct {
	Report accounts.AccessReport
	Base   string
	Query  string
	// Error dice por qué el filtro no dio nada.
	Error string
}

// OrgAccessVM es la pestaña «Quién puede qué» de la organización.
type OrgAccessVM struct {
	vbase.OrgVM
	AccessReportVM
}

// ProjectAccessReportVM es la misma página para un proyecto.
type ProjectAccessReportVM struct {
	vbase.ProjectSettingsVM
	AccessReportVM
}

// OwnAccessVM es «Mis accesos». Agents son los agentes propios que se pueden mirar.
type OwnAccessVM struct {
	vbase.Page
	AccessReportVM
	Agent  string
	Agents []string
}

func (vm AccessReportVM) file(format string) string {
	href := vm.Base + "/" + format
	if vm.Query != "" {
		href += "?" + vm.Query
	}
	return href
}

// accessRole es el rol de hoy escrito.
func accessRole(role string) string {
	if role == "" {
		return "Hoy nada"
	}
	return authz.Role(role).Label()
}

func accessWhere(x accounts.AccessRow) string {
	if x.Project == "" {
		return x.Org
	}
	return x.Org + "/" + x.Project
}

func accessUsed(c accounts.AccessCredential) string {
	if c.LastUsed == nil {
		return "Sin uso anotado"
	}
	return c.LastUsed.UTC().Format(accounts.AccessDateLayout)
}

var credentialLabels = map[string]string{
	accounts.CredentialToken: "Token de agente", accounts.CredentialSession: "Sesión de agente", accounts.CredentialCI: "Política de CI",
	accounts.CredentialApp: "Aplicación instalada", accounts.CredentialRunner: "Runner", accounts.CredentialSCIM: "Token de SCIM",
}
