// Package recuerdo envuelve las consultas de sesión, permisos y cabecera para que cada petición las haga una sola vez
// (db.Once dice cuándo vale lo recordado).
package recuerdo

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/db"
	"jighub/internal/store"
)

// Queries son las consultas recordando, dentro de cada petición, lo que se pregunta varias veces. Lleva *store.Queries entero:
// lo que no está aquí sigue igual.
type Queries struct{ *store.Queries }

// Recuerda marca a quien recuerda (authz solo lee por adelantado con estas consultas: con otras preguntaría dos veces).
func (r Queries) Recuerda() {}

func (r Queries) GetInstanceSetting(ctx context.Context, key string) (string, error) {
	return db.Once(ctx, "GetInstanceSetting", key, func() (string, error) { return r.Queries.GetInstanceSetting(ctx, key) })
}

func (r Queries) GetSessionUser(ctx context.Context, arg store.GetSessionUserParams) (store.User, error) {
	return db.Once(ctx, "GetSessionUser", arg, func() (store.User, error) { return r.Queries.GetSessionUser(ctx, arg) })
}

func (r Queries) GetSessionSSOScope(ctx context.Context, tokenHash []byte) (store.GetSessionSSOScopeRow, error) {
	return db.Once(ctx, "GetSessionSSOScope", tokenHash, func() (store.GetSessionSSOScopeRow, error) { return r.Queries.GetSessionSSOScope(ctx, tokenHash) })
}

func (r Queries) StrongAuthBlocked(ctx context.Context, arg store.StrongAuthBlockedParams) (bool, error) {
	return db.Once(ctx, "StrongAuthBlocked", arg, func() (bool, error) { return r.Queries.StrongAuthBlocked(ctx, arg) })
}

func (r Queries) SSOBlocked(ctx context.Context, arg store.SSOBlockedParams) (bool, error) {
	return db.Once(ctx, "SSOBlocked", arg, func() (bool, error) { return r.Queries.SSOBlocked(ctx, arg) })
}

func (r Queries) SessionTooOld(ctx context.Context, arg store.SessionTooOldParams) (bool, error) {
	return db.Once(ctx, "SessionTooOld", arg, func() (bool, error) { return r.Queries.SessionTooOld(ctx, arg) })
}

func (r Queries) HasSSOSession(ctx context.Context, arg store.HasSSOSessionParams) (bool, error) {
	return db.Once(ctx, "HasSSOSession", arg, func() (bool, error) { return r.Queries.HasSSOSession(ctx, arg) })
}

func (r Queries) SessionProvedWithin(ctx context.Context, arg store.SessionProvedWithinParams) (bool, error) {
	return db.Once(ctx, "SessionProvedWithin", arg, func() (bool, error) { return r.Queries.SessionProvedWithin(ctx, arg) })
}

func (r Queries) SSOTokenShut(ctx context.Context, arg store.SSOTokenShutParams) (bool, error) {
	return db.Once(ctx, "SSOTokenShut", arg, func() (bool, error) { return r.Queries.SSOTokenShut(ctx, arg) })
}

func (r Queries) TokenOrgCut(ctx context.Context, arg store.TokenOrgCutParams) (bool, error) {
	return db.Once(ctx, "TokenOrgCut", arg, func() (bool, error) { return r.Queries.TokenOrgCut(ctx, arg) })
}

func (r Queries) RolesOfUserOnProject(ctx context.Context, arg store.RolesOfUserOnProjectParams) ([]string, error) {
	return db.OnceList(ctx, "RolesOfUserOnProject", arg, func() ([]string, error) { return r.Queries.RolesOfUserOnProject(ctx, arg) })
}

func (r Queries) CustomPermissionsOfUserOnProject(ctx context.Context, arg store.CustomPermissionsOfUserOnProjectParams) ([]string, error) {
	return db.OnceList(ctx, "CustomPermissionsOfUserOnProject", arg, func() ([]string, error) { return r.Queries.CustomPermissionsOfUserOnProject(ctx, arg) })
}

func (r Queries) GetOrgMemberRole(ctx context.Context, arg store.GetOrgMemberRoleParams) (string, error) {
	return db.Once(ctx, "GetOrgMemberRole", arg, func() (string, error) { return r.Queries.GetOrgMemberRole(ctx, arg) })
}

func (r Queries) GetOrgMemberPrivileges(ctx context.Context, org uuid.UUID) (store.OrgMemberPrivilege, error) {
	return db.Once(ctx, "GetOrgMemberPrivileges", org, func() (store.OrgMemberPrivilege, error) { return r.Queries.GetOrgMemberPrivileges(ctx, org) })
}

func (r Queries) GetOrgBlockOf(ctx context.Context, arg store.GetOrgBlockOfParams) (store.GetOrgBlockOfRow, error) {
	return db.Once(ctx, "GetOrgBlockOf", arg, func() (store.GetOrgBlockOfRow, error) { return r.Queries.GetOrgBlockOf(ctx, arg) })
}

func (r Queries) GetOrgAgentCeiling(ctx context.Context, orgID uuid.UUID) (string, error) {
	return db.Once(ctx, "GetOrgAgentCeiling", orgID, func() (string, error) { return r.Queries.GetOrgAgentCeiling(ctx, orgID) })
}

func (r Queries) ListMemberDuties(ctx context.Context, arg store.ListMemberDutiesParams) ([]string, error) {
	return db.OnceList(ctx, "ListMemberDuties", arg, func() ([]string, error) { return r.Queries.ListMemberDuties(ctx, arg) })
}

func (r Queries) GetOrgNetworksFor(ctx context.Context, arg store.GetOrgNetworksForParams) (store.GetOrgNetworksForRow, error) {
	return db.Once(ctx, "GetOrgNetworksFor", arg, func() (store.GetOrgNetworksForRow, error) { return r.Queries.GetOrgNetworksFor(ctx, arg) })
}

func (r Queries) GetOrg(ctx context.Context, id uuid.UUID) (store.Organization, error) {
	return db.Once(ctx, "GetOrg", id, func() (store.Organization, error) { return r.Queries.GetOrg(ctx, id) })
}

func (r Queries) GetOrgBySlug(ctx context.Context, slug string) (store.Organization, error) {
	return db.Once(ctx, "GetOrgBySlug", slug, func() (store.Organization, error) { return r.Queries.GetOrgBySlug(ctx, slug) })
}

func (r Queries) GetProject(ctx context.Context, arg store.GetProjectParams) (store.Project, error) {
	return db.Once(ctx, "GetProject", arg, func() (store.Project, error) { return r.Queries.GetProject(ctx, arg) })
}

func (r Queries) GetProjectByID(ctx context.Context, id uuid.UUID) (store.Project, error) {
	return db.Once(ctx, "GetProjectByID", id, func() (store.Project, error) { return r.Queries.GetProjectByID(ctx, id) })
}

func (r Queries) IsClosePending(ctx context.Context, jigdProject string) (bool, error) {
	return db.Once(ctx, "IsClosePending", jigdProject, func() (bool, error) { return r.Queries.IsClosePending(ctx, jigdProject) })
}

func (r Queries) GetUser(ctx context.Context, id uuid.UUID) (store.User, error) {
	return db.Once(ctx, "GetUser", id, func() (store.User, error) { return r.Queries.GetUser(ctx, id) })
}

func (r Queries) GetUserByHandle(ctx context.Context, handle string) (store.User, error) {
	return db.Once(ctx, "GetUserByHandle", handle, func() (store.User, error) { return r.Queries.GetUserByHandle(ctx, handle) })
}

func (r Queries) ListTokenDayRules(ctx context.Context, arg store.ListTokenDayRulesParams) ([]store.ListTokenDayRulesRow, error) {
	return db.OnceList(ctx, "ListTokenDayRules", arg, func() ([]store.ListTokenDayRulesRow, error) { return r.Queries.ListTokenDayRules(ctx, arg) })
}

func (r Queries) ListProjectsVisibleTo(ctx context.Context, userID uuid.UUID) ([]store.Project, error) {
	return db.OnceList(ctx, "ListProjectsVisibleTo", userID, func() ([]store.Project, error) { return r.Queries.ListProjectsVisibleTo(ctx, userID) })
}

func (r Queries) CountIssues(ctx context.Context, projectID uuid.UUID) ([]store.CountIssuesRow, error) {
	return db.OnceList(ctx, "CountIssues", projectID, func() ([]store.CountIssuesRow, error) { return r.Queries.CountIssues(ctx, projectID) })
}

// El tablero pregunta una vez por columna con el mismo texto.
func (r Queries) IssuesMatchingText(ctx context.Context, arg store.IssuesMatchingTextParams) ([]uuid.UUID, error) {
	return db.OnceList(ctx, "IssuesMatchingText", arg, func() ([]uuid.UUID, error) { return r.Queries.IssuesMatchingText(ctx, arg) })
}

func (r Queries) CountProposals(ctx context.Context, projectID uuid.UUID) ([]store.CountProposalsRow, error) {
	return db.OnceList(ctx, "CountProposals", projectID, func() ([]store.CountProposalsRow, error) { return r.Queries.CountProposals(ctx, projectID) })
}

func (r Queries) CountOpenModerationOfProject(ctx context.Context, projectID *uuid.UUID) (int64, error) {
	return db.Once(ctx, "CountOpenModerationOfProject", projectID, func() (int64, error) { return r.Queries.CountOpenModerationOfProject(ctx, projectID) })
}

func (r Queries) IsBlockedInProject(ctx context.Context, arg store.IsBlockedInProjectParams) (bool, error) {
	return db.Once(ctx, "IsBlockedInProject", arg, func() (bool, error) { return r.Queries.IsBlockedInProject(ctx, arg) })
}

func (r Queries) ListPendingLoginAlerts(ctx context.Context, arg store.ListPendingLoginAlertsParams) ([]store.ListPendingLoginAlertsRow, error) {
	return db.OnceList(ctx, "ListPendingLoginAlerts", arg, func() ([]store.ListPendingLoginAlertsRow, error) { return r.Queries.ListPendingLoginAlerts(ctx, arg) })
}

// ListAgentsOfUser: en Inicio la piden los primeros pasos y «lo que espera».
func (r Queries) ListAgentsOfUser(ctx context.Context, responsible *uuid.UUID) ([]store.User, error) {
	return db.OnceList(ctx, "ListAgentsOfUser", responsible, func() ([]store.User, error) { return r.Queries.ListAgentsOfUser(ctx, responsible) })
}

func (r Queries) ReportSeen(ctx context.Context, userID uuid.UUID) ([]byte, error) {
	return db.OnceList(ctx, "ReportSeen", userID, func() ([]byte, error) { return r.Queries.ReportSeen(ctx, userID) })
}

func (r Queries) GetOrgAnnouncementForMember(ctx context.Context, arg store.GetOrgAnnouncementForMemberParams) (store.GetOrgAnnouncementForMemberRow, error) {
	return db.Once(ctx, "GetOrgAnnouncementForMember", arg, func() (store.GetOrgAnnouncementForMemberRow, error) {
		return r.Queries.GetOrgAnnouncementForMember(ctx, arg)
	})
}
