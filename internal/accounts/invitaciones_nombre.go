package accounts

// En la nube, entrar en una organización ajena exige aceptar: sumar por nombre, dar un rol de proyecto a quien no es de ella o
// enlazar por SCIM una cuenta que el directorio no creó dejan una invitación (org_member_invites) y nada más. Hasta que se
// acepta no hay fila en org_members ni en project_roles. En la instalación de una empresa (EnterpriseAdminOnly apagado) se
// suma directamente. docs/CUENTAS-Y-PERMISOS.md, «Sumar a alguien por su nombre».

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/miembros"
	"jighub/internal/quota"
	"jighub/internal/store"
)

// Los frenos para que invitar no sirva de correo basura.
const (
	MaxPendingInvites   = 50                  // pendientes por organización
	MaxInvitesPerDay    = 20                  // por persona que invita, en todas sus organizaciones
	InviteRejectedPause = 30 * 24 * time.Hour // tras un rechazo, la organización no repite
)

// directoryTTL: las invitaciones del directorio no vencen. El proveedor no vuelve a mandar a quien no cambió, así que vencida
// se quedaría fuera para siempre; las quita la baja.
const directoryTTL = 100 * 365 * 24 * time.Hour

// InviteGone es la respuesta a contestar o retirar una invitación que no está, exista o no lo que nombra la petición.
const InviteGone = "Esa invitación ya no está pendiente."

// mustAccept dice si meter a u en la organización tiene que aceptarlo alguien. Un agente lo acepta quien responde por él, salvo
// que sea quien lo pide, alguien que ya es de la organización o la propia organización.
func (s *Service) mustAccept(ctx context.Context, q *store.Queries, c Caller, org uuid.UUID, u store.User) (bool, error) {
	if !s.EnterpriseAdminOnly || u.ID == c.Actor.ID {
		return false, nil
	}
	if u.Kind != "agent" {
		return true, nil
	}
	if u.ResponsibleOrgID != nil {
		if *u.ResponsibleOrgID == org {
			return false, nil
		}
		return false, invalid("@%s responde ante otra organización: no se puede sumar a esta.", u.Handle)
	}
	if u.ResponsibleUserID == nil || *u.ResponsibleUserID == c.Actor.ID {
		return false, nil
	}
	_, err := q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org, UserID: *u.ResponsibleUserID})
	if errors.Is(err, pgx.ErrNoRows) {
		return true, nil
	}
	return false, err
}

// mustAcceptProject es mustAccept para un rol de proyecto: quien ya es de la organización o ya colabora en él no acepta nada.
func (s *Service) mustAcceptProject(ctx context.Context, q *store.Queries, c Caller, p store.Project, u store.User) (bool, error) {
	if !s.EnterpriseAdminOnly || u.ID == c.Actor.ID {
		return false, nil
	}
	if _, err := q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: p.OrgID, UserID: u.ID}); !errors.Is(err, pgx.ErrNoRows) {
		return false, err
	}
	if n, err := q.CountDirectProjectRoles(ctx, store.CountDirectProjectRolesParams{Project: p.ID, Member: u.ID}); err != nil || n > 0 {
		return false, err
	}
	// Quien pidió el acceso ya dijo que lo quiere.
	if _, err := q.GetPendingAccessRequest(ctx, store.GetPendingAccessRequestParams{ProjectID: p.ID, UserID: u.ID}); !errors.Is(err, pgx.ErrNoRows) {
		return false, err
	}
	return s.mustAccept(ctx, q, c, p.OrgID, u)
}

// spendInvite gasta una del cupo diario de quien invita, o dice que ya no queda. Va en la transacción de la invitación.
func (s *Service) spendInvite(ctx context.Context, q *store.Queries, by uuid.UUID) error {
	if err := q.LockInviter(ctx, by); err != nil {
		return err
	}
	now := s.now()
	sent, err := q.ListInviteSentTimes(ctx, store.ListInviteSentTimesParams{UserID: by, Since: ts(now.Add(-dailyWindow))})
	if err != nil {
		return err
	}
	if len(sent) >= MaxInvitesPerDay {
		// Vuelve a caber cuando salgan de la ventana las que sobran.
		retry := sent[len(sent)-MaxInvitesPerDay].Time.Add(dailyWindow)
		in, at := waitFor(retry, now)
		return &Error{Kind: KindRate, Retry: retry.Sub(now), Msg: fmt.Sprintf("Llegaste al máximo de %d invitaciones en 24 horas, sumando todas tus organizaciones. "+
			"Puedes volver a invitar dentro de %s (a las %s UTC).", MaxInvitesPerDay, in, at)}
	}
	return q.RecordInviteSent(ctx, store.RecordInviteSentParams{UserID: by, SentAt: ts(s.now())})
}

type newInvite struct {
	org     uuid.UUID
	project *uuid.UUID
	user    store.User
	role    authz.Role
	by      *uuid.UUID
	// directory: la pide el directorio de la organización (SCIM); repetirla no es un error.
	directory bool
	unlimited bool // la manda la administración de la instalación: sin cupo diario
	// until es cuándo caducará el acceso al proyecto que se da al aceptar (nil: sin fecha).
	until *time.Time
}

// invite deja la invitación pendiente. created es falso si el directorio ya la había pedido. Quien llama ya autorizó.
func (s *Service) invite(ctx context.Context, q *store.Queries, in newInvite) (inv store.OrgMemberInvite, created bool, err error) {
	// El cerrojo de la organización: dos a la vez no pasan el tope, y la baja SCIM se ve entera o no ha empezado.
	if _, err = q.LockOrgForQuota(ctx, in.org); err != nil {
		return inv, false, err
	}
	if err = q.RevokeExpiredMemberInvites(ctx, store.RevokeExpiredMemberInvitesParams{OrgID: in.org, UserID: in.user.ID}); err != nil {
		return inv, false, err
	}
	inv, err = q.GetPendingMemberInvite(ctx, store.GetPendingMemberInviteParams{OrgID: in.org, UserID: in.user.ID, ProjectID: in.project})
	switch {
	case err == nil:
		if !in.directory {
			return inv, false, conflict("@%s ya tiene una invitación pendiente: retírala para mandar otra.", in.user.Handle)
		}
		return inv, false, q.AdoptInviteForDirectory(ctx, store.AdoptInviteForDirectoryParams{ID: inv.ID, Role: string(in.role), InvitedBy: in.by, ExpiresAt: ts(s.now().Add(directoryTTL))})
	case !errors.Is(err, pgx.ErrNoRows):
		return inv, false, err
	}
	ttl := directoryTTL
	if !in.directory {
		ttl = invitationTTL
		if off, err := scimOff(ctx, q, in.org, in.user); err != nil {
			return inv, false, err
		} else if off {
			return inv, false, forbidden("El proveedor de identidad de la organización dio de baja a @" + in.user.Handle + ": hay que reactivarla allí.")
		}
	}
	// Tras un rechazo hay una pausa, venga de donde venga. Al directorio no se le contesta con error: lo repetiría sin fin.
	if no, err := q.RecentlyRejectedMemberInvite(ctx, store.RecentlyRejectedMemberInviteParams{OrgID: in.org, UserID: in.user.ID, ProjectID: in.project,
		Since: ts(s.now().Add(-InviteRejectedPause))}); err != nil {
		return inv, false, err
	} else if no {
		if in.directory {
			return inv, false, nil
		}
		return inv, false, conflict("@%s rechazó una invitación hace poco: no se puede repetir todavía.", in.user.Handle)
	}
	if !in.directory {
		if n, err := q.CountPendingMemberInvites(ctx, in.org); err != nil {
			return inv, false, err
		} else if n >= MaxPendingInvites {
			return inv, false, conflict("Hay %d invitaciones pendientes: retira alguna antes de mandar más.", n)
		}
		if !in.unlimited && in.by != nil {
			if err := s.spendInvite(ctx, q, *in.by); err != nil {
				return inv, false, err
			}
		}
	}
	inv, err = q.CreateMemberInvite(ctx, store.CreateMemberInviteParams{OrgID: in.org, ProjectID: in.project, UserID: in.user.ID, Role: string(in.role),
		InvitedBy: in.by, FromDirectory: in.directory, ExpiresAt: ts(s.now().Add(ttl)), AccessExpiresAt: accessDate(in.until)})
	return inv, err == nil, err
}

// OfferBySSO es lo que deja en la nube una entrada por SSO de una cuenta que ya existía y no es miembro: la invitación
// pendiente que hubiera, o una nueva con el rol de la conexión que vence como las mandadas a mano (quien después se quita del
// proveedor sin SCIM no la conserva). Entrar no la acepta. Devuelve nil si la persona rechazó una hace poco o si la última la
// retiraron. La transacción tiene el cerrojo de la organización.
func OfferBySSO(ctx context.Context, q *store.Queries, org, user uuid.UUID, role string, by *uuid.UUID, now time.Time) (inv *store.OrgMemberInvite, created bool, err error) {
	if err := q.RevokeExpiredMemberInvites(ctx, store.RevokeExpiredMemberInvitesParams{OrgID: org, UserID: user}); err != nil {
		return nil, false, err
	}
	pending, err := q.GetPendingMemberInvite(ctx, store.GetPendingMemberInviteParams{OrgID: org, UserID: user})
	if err == nil {
		return &pending, false, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, false, err
	}
	no, err := q.RecentlyRejectedMemberInvite(ctx, store.RecentlyRejectedMemberInviteParams{OrgID: org, UserID: user, Since: ts(now.Add(-InviteRejectedPause))})
	if err != nil || no {
		return nil, false, err
	}
	if gone, err := q.LastOrgInviteWithdrawn(ctx, store.LastOrgInviteWithdrawnParams{OrgID: org, UserID: user}); err != nil || gone {
		return nil, false, err
	}
	made, err := q.CreateMemberInvite(ctx, store.CreateMemberInviteParams{OrgID: org, UserID: user, Role: role, InvitedBy: by, FromDirectory: true,
		BySso: true, ExpiresAt: ts(now.Add(invitationTTL))})
	if err != nil {
		return nil, false, err
	}
	return &made, true, nil
}

// scimOff dice si el proveedor dio de baja en la organización a u o, si es un agente, a la persona que responde por él.
func scimOff(ctx context.Context, q *store.Queries, org uuid.UUID, u store.User) (bool, error) {
	for _, id := range receivers(u) {
		if off, err := q.ScimDeactivatedForJoin(ctx, store.ScimDeactivatedForJoinParams{OrgID: org, UserID: id}); err != nil || off {
			return off, err
		}
	}
	return false, nil
}

// RevokeMemberInvite retira una invitación pendiente a la organización.
func (s *Service) RevokeMemberInvite(ctx context.Context, c Caller, org store.Organization, id uuid.UUID) error {
	act, res, kind, name := linkPerm(c, org, nil) // con un token, org.invites marcado
	if err := s.must(ctx, c, act, res, &org.ID, kind, name); err != nil {
		return err
	}
	return s.revokeInvite(ctx, c, org.ID, nil, id, act, res, kind, name)
}

// RevokeProjectInvite retira una invitación pendiente a un proyecto.
func (s *Service) RevokeProjectInvite(ctx context.Context, c Caller, p store.Project, id uuid.UUID) error {
	if err := s.must(ctx, c, authz.ProjectAccess, authz.ProjectRes(p), &p.OrgID, "project", p.Slug); err != nil {
		return err
	}
	return s.revokeInvite(ctx, c, p.OrgID, &p.ID, id, authz.ProjectAccess, authz.ProjectRes(p), "project", p.Slug)
}

// revokeInvite solo toca las del ámbito que se autorizó: project nulo son las de la organización. Va con el cerrojo de acceso,
// el mismo que aceptar y que dar o quitar acceso, y ya con él vuelve a mirar el permiso.
func (s *Service) revokeInvite(ctx context.Context, c Caller, org uuid.UUID, project *uuid.UUID, id uuid.UUID, act authz.Action, res authz.Resource, kind, name string) error {
	err := s.locked(ctx, org, s.allowed(c, act, res, org, kind, name), nil, func(ctx context.Context, q *store.Queries) error {
		inv, err := q.GetMemberInvite(ctx, store.GetMemberInviteParams{ID: id, OrgID: org})
		if errors.Is(err, pgx.ErrNoRows) || err == nil && !sameProject(inv.ProjectID, project) {
			return notFound(InviteGone)
		}
		if err != nil {
			return err
		}
		if n, err := q.WithdrawMemberInvite(ctx, id); err != nil {
			return err
		} else if n == 0 {
			return notFound(InviteGone)
		}
		if project == nil { // retirada, no la esperan los equipos en que la puso el proveedor
			if err := q.DeletePendingTeamsOfUser(ctx, store.DeletePendingTeamsOfUserParams{OrgID: org, UserID: inv.UserID}); err != nil {
				return err
			}
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org, Action: audit.InvitationRevoked, ResourceKind: "invitation", ResourceID: id.String(), IP: c.IP}.By(c.Actor))
	})
	if err == nil && s.OnInviteClosed != nil {
		s.OnInviteClosed(ctx, id)
	}
	return err
}

func sameProject(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// AnswerInvite acepta o rechaza una invitación. Solo la persona invitada (o quien responde por el agente invitado), con su sesión.
// Aceptar vuelve a comprobarlo todo: que el rol siga siendo el que la persona vio (seen), que quien invitó pueda todavía, la
// baja del directorio y las plazas del plan.
func (s *Service) AnswerInvite(ctx context.Context, c Caller, org store.Organization, id uuid.UUID, accept bool, seen authz.Role) (store.OrgMemberInvite, error) {
	var inv store.OrgMemberInvite
	var runners []uuid.UUID
	if !c.Actor.IsHuman() || c.Actor.Token != nil {
		return inv, s.denied(ctx, c, &org.ID, "org.invitation.accept", "invitation", id.String())
	}
	err := s.txIn(ctx, &org.ID, func(ctx context.Context, q *store.Queries) (err error) {
		// El cerrojo de acceso, antes de tocar nada: el de quien contesta y la cuenta invitada y después el de la organización.
		// Para saber cuál es la invitada se lee antes, y con el cerrojo tomado se vuelve a leer.
		first, err := q.GetMemberInvite(ctx, store.GetMemberInviteParams{ID: id, OrgID: org.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return notFound(InviteGone)
		}
		if err != nil {
			return err
		}
		if err := LockAccess(ctx, q, []uuid.UUID{org.ID}, nil, c.Actor.ID, first.UserID); err != nil {
			return err
		}
		if ok, err := Active(ctx, q, c.Actor.ID); err != nil {
			return err
		} else if !ok {
			return invalid("Esa cuenta está desactivada.")
		}
		inv, err = q.GetMemberInvite(ctx, store.GetMemberInviteParams{ID: id, OrgID: org.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return notFound(InviteGone)
		}
		if err != nil {
			return err
		}
		u, err := q.GetUser(ctx, inv.UserID)
		if err != nil {
			return err
		}
		if u.ID != c.Actor.ID && !(u.Kind == "agent" && u.ResponsibleUserID != nil && *u.ResponsibleUserID == c.Actor.ID) {
			return notFound(InviteGone) // la de otra persona: como si no existiera
		}
		if !inv.FromDirectory && inv.InvitedBy != nil {
			blocked, err := q.HasBlockedInviter(ctx, store.HasBlockedInviterParams{Blocker: c.Actor.ID, Inviter: *inv.InvitedBy})
			if err != nil {
				return err
			}
			if blocked {
				return notFound(InviteGone)
			}
		}
		detail := map[string]any{"usuario": u.Handle, "rol": inv.Role}
		if !accept {
			if _, err := q.CloseMemberInvite(ctx, store.CloseMemberInviteParams{ID: id, Outcome: "rejected"}); err != nil {
				return err
			}
			return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.InvitationRefused, ResourceKind: "invitation", ResourceID: id.String(), IP: c.IP,
				Detail: detail}.By(c.Actor))
		}
		if u.DisabledAt.Valid || u.DeletedAt.Valid {
			return invalid("Esa cuenta está desactivada.")
		}
		if inv.Role != string(seen) {
			return conflict("El rol que se ofrece cambió a %s. Revísalo y vuelve a aceptar.", authz.Role(inv.Role).Label())
		}
		if off, err := scimOff(ctx, q, org.ID, u); err != nil {
			return err
		} else if off {
			return forbidden("El proveedor de identidad de la organización dio de baja esta cuenta: la invitación no la devuelve. Tiene que reactivarla allí.")
		}
		var p store.Project
		if inv.ProjectID != nil {
			p, err = q.GetProjectByID(ctx, *inv.ProjectID)
			if errors.Is(err, pgx.ErrNoRows) || err == nil && p.OrgID != org.ID {
				return notFound(InviteGone)
			}
			if err != nil {
				return err
			}
		}
		if ok, err := s.stillMayInvite(ctx, q, inv, p); err != nil {
			return err
		} else if !ok && inv.BySso {
			return conflict("El inicio de sesión único de la organización ya no está activo: pide que te inviten.")
		} else if !ok {
			return conflict("Quien te invitó ya no puede hacerlo: pide que te inviten de nuevo.")
		}
		// Se cierra antes de sumar: al entrar, la base anula las pendientes a la organización.
		if n, err := q.CloseMemberInvite(ctx, store.CloseMemberInviteParams{ID: id, Outcome: "accepted"}); err != nil {
			return err
		} else if n == 0 {
			return notFound(InviteGone)
		}
		detail["aceptado"] = true
		if err := RefuseVetoed(ctx, q, org.ID, u.ID); err != nil {
			return err
		}
		if inv.ProjectID != nil {
			detail["proyecto"] = p.Slug
			if runners, err = retireExpired(ctx, q, p, u); err != nil {
				return err
			}
			offered := grant{role: authz.Role(inv.Role), until: inv.AccessExpiresAt.Time}
			var setBy *uuid.UUID
			if inv.AccessExpiresAt.Valid {
				setBy = inv.InvitedBy
				withDate(detail, &offered.until)
			}
			if err := giveRole(ctx, q, s.now(), p, u.ID, inv.InvitedBy, setBy, accepted(offered)); err != nil {
				return err
			}
		} else {
			if _, err := q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: u.ID}); err == nil {
				return conflict("Ya eres de %s.", org.Name)
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			res := quota.Members
			if u.Kind == "agent" {
				res = quota.Agents
			}
			if err := s.Quota.Check(ctx, q, org.ID, res, 1); err != nil {
				return AsQuotaError(err)
			}
			if err := miembros.Poner(ctx, q, store.UpsertOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: inv.Role}); err != nil {
				return err
			}
			if err := s.restoreOnAccept(ctx, q, c.IP, org, u, inv.InvitedBy); err != nil {
				return err
			}
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.InvitationUsed, ResourceKind: "invitation", ResourceID: id.String(), IP: c.IP,
			Detail: detail}.By(c.Actor))
	})
	QuotaRejected(ctx, s.q, err, audit.Event{OrgID: &org.ID, IP: c.IP}.By(c.Actor))
	if err == nil {
		s.NotifyRevokedRunners(ctx, runners, accessExpiredReason)
	}
	return inv, err
}

// stillMayInvite dice si quien invitó podría volver a hacerlo: si le quitaron el cargo, su invitación no vale. p es el proyecto
// de la invitación, si la tiene.
func (s *Service) stillMayInvite(ctx context.Context, q *store.Queries, inv store.OrgMemberInvite, p store.Project) (bool, error) {
	if inv.BySso { // la dejó una entrada por SSO: apagada la conexión, ya no vale
		return q.OrgHasAdminSSO(ctx, inv.OrgID)
	}
	if inv.FromDirectory {
		// En la nube el directorio es solo de la administración. Vale quien la dejó si aún administra, y si no, el proveedor que
		// la organización tenga hoy puesto por quien sí: el directorio no vuelve a mandar a quien no cambió, así que cambiar de
		// administrador la dejaría fuera para siempre.
		if ok, err := ByAdmin(ctx, q, inv.InvitedBy); ok || err != nil {
			return ok, err
		}
		return q.OrgHasAdminDirectory(ctx, inv.OrgID)
	}
	if inv.InvitedBy == nil {
		return false, nil
	}
	if inv.ProjectID == nil {
		return canStillName(ctx, q, inv.OrgID, inv.InvitedBy) // dueña o administración: quien gestiona miembros
	}
	u, err := q.GetUser(ctx, *inv.InvitedBy)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && u.DisabledAt.Valid {
		return false, nil
	}
	if err != nil || u.IsInstanceAdmin {
		return err == nil, err
	}
	role, err := s.az.ProjectRole(ctx, authz.ActorOf(u), authz.ProjectRes(p))
	if err != nil || !role.AtLeast(authz.RoleOwner) {
		return false, err
	}
	// «Solo los dueños invitan a gente de fuera» (privilegios.go): una invitación de antes tampoco vale.
	invited, err := q.GetUser(ctx, inv.UserID)
	if err != nil {
		return false, err
	}
	blocked, err := outsideBlocked(ctx, q, authz.ActorOf(u), inv.OrgID, invited)
	return !blocked, err
}
