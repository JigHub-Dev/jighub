package mcpsrv

// Privilegios de los miembros de una organización. Solo lectura: cambiarlos es de un dueño en la web.

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/enclaro"
)

type memberPrivilegesInput struct {
	Org string `json:"org" jsonschema:"organización (nombre corto)"`
}

func registerMemberPrivileges(srv *mcp.Server, s *session) {
	add(srv, "member_privileges", "Privilegios de los miembros", "Lo que pueden los miembros no dueños de una organización y sus agentes. Míralo antes de crear o publicar.", true, s.memberPrivileges)
}

func (s *session) memberPrivileges(ctx context.Context, in memberPrivilegesInput) (string, error) {
	base, err := orgPath(in.Org)
	if err != nil {
		return "", err
	}
	var p struct {
		ProjectCreation     string `json:"project_creation"`
		TeamCreation        string `json:"team_creation"`
		MemberMaxVisibility string `json:"member_max_visibility"`
		MemberBaseRole      string `json:"member_base_role"`
		OutsideInvitations  string `json:"outside_invitations"`
	}
	if err := s.get(ctx, base+"/member-privileges", &p); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.line("Privilegios de los miembros de %s:", in.Org)
	t.line("- Crean proyectos: %s", t.inline(p.ProjectCreation, 20))
	t.line("- Crean equipos: %s", t.inline(p.TeamCreation, 20))
	t.line("- Visibilidad máxima que pone quien no es dueño: %s", t.inline(p.MemberMaxVisibility, 20))
	t.line("- Permiso base en proyectos internos y públicos: %s", t.inline(enclaro.Rol(p.MemberBaseRole), 40))
	t.line("- Dan acceso a gente de fuera: %s", t.inline(p.OutsideInvitations, 20))
	return t.finish(), nil
}
