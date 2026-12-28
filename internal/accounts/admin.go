package accounts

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
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Administración de la instalación: solo la hace quien tiene authz.InstanceRead (el administrador de la instalación). Cada
// cambio escribe su evento en la misma transacción; cada lectura se rechaza con un acceso denegado anotado.

// AdminPageSize es cuántas cuentas lista cada página de /admin/cuentas.
const AdminPageSize = 50

func (s *Service) mustAdmin(ctx context.Context, c Caller, what string) error {
	return s.must(ctx, c, authz.InstanceRead, authz.Resource{Kind: authz.KindInstance}, nil, "instance", what)
}

// mustAdminWithToken es mustAdmin para lo que también se cambia por la API, MCP y jh, con un token que lleve instance.manage.
func (s *Service) mustAdminWithToken(ctx context.Context, c Caller, what string) error {
	return s.mustAdmin(ctx, personBehind(c, authz.InstanceManage), what)
}

// personBehind es c sin su token cuando es de una persona, lleva perm y no está recortado a unos proyectos u
// organizaciones. Administrar la instalación no es un permiso de token: con uno se pregunta por la persona.
func personBehind(c Caller, perm authz.Action) Caller {
	if t := c.Actor.Token; t != nil && c.Actor.IsHuman() && t.Permissions[perm] && !t.ListsProjects() {
		c.Actor.Token = nil // c es una copia: la auditoría sigue apuntando el token
	}
	return c
}

// InstanceOverview son las cifras del panel.
type InstanceOverview struct {
	Persons, Agents, Disabled, Admins int
	Orgs, Projects, Tokens, Sessions  int
	KeyID                             string
	KeyCreated                        time.Time // cero si no hay clave activa
	// Las altas y los reportes de las últimas 24 h, y las plazas: ocupadas del tope total y los dos topes (0: sin tope).
	Signups24h, Reports24h, Places, PlacesMax, SignupsMax int
}

// AdminOverview cuenta lo que hay en la instalación.
func (s *Service) AdminOverview(ctx context.Context, c Caller) (InstanceOverview, error) {
	if err := s.mustAdmin(ctx, c, "panel"); err != nil {
		return InstanceOverview{}, err
	}
	n, err := s.q.AdminCounts(ctx)
	if err != nil {
		return InstanceOverview{}, err
	}
	o := InstanceOverview{Persons: int(n.Persons), Agents: int(n.Agents), Disabled: int(n.Disabled), Admins: int(n.Admins),
		Orgs: int(n.Orgs), Projects: int(n.Projects), Tokens: int(n.Tokens), Sessions: int(n.Sessions),
		PlacesMax: s.MaxAccounts, SignupsMax: s.SignupsPerDay}
	since := ts(time.Now().Add(-24 * time.Hour))
	signups, err := s.q.CountSignupsSince(ctx, since)
	if err != nil {
		return o, err
	}
	reports, err := s.q.CountReportsSince(ctx, since)
	if err != nil {
		return o, err
	}
	places, err := s.q.CountPeople(ctx)
	if err != nil {
		return o, err
	}
	o.Signups24h, o.Reports24h, o.Places = int(signups), int(reports), int(places)
	switch k, err := s.q.ActiveSigningKey(ctx); {
	case err == nil:
		o.KeyID, o.KeyCreated = k.Kid, k.CreatedAt.Time
	case !errors.Is(err, pgx.ErrNoRows):
		return o, err
	}
	return o, nil
}

// AccountFilter filtra la lista de cuentas. Kind: person | agent; State: activa | desactivada | administradora.
type AccountFilter struct {
	Text, Kind, State string
	Recent            bool // solo las creadas en las últimas 24 h
}

// AdminAccounts lista cuentas (de 50 en 50). more dice si hay otra página.
func (s *Service) AdminAccounts(ctx context.Context, c Caller, f AccountFilter, page int) (rows []store.AdminListUsersRow, more bool, err error) {
	if err := s.mustAdmin(ctx, c, "cuentas"); err != nil {
		return nil, false, err
	}
	switch f.Kind {
	case "", "person", "agent":
	default:
		return nil, false, errFijo(KindInvalid, textos.OrgAErrAccountKind)
	}
	switch f.State {
	case "", "activa", "desactivada", "administradora":
	default:
		return nil, false, errFijo(KindInvalid, textos.OrgAErrAccountState)
	}
	if page < 0 {
		page = 0
	}
	var since pgtype.Timestamptz
	if f.Recent {
		since = ts(time.Now().Add(-24 * time.Hour))
	}
	rows, err = s.q.AdminListUsers(ctx, store.AdminListUsersParams{Since: since, Q: nz(strings.TrimSpace(f.Text)), Kind: nz(f.Kind), State: nz(f.State),
		Lim: AdminPageSize + 1, Off: int32(page * AdminPageSize)})
	if err != nil {
		return nil, false, err
	}
	if len(rows) > AdminPageSize {
		rows, more = rows[:AdminPageSize], true
	}
	return rows, more, nil
}

// AdminOrgs lista las organizaciones con su número de miembros, proyectos y sus dueños.
func (s *Service) AdminOrgs(ctx context.Context, c Caller, text string) ([]store.AdminListOrgsRow, error) {
	if err := s.mustAdmin(ctx, c, "organizaciones"); err != nil {
		return nil, err
	}
	return s.q.AdminListOrgs(ctx, nz(strings.TrimSpace(text)))
}

// AdminOrg devuelve una organización con todos sus miembros.
func (s *Service) AdminOrg(ctx context.Context, c Caller, slug string) (store.Organization, []store.ListOrgMembersRow, error) {
	if err := s.mustAdmin(ctx, c, "organizaciones"); err != nil {
		return store.Organization{}, nil, err
	}
	org, err := s.q.GetOrgBySlug(ctx, slug)
	if errors.Is(err, pgx.ErrNoRows) {
		return org, nil, errCon1(KindNotFound, textos.OrgAErrNoOrg, slug)
	}
	if err != nil {
		return org, nil, err
	}
	members, err := s.q.ListOrgMembers(ctx, org.ID)
	return org, members, err
}

// AdminSetDisabled desactiva o reactiva una cuenta (persona o agente). Al desactivar se corta todo lo que tiene para actuar
// (RevokeAccess); reactivarla no lo devuelve. El administrador no puede desactivarse a sí mismo y la instalación no se queda
// sin administradores.
func (s *Service) AdminSetDisabled(ctx context.Context, c Caller, handle string, disabled bool) (store.User, error) {
	if err := s.mustAdminWithToken(ctx, c, "cuentas"); err != nil {
		return store.User{}, err
	}
	if !disabled {
		if u, err := s.notSuspended(ctx, handle); err != nil {
			return u, err
		}
	}
	return s.setDisabled(ctx, c, handle, disabled)
}

// notSuspended: una suspendida (o un agente suyo) no se reactiva desde Cuentas.
func (s *Service) notSuspended(ctx context.Context, handle string) (store.User, error) {
	u, err := s.userByHandle(ctx, handle)
	if err != nil {
		return u, err
	}
	owner := u.ID
	if u.ResponsibleUserID != nil {
		owner = *u.ResponsibleUserID
	}
	if _, _, found, err := s.suspension(ctx, owner); err != nil {
		return u, err
	} else if found {
		return u, errFijo(KindConflict, textos.OrgAErrSuspended)
	}
	return u, nil
}

// setDisabled es AdminSetDisabled sin la comprobación de suspensiones; quien la llama ya decidió con mustAdmin.
func (s *Service) setDisabled(ctx context.Context, c Caller, handle string, disabled bool) (store.User, error) {
	target, err := s.userByHandle(ctx, handle)
	if err != nil {
		return target, err
	}
	if disabled && target.ID == c.Actor.ID {
		return target, errFijo(KindInvalid, textos.OrgAErrSelfDeactivate)
	}
	const reason = "cuenta desactivada" // idioma: no, motivo que se guarda
	var cut CutDone
	ctx = cutEverywhere(ctx)
	err = s.tx(ctx, nil, func(q *store.Queries) error {
		if disabled {
			if err := lockOut(ctx, q, target.ID); err != nil {
				return err
			}
		}
		cur, err := q.GetUser(ctx, target.ID)
		if err != nil {
			return errFijo(KindNotFound, textos.OrgAErrNoSuchAccount)
		}
		if cur.DisabledAt.Valid == disabled {
			if disabled {
				return errCon1(KindConflict, textos.OrgAErrAlreadyOff, cur.Handle)
			}
			return errCon1(KindConflict, textos.OrgAErrAlreadyOn, cur.Handle)
		}
		if disabled && cur.IsInstanceAdmin {
			if err := lastAdminGuard(ctx, q, cur.ID, "desactivar"); err != nil { // idioma: no
				return err
			}
		}
		at := pgtype.Timestamptz{}
		action, detail := audit.UserEnabled, map[string]any{}
		if disabled {
			at = ts(s.now())
		}
		// Primero la cuenta: quien está abriendo una sesión la tiene tomada (LockActiveUser), así que esto lo espera y el
		// corte de abajo ve su sesión.
		if err := q.SetUserDisabled(ctx, store.SetUserDisabledParams{ID: cur.ID, DisabledAt: at}); err != nil {
			return err
		}
		if disabled {
			var by *uuid.UUID // nil: la desactiva el sistema, por inactiva (inactivas.go)
			if c.Actor.ID != uuid.Nil {
				id := c.Actor.ID
				by = &id
			}
			stop, agents := stopsFor(cur.Kind)
			if cut, err = RevokeAccess(ctx, q, Cut{User: cur.ID, By: by, Reason: reason, Stop: stop, StopAgents: agents}); err != nil {
				return err
			}
			if cur.Kind == "person" { // con un enlace sin usar volvería con otra cuenta
				n, err := q.RevokeUnclaimedLinksReaching(ctx, cur.ID)
				if err != nil {
					return err
				}
				cut.Invitations += n
			}
			action, detail = audit.UserDisabled, cut.detail(detail)
		}
		target = cur
		target.DisabledAt = at
		ev := audit.Event{Action: action, ResourceKind: "user", ResourceID: cur.Handle, IP: c.IP, Detail: detail}.By(c.Actor)
		if c.Actor.ID == uuid.Nil {
			ev.ActorKind = "system"
		}
		return audit.Write(ctx, q, ev)
	})
	if err == nil {
		s.NotifyRevokedRunners(ctx, cut.Runners, reason)
		s.stopRuns(ctx, cut.Runs)
	}
	return target, err
}

// lastAdminTexts es el «no» de lastAdminGuard según lo que se iba a hacer.
var lastAdminTexts = map[string]idioma.Texto{
	"desactivar": textos.OrgAErrLastAdminOff, "quitarle el cargo a": textos.OrgAErrLastAdminRole, // idioma: no
	"suspender": textos.OrgAErrLastAdminSuspend, "borrar": textos.OrgAErrLastAdminDelete, // idioma: no
}

// lastAdminGuard falla si quitar el cargo (o desactivar) a `id` dejaría la instalación sin administradores activos. Bloquea
// las filas de los administradores para que dos cambios a la vez no se salten la regla.
func lastAdminGuard(ctx context.Context, q *store.Queries, id uuid.UUID, verb string) error {
	admins, err := q.LockActiveInstanceAdmins(ctx)
	if err != nil {
		return err
	}
	others := 0
	for _, a := range admins {
		if a != id {
			others++
		}
	}
	if others == 0 {
		return errFijo(KindConflict, lastAdminTexts[verb])
	}
	return nil
}

// AdminSetInstanceAdmin da o quita el cargo de administrador de la instalación a una persona. No deja la instalación sin ninguno.
func (s *Service) AdminSetInstanceAdmin(ctx context.Context, c Caller, handle string, admin bool) (store.User, error) {
	if err := s.mustAdmin(ctx, c, "cuentas"); err != nil {
		return store.User{}, err
	}
	target, err := s.userByHandle(ctx, handle)
	if err != nil {
		return target, err
	}
	if target.Kind != "person" {
		return target, errFijo(KindInvalid, textos.OrgAErrAgentAdmin)
	}
	err = s.tx(ctx, nil, func(q *store.Queries) error {
		cur, err := q.GetUser(ctx, target.ID)
		if err != nil {
			return errFijo(KindNotFound, textos.OrgAErrNoSuchAccount)
		}
		if cur.IsInstanceAdmin == admin {
			if admin {
				return errCon1(KindConflict, textos.OrgAErrAlreadyAdmin, cur.Handle)
			}
			return errCon1(KindConflict, textos.OrgAErrIsNotAdmin, cur.Handle)
		}
		if admin && cur.DisabledAt.Valid {
			return errFijo(KindInvalid, textos.OrgAErrReactivateFirst)
		}
		action := audit.InstanceAdminGranted
		if !admin {
			action = audit.InstanceAdminRevoked
			if err := lastAdminGuard(ctx, q, cur.ID, "quitarle el cargo a"); err != nil { // idioma: no
				return err
			}
		}
		if err := q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: cur.ID, IsInstanceAdmin: admin}); err != nil {
			return err
		}
		target = cur
		target.IsInstanceAdmin = admin
		return audit.Write(ctx, q, audit.Event{Action: action, ResourceKind: "user", ResourceID: cur.Handle, IP: c.IP}.By(c.Actor))
	})
	return target, err
}

// AdminRotateKeys rota la clave con que jighub firma los tokens hacia jigd. `rotate` es la rotación del anillo de claves
// (tokens.Keyring.Rotate); aquí se decide el permiso y se deja el evento. Devuelve el identificador de la clave nueva.
func (s *Service) AdminRotateKeys(ctx context.Context, c Caller, rotate func(context.Context) (string, error)) (string, error) {
	if err := s.mustAdmin(ctx, c, "claves"); err != nil {
		return "", err
	}
	kid, err := rotate(ctx)
	ev := audit.Event{Action: audit.SigningKeyRotated, ResourceKind: "signing_key", ResourceID: kid, IP: c.IP}.By(c.Actor)
	if err != nil {
		ev.Result = audit.Failed
		s.au.Log(ctx, ev)
		return "", err
	}
	return kid, audit.Record(ctx, s.q, ev)
}
