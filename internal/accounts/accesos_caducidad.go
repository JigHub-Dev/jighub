package accounts

// Accesos con fecha de caducidad (docs/diseno/accesos-con-caducidad.md). El acceso vencido deja de valer en el acto porque todo
// lo que resuelve permisos lee project_roles_live. Esto pone y quita la fecha, y retira lo vencido: si queda un rol anterior, la
// fila vuelve a él; si no, la borra y corta lo que se apoyaba en ella (cutRemoved), lo mismo que al quitar el acceso a mano.

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// AccessDateLayout es como llega y sale un día de caducidad en los formularios. El día cuenta entero: el acceso deja de valer
// al acabar, a las 24:00 UTC.
const AccessDateLayout = "2006-01-02"

const accessExpiredReason = "el acceso al proyecto caducó"

// ParseAccessDate lee el campo «caduca el» y devuelve el instante en que acaba ese día; vacío es sin fecha (nil).
func ParseAccessDate(v string) (*time.Time, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil, nil
	}
	t, err := time.Parse(AccessDateLayout, v)
	if err != nil {
		return nil, invalid("La fecha de caducidad no se entiende: usa el formato año-mes-día.")
	}
	t = t.AddDate(0, 0, 1)
	return &t, nil
}

// checkAccessDate dice si se puede poner esa fecha a un acceso con ese rol. nil siempre vale.
func (s *Service) checkAccessDate(until *time.Time, role authz.Role) error {
	switch {
	case until == nil:
		return nil
	case role == authz.RoleOwner:
		return invalid("El acceso de un dueño no caduca. Quita la fecha o elige otro rol.")
	case !until.After(s.now()):
		return invalid("La fecha de caducidad tiene que ser hoy o posterior.")
	}
	return nil
}

func accessDate(until *time.Time) pgtype.Timestamptz {
	if until == nil {
		return pgtype.Timestamptz{}
	}
	return ts(*until)
}

// withDate añade a un detalle de auditoría el instante en que caduca el acceso, si tiene.
func withDate(detail map[string]any, until *time.Time) map[string]any {
	if until != nil {
		detail["caduca"] = until.UTC().Format(time.RFC3339)
	}
	return detail
}

// SetProjectRoleExpiry pone (o con until nil quita) la fecha de un acceso directo de una cuenta. Solo quien puede dar ese rol.
// Un acceso ya vencido no se revive: no existe.
func (s *Service) SetProjectRoleExpiry(ctx context.Context, c Caller, p store.Project, roleID uuid.UUID, until *time.Time) error {
	denied := func(ctx context.Context) error {
		return s.denied(ctx, c, &p.OrgID, authz.ProjectAccess, "project", p.Slug)
	}
	var held store.ProjectRole
	var target store.User
	found := false
	err := s.txIn(ctx, &p.OrgID, func(ctx context.Context, q *store.Queries) error {
		r, err := q.GetLiveProjectRole(ctx, store.GetLiveProjectRoleParams{ID: roleID, Project: p.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil || r.UserID == nil {
			held.TeamID = r.TeamID
			return err
		}
		held.UserID, held.Role, found = r.UserID, r.Role, true
		target, err = q.GetUser(ctx, *r.UserID)
		return err
	})
	if err != nil {
		return err
	}
	if !found {
		if !s.az.Can(ctx, c.Actor, authz.ProjectAccess, authz.ProjectRes(p)) {
			return denied(ctx)
		}
		if held.TeamID != nil {
			return invalid("Los accesos de equipo no caducan: la fecha se pone al acceso de cada cuenta.")
		}
		return notFound("Ese acceso ya no existe.")
	}
	role := authz.Role(held.Role)
	if !s.az.CanGrant(ctx, c.Actor, p, target, role) {
		return denied(ctx)
	}
	if err := s.checkAccessDate(until, role); err != nil {
		return err
	}
	can := permit{
		actor: c.Actor.ID,
		may: func(ctx context.Context, az *authz.Authorizer) bool {
			return az.CanGrant(ctx, c.Actor, p, target, role)
		},
		deny: denied,
	}
	var runners []uuid.UUID
	err = s.locked(ctx, p.OrgID, can, nil, func(ctx context.Context, q *store.Queries) (err error) {
		if runners, err = retireExpired(ctx, q, p, target); err != nil {
			return err
		}
		cur, err := q.GetLiveProjectRole(ctx, store.GetLiveProjectRoleParams{ID: roleID, Project: p.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return notFound("Ese acceso ya no existe.")
		}
		if err != nil {
			return err
		}
		if cur.Role != held.Role {
			return conflict("El rol cambió mientras tanto. Recarga la página y vuelve a intentarlo.")
		}
		by := c.Actor.ID
		was, err := q.GetProjectRoleChain(ctx, store.GetProjectRoleChainParams{Project: p.ID, Member: target.ID})
		if err != nil {
			return err
		}
		if err := giveRole(ctx, q, s.now(), p, target.ID, &by, &by, redated(until)); err != nil {
			return err
		}
		detail := map[string]any{"usuario": target.Handle, "rol": role}
		// Alargar la fecha contesta la petición de renovarlo.
		if was.ExpiresAt.Valid && (until == nil || until.After(was.ExpiresAt.Time)) {
			if asked, err := q.AcceptRenewalRequest(ctx, store.AcceptRenewalRequestParams{DecidedBy: &by, ProjectID: p.ID, UserID: target.ID, Role: string(role)}); err != nil {
				return err
			} else if asked > 0 {
				detail["por_peticion"] = true
			}
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: audit.ProjectRoleExpiry, ResourceKind: "project", ResourceID: p.Slug, IP: c.IP,
			Detail: withDate(detail, until)}.By(c.Actor))
	})
	if err == nil {
		s.NotifyRevokedRunners(ctx, runners, accessExpiredReason)
	}
	return err
}

// RetireExpiredAccess retira hasta limit accesos vencidos, de cualquier organización, y dice cuántos. Ya no valían; esto borra
// la fila y corta lo que se apoyaba en ella. El fallo de uno no deja los demás.
func (s *Service) RetireExpiredAccess(ctx context.Context, limit int32) (int, error) {
	rows, err := s.q.ListExpiredProjectRoles(rls.Maintenance(ctx, "retirar los accesos vencidos de todas las organizaciones"), limit)
	if err != nil {
		return 0, err
	}
	n := 0
	var failed []error
	for _, r := range rows {
		if err := ctx.Err(); err != nil {
			return n, err
		}
		if r.UserID == nil {
			continue
		}
		var runners []uuid.UUID
		err := s.txIn(ctx, &r.OrgID, func(ctx context.Context, q *store.Queries) error {
			p, err := q.GetProjectByID(ctx, r.ProjectID)
			if errors.Is(err, pgx.ErrNoRows) || err == nil && p.OrgID != r.OrgID {
				return nil // borrado o traspasado mientras tanto: la siguiente vuelta lo ve donde esté
			}
			if err != nil {
				return err
			}
			u, err := q.GetUser(ctx, *r.UserID)
			if err != nil {
				return err
			}
			if err := LockAccess(ctx, q, []uuid.UUID{p.OrgID}, nil, receivers(u)...); err != nil {
				return err
			}
			if runners, err = retireExpired(ctx, q, p, u); err != nil {
				return err
			}
			// Solo aquí: al volver a dar acceso (los otros caminos de retireExpired) no se expulsa a nadie.
			_, err = annulProjectLinks(ctx, q, p, u)
			return err
		})
		if err != nil {
			failed = append(failed, err)
			continue
		}
		n++
		s.NotifyRevokedRunners(ctx, runners, accessExpiredReason)
	}
	return n, errors.Join(failed...)
}

// retireExpired retira, en la transacción de q (que tiene el cerrojo de acceso), el acceso vencido de u en p, si lo tiene. Si
// queda un rol anterior, la fila vuelve a él y no se corta nada: es un cambio de rol, como el que se hace en los ajustes, y lo que
// cada cosa permite se vuelve a mirar al usarla. Si no queda, borra la fila y corta lo que se apoyaba en ella (cutRemoved).
// Se llama también antes de volver a dar acceso, para que dar otra vez no resucite lo vencido. Devuelve los runners revocados.
func retireExpired(ctx context.Context, q *store.Queries, p store.Project, u store.User) ([]uuid.UUID, error) {
	back, err := q.PromoteProjectRole(ctx, store.PromoteProjectRoleParams{Project: p.ID, Member: u.ID})
	if err == nil {
		return nil, audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: audit.ProjectRoleExpired, ResourceKind: "project", ResourceID: p.Slug,
			Detail: map[string]any{"usuario": u.Handle, "vuelve_a": back}})
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	n, err := q.DeleteExpiredProjectRole(ctx, store.DeleteExpiredProjectRoleParams{Project: p.ID, Member: u.ID})
	if err != nil || n == 0 {
		return nil, err
	}
	cut, err := cutRemoved(ctx, q, p, u, nil, false, accessExpiredReason)
	if err != nil {
		return nil, err
	}
	return cut.Runners, audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: audit.ProjectRoleExpired, ResourceKind: "project", ResourceID: p.Slug,
		Detail: cut.detail(map[string]any{"usuario": u.Handle})})
}

// cutRemoved corta lo que se apoyaba en el acceso directo de u a p, ya borrado en la transacción de q: caducado o quitado a mano.
// A quien no le queda nada en la organización ni es miembro se le corta como al quitarle «todo el acceso» (RevokeAccess) y se le
// avisa; si conserva algo, solo lo de este proyecto, y solo si ya no llega a él por otro lado. by es quien lo quitó (nil: nadie)
// y self, que se fue por su cuenta. Los runners revocados hay que avisarlos después (NotifyRevokedRunners).
func cutRemoved(ctx context.Context, q *store.Queries, p store.Project, u store.User, by *uuid.UUID, self bool, reason string) (CutDone, error) {
	member := true
	if _, err := q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: p.OrgID, UserID: u.ID}); errors.Is(err, pgx.ErrNoRows) {
		member = false
	} else if err != nil {
		return CutDone{}, err
	}
	left, err := q.CountDirectRolesInOrg(ctx, store.CountDirectRolesInOrgParams{OrgID: p.OrgID, UserID: u.ID})
	if err != nil {
		return CutDone{}, err
	}
	if !member && left == 0 {
		cut, err := RevokeAccess(ctx, q, Cut{User: u.ID, By: by, Org: &p.OrgID, Reason: reason})
		if err != nil {
			return cut, err
		}
		org, err := q.GetOrg(ctx, p.OrgID)
		if err != nil {
			return cut, err
		}
		return cut, noticeCut(ctx, q, org, u.Handle, self, false, cut)
	}
	reaches, err := reachesProject(ctx, q, p, u)
	if err != nil || reaches || u.IsInstanceAdmin {
		return CutDone{}, err
	}
	return cutProject(ctx, q, p, u, reason)
}

// reachesProject dice si a u le queda un rol en p: suyo, de un equipo o el base de la organización. Mira lo que está guardado y
// no authz.Can: lo que exija la organización para entrar (2FA, SSO, redes) no hace que se le corte lo que todavía es suyo.
func reachesProject(ctx context.Context, q *store.Queries, p store.Project, u store.User) (bool, error) {
	roles, err := q.RolesOfUserOnProject(ctx, store.RolesOfUserOnProjectParams{ProjectID: p.ID, UserID: &u.ID})
	if err != nil || len(roles) > 0 {
		return len(roles) > 0, err
	}
	role, err := q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: p.OrgID, UserID: u.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil && (authz.Role(role) == authz.RoleOwner || p.Visibility != authz.VisPrivate), err
}

// cutProject corta lo que u, y los agentes de los que responde, tenían apoyado en su acceso a p: sus accesos directos al
// proyecto, el proyecto en el alcance de sus tokens, códigos y autorizaciones (se revoca lo que se quedaría sin alcance), sus
// runners asignados a él y sus políticas de CI.
func cutProject(ctx context.Context, q *store.Queries, p store.Project, u store.User, reason string) (CutDone, error) {
	d := CutDone{scoped: true}
	ids, err := q.CortarCuentas(ctx, u.ID)
	if err != nil {
		return d, err
	}
	if d.ProjectRoles, err = q.DeleteDirectProjectRoles(ctx, store.DeleteDirectProjectRolesParams{Project: p.ID, Member: u.ID}); err != nil {
		return d, err
	}
	toks, err := q.CortarTokensEnProyecto(ctx, store.CortarTokensEnProyectoParams{Project: p.ID, Ids: ids})
	if err != nil {
		return d, err
	}
	d.Tokens = int64(len(toks))
	if err := q.CortarCodigosEnProyecto(ctx, store.CortarCodigosEnProyectoParams{Project: p.ID, Ids: ids}); err != nil {
		return d, err
	}
	cut, err := q.CortarAutorizacionesEnProyecto(ctx, store.CortarAutorizacionesEnProyectoParams{Project: p.ID, Ids: ids, Reason: reason})
	if err != nil {
		return d, err
	}
	var revoked []uuid.UUID
	for _, g := range cut {
		if g.Revocada {
			revoked = append(revoked, g.ID)
		}
	}
	d.Grants = int64(len(cut))
	if len(revoked) > 0 {
		if err := q.CortarTokensDeAutorizaciones(ctx, revoked); err != nil {
			return d, err
		}
	}
	if _, err := q.CortarRunnersDeProyecto(ctx, store.CortarRunnersDeProyectoParams{Project: p.ID, Member: u.ID}); err != nil {
		return d, err
	}
	d.CIPolicies, err = q.CortarPoliticasCIEnProyecto(ctx, store.CortarPoliticasCIEnProyectoParams{Project: p.ID, Member: u.ID, Ids: ids})
	return d, err
}
