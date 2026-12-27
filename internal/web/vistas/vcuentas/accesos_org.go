package vcuentas

import (
	"context"

	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/tokens"
	"jighub/internal/web/vistas/vbase"
	"strings"
	"time"
)

// OrgTokenAccessVM es la página. Account es la cuenta por la que se filtra.
type OrgTokenAccessVM struct {
	vbase.OrgVM
	List      []tokens.OrgAccess
	Truncated bool
	Account   string
	// ApprovalSince: desde cuándo se exige aprobar los accesos; cero, no se exige.
	ApprovalSince time.Time
	// AgentTop: el rol máximo de los agentes; vacío, sin tope.
	AgentTop authz.Role
}

// orgAccessKind dice qué es la fila.
func orgAccessKind(ctx context.Context, a tokens.OrgAccess) string {
	what := textos.ComunToken.T(ctx)
	switch a.Kind {
	case "sesion":
		what = textos.CuentasEmpresaClaseSesion.T(ctx)
	case "ci":
		what = textos.CuentasEmpresaClaseCI.T(ctx)
	}
	if a.Name != "" {
		what = textos.CuentasEmpresaClaseNombre.T(ctx, what, a.Name)
	}
	return what
}

// orgAccessReach dice a qué llega dentro de la organización.
func orgAccessReach(ctx context.Context, a tokens.OrgAccess) string {
	if a.AllProjects {
		return textos.CuentasEmpresaAlcanceTodo.T(ctx)
	}
	if len(a.Projects) == 0 {
		return textos.CuentasEmpresaAlcanceNada.T(ctx)
	}
	return textos.CuentasEmpresaAlcanceLista.T(ctx, strings.Join(a.Projects, ", "))
}

// agentTops son las opciones del tope; la vacía lo quita.
var agentTops = []struct {
	Role  authz.Role
	Label idioma.Texto
}{
	{authz.RoleNone, textos.CuentasEmpresaTopeSin},
	{authz.RoleReader, textos.CuentasEmpresaTopeLector},
	{authz.RoleContributor, textos.CuentasEmpresaTopeContribuye},
	{authz.RoleMaintainer, textos.CuentasEmpresaTopeMantenedor},
}

// roleName es el nombre del rol en el idioma de ctx.
func roleName(ctx context.Context, r authz.Role) string { return vbase.RoleName(ctx, r) }
