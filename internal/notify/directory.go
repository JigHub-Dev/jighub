package notify

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/autoria"
	"jighub/internal/store"
)

func isNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

// OrgDirectory es la Directory por defecto: las personas son los miembros de la organización del proyecto, aprueban los
// dueños (humanos autenticados, la política por defecto de las zonas) y responde por un agente la cuenta vinculada al `human`
// de su land o al nombre del agente (internal/autoria; el nombre nunca se compara con los de las cuentas).
type OrgDirectory struct{ Q store.Querier }

func (d OrgDirectory) members(ctx context.Context, p store.Project) ([]store.ListOrgMemberIDsRow, error) {
	return d.Q.ListOrgMemberIDs(ctx, p.OrgID)
}

// Members lista a todos los miembros de la organización.
func (d OrgDirectory) Members(ctx context.Context, p store.Project) ([]uuid.UUID, error) {
	rows, err := d.members(ctx, p)
	if err != nil {
		return nil, err
	}
	out := make([]uuid.UUID, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.UserID)
	}
	return out, nil
}

// Approvers son los dueños de la organización.
func (d OrgDirectory) Approvers(ctx context.Context, p store.Project) ([]uuid.UUID, error) {
	rows, err := d.members(ctx, p)
	if err != nil {
		return nil, err
	}
	var out []uuid.UUID
	for _, r := range rows {
		if r.Role == "owner" {
			out = append(out, r.UserID)
		}
	}
	return out, nil
}

// Responsible busca a la persona vinculada al `human` del land o al nombre del agente.
func (d OrgDirectory) Responsible(ctx context.Context, p store.Project, agent, human string) ([]uuid.UUID, error) {
	rows, err := d.members(ctx, p)
	if err != nil {
		return nil, err
	}
	member := map[uuid.UUID]bool{}
	for _, r := range rows {
		member[r.UserID] = true
	}
	var out []uuid.UUID
	for _, n := range [][2]string{{"", human}, {agent, ""}} {
		id, err := autoria.CuentaDeNombre(ctx, d.Q, p.OrgID, n[0], n[1])
		if err != nil {
			return nil, err
		}
		if id != nil && member[*id] {
			out = append(out, *id)
			break
		}
	}
	return out, nil
}

// AuthzDirectory usa los permisos reales de cuentas (`authz.Can`): ve el proyecto quien puede leerlo, aprueba quien puede
// `project.approve` y es una persona (las aprobaciones son de humanos autenticados salvo que el proyecto las abra a
// agentes, y nunca al autor), y responde por un agente su responsable (P13: `users.responsible_user_id`; si el
// responsable es una organización, quienes aprueban).
type AuthzDirectory struct {
	Q store.Querier
	A *authz.Authorizer
}

func (d AuthzDirectory) people(ctx context.Context, p store.Project, act authz.Action, humanOnly bool) ([]uuid.UUID, error) {
	rows, err := d.Q.ListOrgMemberIDs(ctx, p.OrgID)
	if err != nil {
		return nil, err
	}
	var out []uuid.UUID
	for _, r := range rows {
		u, err := d.Q.GetUser(ctx, r.UserID)
		if err != nil || u.DisabledAt.Valid {
			continue
		}
		actor := authz.ActorOf(u)
		if humanOnly && !actor.IsHuman() {
			continue
		}
		if d.A.Can(ctx, actor, act, authz.ProjectRes(p)) {
			out = append(out, u.ID)
		}
	}
	return out, nil
}

// Members son las personas que pueden leer el proyecto.
func (d AuthzDirectory) Members(ctx context.Context, p store.Project) ([]uuid.UUID, error) {
	return d.people(ctx, p, authz.ProjectRead, true)
}

// Approvers son las personas que pueden aprobar zonas protegidas.
func (d AuthzDirectory) Approvers(ctx context.Context, p store.Project) ([]uuid.UUID, error) {
	return d.people(ctx, p, authz.ProjectApprove, true)
}

// Responsible resuelve al responsable de la cuenta vinculada al agente o, si no, a la persona declarada (internal/autoria).
func (d AuthzDirectory) Responsible(ctx context.Context, p store.Project, agent, human string) ([]uuid.UUID, error) {
	id, err := autoria.CuentaDeNombre(ctx, d.Q, p.OrgID, agent, human)
	if err != nil || id == nil {
		return nil, err
	}
	u, err := d.Q.GetUser(ctx, *id)
	if err != nil {
		return nil, err
	}
	if u.Kind == "agent" {
		if u.ResponsibleUserID != nil {
			return []uuid.UUID{*u.ResponsibleUserID}, nil
		}
		return d.Approvers(ctx, p)
	}
	return []uuid.UUID{u.ID}, nil
}
