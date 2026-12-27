package vcuentas

import (
	"context"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/textos"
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
func accessRole(ctx context.Context, role string) string {
	if role == "" {
		return textos.CuentasEmpresaQuienHoyNada.T(ctx)
	}
	return roleName(ctx, authz.Role(role))
}

func accessWhere(x accounts.AccessRow) string {
	if x.Project == "" {
		return x.Org
	}
	return x.Org + "/" + x.Project
}

func accessUsed(ctx context.Context, c accounts.AccessCredential) string {
	if c.LastUsed == nil {
		return textos.CuentasEmpresaSinUsoAnotado.T(ctx)
	}
	return c.LastUsed.UTC().Format(accounts.AccessDateLayout)
}

var credentialLabels = map[string]idioma.Texto{
	accounts.CredentialToken: textos.CuentasEmpresaCredToken, accounts.CredentialSession: textos.CuentasEmpresaCredSesion, accounts.CredentialCI: textos.CuentasEmpresaCredCI,
	accounts.CredentialApp: textos.CuentasEmpresaCredApp, accounts.CredentialRunner: textos.CuentasEmpresaCredRunner, accounts.CredentialSCIM: textos.CuentasEmpresaCredSCIM,
}
