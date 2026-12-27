package accounts

import (
	"bytes"
	"context"
	"errors"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/miembros"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// El cerrojo de acceso (docs/CUENTAS-Y-PERMISOS.md, «Salir, ser expulsada o desactivada»). Dar y quitar acceso en una
// organización toman el mismo cerrojo antes de mirar nada y, ya con él, vuelven a comprobar que quien actúa puede y que quien
// recibe sigue. Sin eso, a quien están expulsando le podía quedar lo que se le daba a la vez: la expulsión no lo veía y el
// alta se había comprobado cuando todavía era miembro.

// LockAccess toma, en la transacción de q, el cerrojo de las cuentas dadas (compartido) y después el de las organizaciones
// dadas y las de los proyectos dados. Va antes que cualquier otra fila y en ese orden, para que dos transacciones no se
// esperen la una a la otra. accounts son quien actúa y quien recibe: desactivarlas espera a que esto acabe.
func LockAccess(ctx context.Context, q *store.Queries, orgs, projects []uuid.UUID, accounts ...uuid.UUID) error {
	for _, id := range sortedIDs(accounts) {
		if err := q.LockAccountGiving(ctx, id); err != nil {
			return err
		}
	}
	if len(orgs)+len(projects) == 0 {
		return nil
	}
	_, err := q.LockOrgsForAccess(ctx, store.LockOrgsForAccessParams{Orgs: orgs, Projects: projects})
	return err
}

// sortedIDs son los ids sin repetir ni vacíos, en el orden en que se toman sus cerrojos.
func sortedIDs(ids []uuid.UUID) []uuid.UUID {
	out := slices.DeleteFunc(slices.Clone(ids), func(id uuid.UUID) bool { return id == uuid.Nil })
	slices.SortFunc(out, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	return slices.Compact(out)
}

// Active dice si la cuenta sigue en pie. Se mira con su cerrojo tomado: antes de eso, puede estar cerrándose.
func Active(ctx context.Context, q *store.Queries, id uuid.UUID) (bool, error) {
	u, err := q.GetUser(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil && !u.DisabledAt.Valid && !u.DeletedAt.Valid, err
}

// lockOut toma, exclusivo, el cerrojo de la cuenta y el de los agentes de los que responde, antes de cortarles nada: espera a
// lo que se les esté dando, para que el corte lo vea, y lo que llegue después ya la ve cerrada.
func lockOut(ctx context.Context, q *store.Queries, user uuid.UUID) error {
	ids, err := q.CortarCuentas(ctx, user)
	if err != nil {
		return err
	}
	for _, id := range sortedIDs(ids) {
		if err := q.LockAccountClosing(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

var (
	errStale = errors.New("quien actúa ya no puede") // idioma: no, no sale de aquí
	// errLeft: quien iba a recibir era miembro al empezar y ya no lo es.
	errLeft error = errFijo(KindConflict, textos.OrgAErrJustLeft)
)

// permit es lo que tiene que seguir siendo cierto de quien actúa, y cómo se le niega. El valor cero no comprueba nada (quien
// se quita algo a sí mismo).
type permit struct {
	actor uuid.UUID // tiene que seguir activa
	may   func(ctx context.Context, az *authz.Authorizer) bool
	deny  func(ctx context.Context) error
}

// allowed es el permiso corriente: la cuenta de c puede hacer act sobre res.
func (s *Service) allowed(c Caller, act authz.Action, res authz.Resource, org uuid.UUID, kind, id string) permit {
	return permit{
		actor: c.Actor.ID,
		may:   func(ctx context.Context, az *authz.Authorizer) bool { return az.Can(ctx, c.Actor, act, res) },
		deny:  func(ctx context.Context) error { return s.denied(ctx, c, &org, act, kind, id) },
	}
}

// receivers son las cuentas de las que depende lo que se le dé a u: ella y, si es el agente de una persona, su responsable.
func receivers(u store.User) []uuid.UUID {
	if u.ResponsibleUserID != nil {
		return []uuid.UUID{u.ID, *u.ResponsibleUserID}
	}
	return []uuid.UUID{u.ID}
}

// locked corre fn en una transacción de la organización con su cerrojo de acceso tomado. Ya con él, comprueba p y que ninguna
// cuenta de `to` que fuera miembro haya dejado de serlo mientras tanto. Todo va por la conexión de la transacción.
func (s *Service) locked(ctx context.Context, org uuid.UUID, p permit, to []uuid.UUID, fn func(ctx context.Context, q *store.Queries) error) error {
	return s.lockedTx(ctx, org, p, to, func(in context.Context, _ pgx.Tx, q *store.Queries) error { return fn(in, q) })
}

// lockedTx es locked para quien además tiene que pasar la transacción a otro servicio.
func (s *Service) lockedTx(ctx context.Context, org uuid.UUID, p permit, to []uuid.UUID, fn func(ctx context.Context, tx pgx.Tx, q *store.Queries) error) error {
	err := s.txRaw(ctx, &org, func(in context.Context, tx pgx.Tx) error {
		q := store.New(tx)
		was, err := members(in, q, org, to)
		if err != nil {
			return err
		}
		if err := LockAccess(in, q, []uuid.UUID{org}, nil, append(slices.Clone(to), p.actor)...); err != nil {
			return err
		}
		if p.may != nil {
			// c.Actor.Disabled es de cuando empezó la petición: se vuelve a leer.
			if ok, err := Active(in, q, p.actor); err != nil {
				return err
			} else if !ok || !p.may(in, authz.New(q)) {
				return errStale
			}
		}
		if err := stillMembers(in, q, org, was); err != nil {
			return err
		}
		return fn(in, tx, q)
	})
	if errors.Is(err, errStale) {
		return p.deny(ctx) // fuera de la transacción: la auditoría pide su propia conexión
	}
	return err
}

// scimLocked es locked para lo que hace un token SCIM: con el cerrojo tomado, el token tiene que seguir valiendo (expulsar a
// quien lo creó lo revoca). creates: puede crear una cuenta.
func (s *Service) scimLocked(ctx context.Context, p ScimPrincipal, creates bool, to []uuid.UUID, fn func(ctx context.Context, q *store.Queries) error) error {
	return s.txIn(ctx, &p.Org.ID, func(in context.Context, q *store.Queries) error {
		was, err := members(in, q, p.Org.ID, to)
		if err != nil {
			return err
		}
		lock := slices.Clone(to)
		if p.CreatedBy != nil {
			lock = append(lock, *p.CreatedBy)
		}
		if err := LockAccess(in, q, nil, nil, lock...); err != nil {
			return err
		}
		// Con tope de cuentas, un alta que crea una toma el cerrojo de las altas: antes que el de la organización, como en el alta
		// por invitación. Sin tope no hay nada que serializar en toda la instalación.
		if creates && s.NewDirectoryAccount != nil && (s.MaxAccounts > 0 || s.SignupsPerDay > 0) {
			if err := q.LockAccountCreation(in); err != nil {
				return err
			}
		}
		if err := LockAccess(in, q, []uuid.UUID{p.Org.ID}, nil); err != nil {
			return err
		}
		if alive, err := q.ScimTokenAlive(in, p.TokenID); err != nil {
			return err
		} else if !alive {
			return ErrScimUnauthorized
		}
		if err := stillMembers(in, q, p.Org.ID, was); err != nil {
			return err
		}
		return fn(in, q)
	})
}

// stillMembers falla si alguna de las que eran miembros ya no lo es.
func stillMembers(ctx context.Context, q *store.Queries, org uuid.UUID, was []uuid.UUID) error {
	if len(was) == 0 {
		return nil
	}
	is, err := members(ctx, q, org, was)
	if err == nil && len(is) < len(was) {
		err = errLeft
	}
	return err
}

// stillEnabled dice si quien recibe sigue siendo una cuenta activa.
func stillEnabled(ctx context.Context, q *store.Queries, id uuid.UUID) error {
	u, err := q.GetUser(ctx, id)
	if err == nil && (u.DisabledAt.Valid || u.DeletedAt.Valid) {
		return errFijo(KindInvalid, textos.OrgAErrDeactivated)
	}
	return err
}

// members son las de ids que ahora son miembros de la organización.
func members(ctx context.Context, q *store.Queries, org uuid.UUID, ids []uuid.UUID) ([]uuid.UUID, error) {
	var out []uuid.UUID
	for _, id := range ids {
		_, err := q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org, UserID: id})
		switch {
		case err == nil:
			out = append(out, id)
		case !errors.Is(err, pgx.ErrNoRows):
			return nil, err
		}
	}
	return out, nil
}

// expel corta el acceso de la cuenta en la organización, la saca y comprueba que no queda nada. La transacción tiene que
// tener el cerrojo de acceso. Si algo entrara sin tomarlo, se vuelve a cortar; si aún queda, no se da por hecha.
func expel(ctx context.Context, q *store.Queries, c Cut) (CutDone, error) {
	ids, err := q.CortarCuentas(ctx, c.User)
	if err != nil {
		return CutDone{}, err
	}
	// Las invitaciones por contestar de quien sale y de sus agentes: la base solo anula las suyas, y solo si era miembro.
	invites, err := q.RevokeMemberInvitesOfUser(ctx, store.RevokeMemberInvitesOfUserParams{OrgID: *c.Org, UserID: c.User})
	if err != nil {
		return CutDone{}, err
	}
	var done CutDone
	for try := range 2 {
		cut, err := RevokeAccess(ctx, q, c)
		if err != nil {
			return done, err
		}
		if try == 0 {
			done = cut
			done.Invitations += invites
		} else {
			done.Runners = append(done.Runners, cut.Runners...)
		}
		if _, err := miembros.Quitar(ctx, q, store.RemoveOrgMemberParams{OrgID: *c.Org, UserID: c.User}); err != nil {
			return done, err
		}
		left, err := q.CountAccessLeft(ctx, store.CountAccessLeftParams{OrgID: *c.Org, UserID: c.User, Ids: ids, KeepRoles: c.KeepDirectRoles})
		if err != nil || left == 0 {
			return done, err
		}
	}
	return done, errFijo(KindConflict, textos.OrgAErrExpelRace)
}
