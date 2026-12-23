package vcuentas

import (
	"jighub/internal/authz"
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
func orgAccessKind(a tokens.OrgAccess) string {
	what := "Token"
	switch a.Kind {
	case "sesion":
		what = "Sesión de aplicación o de terminal"
	case "ci":
		what = "Política de CI"
	}
	if a.Name != "" {
		what += " «" + a.Name + "»"
	}
	return what
}

// orgAccessReach dice a qué llega dentro de la organización.
func orgAccessReach(a tokens.OrgAccess) string {
	if a.AllProjects {
		return "Sin lista de proyectos: llega a todo lo que la cuenta alcance aquí."
	}
	if len(a.Projects) == 0 {
		return "Ningún proyecto de esta organización en su lista."
	}
	return "Proyectos: " + strings.Join(a.Projects, ", ") + "."
}

// agentTops son las opciones del tope; la vacía lo quita.
var agentTops = []struct {
	Role  authz.Role
	Label string
}{
	{authz.RoleNone, "Sin tope: lo que diga su rol"},
	{authz.RoleReader, "Lector: leen, comentan y proponen, no entran cambios"},
	{authz.RoleContributor, "Contribuidor: además entran cambios"},
	{authz.RoleMaintainer, "Mantenedor: además aprueban y cambian ajustes"},
}
