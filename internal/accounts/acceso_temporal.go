package accounts

// Lo que una cuenta tiene en un proyecto cuando hay fechas de por medio: un rol que vale hoy y, debajo, a lo que vuelve cuando
// venza. Aceptar algo temporal no quita nada de lo que ya se tenía (docs/diseno/accesos-con-caducidad.md).

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// grant es un rol y hasta cuándo vale (until cero: sin fecha).
type grant struct {
	role  authz.Role
	until time.Time
}

// longer dice si algo hasta a dura estrictamente más que algo hasta b.
func longer(a, b time.Time) bool { return !b.IsZero() && (a.IsZero() || a.After(b)) }

// reduce deja lo que llega a contar: fuera lo vencido y lo que otro rol igual o mayor cubre durante tanto o más. Queda de mayor a
// menor rol y de menor a mayor duración: el primero es el que vale hoy y los demás, a lo que se vuelve.
func reduce(now time.Time, all ...grant) []grant {
	live := slices.DeleteFunc(slices.Clone(all), func(g grant) bool { return !g.until.IsZero() && !g.until.After(now) })
	slices.SortStableFunc(live, func(a, b grant) int {
		switch {
		case a.role != b.role:
			return b.role.Rank() - a.role.Rank()
		case longer(a.until, b.until):
			return -1
		case longer(b.until, a.until):
			return 1
		}
		return 0
	})
	var out []grant
	for _, g := range live {
		if len(out) == 0 || longer(g.until, out[len(out)-1].until) {
			out = append(out, g)
		}
	}
	return out
}

// accepted es lo que queda al aceptar una invitación o un enlace: lo ofrecido se suma a lo que había.
func accepted(offered grant) func(time.Time, []grant) []grant {
	return func(now time.Time, had []grant) []grant { return reduce(now, append(had, offered)...) }
}

// granted es lo que queda al dar un rol quien puede darlo. until nil: la fecha que hubiera se conserva. Un rol mayor con fecha se
// pone encima de lo que había; el mismo o uno menor con fecha sustituye a lo que había a su altura o por encima.
func granted(role authz.Role, until *time.Time) func(time.Time, []grant) []grant {
	return func(now time.Time, had []grant) []grant {
		had = reduce(now, had...)
		g := grant{role: role}
		if until != nil {
			g.until = *until
		}
		if role == authz.RoleOwner || len(had) == 0 {
			return []grant{g}
		}
		cur := had[0]
		higher := role.Rank() > cur.role.Rank()
		if until == nil {
			switch {
			case cur.until.IsZero():
				return []grant{g}
			case higher:
				g.until = cur.until
			default:
				// Lo que ya tenía de ese rol o mayor por más tiempo sigue siendo suyo.
				g.until = cur.until
				for _, h := range had[1:] {
					if h.role.Rank() >= role.Rank() {
						g.until = h.until
					}
				}
			}
		}
		if higher {
			return reduce(now, append(had, g)...)
		}
		below := slices.DeleteFunc(had, func(h grant) bool { return h.role.Rank() >= role.Rank() })
		return reduce(now, append(below, g)...)
	}
}

// redated cambia la fecha de lo que vale hoy (nil: sin fecha, y entonces ya no hay a qué volver).
func redated(until *time.Time) func(time.Time, []grant) []grant {
	return func(now time.Time, had []grant) []grant {
		had = reduce(now, had...)
		if len(had) == 0 {
			return nil
		}
		had[0].until = time.Time{}
		if until != nil {
			had[0].until = *until
		}
		return reduce(now, had...)
	}
}

func chainOf(r store.ProjectRole) []grant {
	out := []grant{{role: authz.Role(r.Role), until: r.ExpiresAt.Time}}
	if r.FallbackRole != nil {
		out = append(out, grant{role: authz.Role(*r.FallbackRole), until: r.FallbackExpiresAt.Time})
	}
	if r.Fallback2Role != nil {
		out = append(out, grant{role: authz.Role(*r.Fallback2Role), until: r.Fallback2ExpiresAt.Time})
	}
	return out
}

func untilTS(t time.Time) pgtype.Timestamptz {
	if t.IsZero() {
		return pgtype.Timestamptz{}
	}
	return ts(t)
}

// giveRole deja a la cuenta con lo que rule saca, a la hora now, de lo que tiene guardado. setBy es quién pone la fecha (nil:
// quien ya constaba). Va detrás de retireExpired, con el cerrojo de acceso.
func giveRole(ctx context.Context, q *store.Queries, now time.Time, p store.Project, user uuid.UUID, createdBy, setBy *uuid.UUID,
	rule func(time.Time, []grant) []grant) error {
	var had []grant
	old, err := q.GetProjectRoleChain(ctx, store.GetProjectRoleChainParams{Project: p.ID, Member: user})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return err
	default:
		had = chainOf(old)
		if setBy == nil {
			setBy = old.ExpiresSetBy
		}
	}
	next := rule(now, had)
	if len(next) == 0 {
		return conflict("La fecha del acceso que se ofrecía ya pasó: pide que te inviten de nuevo.")
	}
	if err := q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: p.OrgID, ProjectID: p.ID, UserID: &user, Role: string(next[0].role), CreatedBy: createdBy}); err != nil {
		return err
	}
	set := store.SetProjectRoleChainParams{Project: p.ID, Member: user, Role: string(next[0].role), ExpiresAt: untilTS(next[0].until), SetBy: setBy}
	if len(next) > 1 {
		role := string(next[1].role)
		set.FallbackRole, set.FallbackExpiresAt = &role, untilTS(next[1].until)
	}
	if len(next) > 2 {
		role := string(next[2].role)
		set.Fallback2Role, set.Fallback2ExpiresAt = &role, untilTS(next[2].until)
	}
	_, err = q.SetProjectRoleChain(ctx, set)
	return err
}
