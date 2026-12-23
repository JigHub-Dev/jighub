package oauthsrv

import (
	"context"
	"slices"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/rls"
)

// Un cliente MCP se registra solo y no puede pedir más que leer, comentar y proponer. Lo demás que hace un agente se lo deja
// la persona, casilla a casilla, al autorizarlo: nada viene marcado y lo ya autorizado no gana nada.

// mcpOptional es lo que se puede dejar así.
var mcpOptional = []authz.Action{authz.ProjectComment, authz.ProjectPropose, authz.ProjectLand, authz.ProjectChecks, authz.ProjectDeploy,
	authz.ProjectApprove, authz.ProjectSettings, authz.ProjectVisibility, authz.ProjectArchive, authz.ProjectRename,
	authz.ProjectCreate, authz.OrgProjectCreate, authz.UserNotifications, authz.UserCommunity, authz.UserSnippets,
	authz.OrgCollections, authz.UserProfile,
	authz.OrgInvites, authz.ProjectInvites, authz.OrgProperties,
	authz.AccountSessions, authz.OrgExport, authz.OrgTeams, authz.OrgAnnounce, authz.UserBlocks,
	authz.UserNotifySettings}

// takesExtras dice si a esa aplicación, pidiendo ese recurso, se le pueden dejar permisos que no registró.
func (s *Service) takesExtras(dynamic bool, resource string) bool {
	return dynamic && resource == s.MCPResource()
}

// appCap es lo más que la aplicación puede llevar: lo registrado y, en un cliente MCP, además lo que la persona le marcó (que
// ya está en su autorización: quien llama lo cruza con ella).
func (s *Service) appCap(dynamic bool, resource string, registered []string) []string {
	if !s.takesExtras(dynamic, resource) {
		return registered
	}
	return append(actionStrings(mcpOptional), registered...)
}

// Extras son las casillas sin marcar de la pantalla de autorizar.
func (s *Service) Extras(a Authorization) []ScopeInfo {
	if !s.takesExtras(a.App.Dynamic, a.Resource) {
		return nil
	}
	var rest []string
	for _, x := range actionStrings(mcpOptional) {
		if !contains(a.Scopes, x) {
			rest = append(rest, x)
		}
	}
	return Describe(rest)
}

// withExtras suma a lo pedido lo que la persona marcó. Devuelve falso si marcó algo que no se ofrecía.
func (s *Service) withExtras(a Authorization, marked []string) ([]string, bool) {
	out := slices.Clone(a.Scopes)
	offered := s.Extras(a)
	for _, m := range marked {
		if !slices.ContainsFunc(offered, func(i ScopeInfo) bool { return i.Scope == m }) {
			return nil, false
		}
		if !contains(out, m) {
			out = append(out, m)
		}
	}
	slices.Sort(out)
	return out, true
}

// capExtras deja, en las organizaciones que aprueban sus aplicaciones, solo lo que la aplicación registró: es lo que su dueño
// vio al aprobarla.
func (s *Service) capExtras(ctx context.Context, registered []string, perms []authz.Action, caps map[uuid.UUID]authz.Ceiling) (map[uuid.UUID]authz.Ceiling, error) {
	if !slices.ContainsFunc(perms, func(p authz.Action) bool { return !contains(registered, string(p)) }) {
		return caps, nil
	}
	orgs, err := s.q.OAuthOrgsRequiringApproval(rls.Maintenance(ctx, "token de un cliente MCP: organizaciones que aprueban sus aplicaciones"))
	if err != nil {
		return nil, err
	}
	if caps == nil {
		caps = map[uuid.UUID]authz.Ceiling{}
	}
	for _, org := range orgs {
		c, capped := caps[org]
		top := map[authz.Action]bool{}
		for _, sc := range registered {
			if a := authz.Action(sc); !capped || c.Permissions[a] {
				top[a] = true
			}
		}
		c.Permissions = top
		caps[org] = c
	}
	return caps, nil
}
