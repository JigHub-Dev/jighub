package authz

import (
	"context"
	"slices"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// Roles propios de una organización (docs/diseno/roles-propios.md): un rol de base más permisos sueltos de proyecto. Se suman
// en un solo sitio, cuando el rol no alcanza (decide). El rol efectivo (ProjectRole) no cambia: quien compara rangos ve la base.

// OrgRoles: definir, editar y borrar los roles propios. Reparte acceso, así que es de un dueño con sesión y no va en ningún token.
const OrgRoles Action = "org.roles.manage"

func init() { orgMin[OrgRoles] = orgMin[OrgMembersManage] }

// CustomGrantable es todo lo que un rol propio puede sumar a su base. Es una lista escrita a mano (y repetida en la
// restricción de org_custom_roles): una acción nueva no entra sola. project.settings y project.site no están a propósito:
// abren rutas pensadas para quien mantiene.
var CustomGrantable = []Action{ProjectWiki, ProjectLand, ProjectChecks, ProjectDeploy, PackagePublish, ProjectApprove}

// IsCustomGrantable dice si la acción puede ir en un rol propio. Nunca lo del dueño ni lo que es solo de personas.
func IsCustomGrantable(a Action) bool {
	rule, ok := projectMin[a]
	return ok && slices.Contains(CustomGrantable, a) && !rule.humanOnly && !rule.orgOwner && rule.role != RoleOwner && !IsPersonalOnly(a)
}

// AddsTo dice si la acción le suma algo a un rol de base: que pueda ir en un rol propio y la base no la tenga ya.
func AddsTo(base Role, a Action) bool {
	return base.Valid() && base != RoleOwner && IsCustomGrantable(a) && !base.AtLeast(projectMin[a].role)
}

// Holds dice si la cuenta tiene act en el proyecto, por su rol o por un rol propio. No mira el token ni lo que la
// organización exige al usarlo: es la medida de «nadie da más de lo que tiene».
func (a *Authorizer) Holds(ctx context.Context, actor Actor, act Action, res Resource) (bool, error) {
	rule, ok := projectMin[act]
	if !ok {
		return false, nil
	}
	role, err := a.ProjectRole(ctx, actor, res)
	if err != nil || role == RoleNone {
		return false, err
	}
	if role.AtLeast(rule.role) {
		return true, nil
	}
	return a.fromCustomRole(ctx, actor, act, res)
}

// CoversCustom dice si actor tiene en el proyecto cada permiso que grantee recibe allí de roles propios.
func (a *Authorizer) CoversCustom(ctx context.Context, actor Actor, grantee uuid.UUID, res Resource) (bool, error) {
	perms, err := a.q.CustomPermissionsOfUserOnProject(ctx, store.CustomPermissionsOfUserOnProjectParams{Project: res.ProjectID, Member: grantee})
	if err != nil {
		return false, err
	}
	for _, p := range perms {
		if ok, err := a.Holds(ctx, actor, Action(p), res); err != nil || !ok {
			return false, err
		}
	}
	return true, nil
}

// fromCustomRole dice si un rol propio le da act a la cuenta. Al agente de una persona solo si ella también la tiene.
func (a *Authorizer) fromCustomRole(ctx context.Context, actor Actor, act Action, res Resource) (bool, error) {
	if actor.IsAnonymous() || !IsCustomGrantable(act) {
		return false, nil
	}
	s, err := a.standing(ctx, actor)
	if err != nil || !s.ok {
		return false, err
	}
	// Solo si le llega por un rol propio suyo: lo que el agente tenga por rango ya lo decidió el rol efectivo.
	mine, err := a.ownCustom(ctx, actor, act, res)
	if err != nil || !mine || s.sponsor == nil {
		return mine, err
	}
	role, err := a.ownProjectRole(ctx, *s.sponsor, res)
	if err != nil || role == RoleNone {
		return false, err
	}
	if role.AtLeast(projectMin[act].role) {
		return true, nil
	}
	return a.ownCustom(ctx, *s.sponsor, act, res)
}

// ownCustom es lo que la cuenta tiene por sus propios accesos con rol propio, con el mismo recorte que ownProjectRole: a quien
// allí cuenta como nadie (otra red, sin SSO, token recortado) su fila no le da nada, tampoco donde un anónimo puede leer.
func (a *Authorizer) ownCustom(ctx context.Context, actor Actor, act Action, res Resource) (bool, error) {
	role, err := a.ownProjectRole(ctx, actor, res)
	if err != nil || role == RoleNone {
		return false, err
	}
	org, err := a.resourceOrg(ctx, res)
	if err != nil {
		return false, err
	}
	seen, _, err := a.fromNetwork(ctx, seenFrom(ctx, actor, org), org)
	if err == nil {
		seen, _, err = a.fromCredential(ctx, seen, org)
	}
	if err != nil || seen.IsAnonymous() {
		return false, err
	}
	perms, err := a.q.CustomPermissionsOfUserOnProject(ctx, store.CustomPermissionsOfUserOnProjectParams{Project: res.ProjectID, Member: seen.ID})
	if err != nil {
		return false, err
	}
	return slices.Contains(perms, string(act)), nil
}
