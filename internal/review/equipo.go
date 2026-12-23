package review

// Pedir revisión a un equipo («org/equipo»): a cada persona suya o a una cualquiera o, si el equipo tiene el reparto
// encendido, a cuantas diga (reparto). A los agentes del equipo no: cada petición les despierta y se les nombra uno a uno.
// No queda nada del equipo en la petición: cada quien tiene la suya.

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/antes"
	"jighub/internal/conv"
	"jighub/internal/store"
)

// MaxTeamRequests son las personas a las que llega de una vez la petición a un equipo sobre un @N.
const MaxTeamRequests = 10

var (
	ErrNoTeam     = errors.New("no hay ningún equipo con ese nombre al que puedas pedírselo")
	ErrNoneInTeam = errors.New("en ese equipo no hay a quién pedírselo: nadie de él puede revisar este cambio sin tener parte en él")
)

// TeamPeople son las personas de «org/equipo», también las de sus subequipos. ErrNoTeam si el equipo no existe, no es de la
// organización org, o asker (o quien responde por él, si es un agente) no es de ella: los equipos solo los ve quien es de la
// organización y la respuesta no distingue.
func TeamPeople(ctx context.Context, q store.Querier, orgID uuid.UUID, asker store.User, name string) ([]store.User, error) {
	team, err := teamNamed(ctx, q, orgID, asker, name)
	if err != nil {
		return nil, err
	}
	members, err := q.ListTeamReachMembers(ctx, team.ID)
	if err != nil {
		return nil, err
	}
	var out []store.User
	for _, m := range members {
		if m.Kind == "agent" {
			continue
		}
		u, err := q.GetUser(ctx, m.ID)
		if err != nil {
			return nil, err
		}
		if !u.DisabledAt.Valid {
			out = append(out, u)
		}
	}
	return out, nil
}

// TeamRule es el reparto de «org/equipo», con las mismas condiciones para nombrarlo que TeamPeople. Sin él, apagado.
func TeamRule(ctx context.Context, q store.Querier, orgID uuid.UUID, asker store.User, name string) (store.TeamReviewRule, error) {
	reader, ok := q.(interface {
		GetTeamReviewRule(context.Context, uuid.UUID) (store.TeamReviewRule, error)
	})
	if !ok {
		return store.TeamReviewRule{}, nil
	}
	team, err := teamNamed(ctx, q, orgID, asker, name)
	if err != nil {
		return store.TeamReviewRule{}, err
	}
	return reader.GetTeamReviewRule(ctx, team.ID)
}

// teamNamed es el equipo «org/equipo» si quien pide puede nombrarlo.
func teamNamed(ctx context.Context, q store.Querier, orgID uuid.UUID, asker store.User, name string) (none store.Team, err error) {
	orgSlug, teamSlug, _ := strings.Cut(strings.ToLower(strings.TrimPrefix(strings.TrimSpace(name), "@")), "/")
	org, err := q.GetOrg(ctx, orgID)
	if err != nil {
		return none, err
	}
	mine, err := antes.OrgSlugs(ctx, q, org.ID, org.Slug) // «nombreviejo/equipo» sigue llegando al equipo
	if err != nil {
		return none, err
	}
	if !slices.Contains(mine, orgSlug) {
		return none, ErrNoTeam
	}
	ids := []uuid.UUID{asker.ID}
	if asker.Kind == "agent" && asker.ResponsibleUserID != nil {
		ids = append(ids, *asker.ResponsibleUserID)
	}
	in := false
	for _, id := range ids {
		_, err := q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: id})
		if err == nil {
			in = true
			break
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return none, err
		}
	}
	if !in {
		return none, ErrNoTeam
	}
	team, err := q.GetTeamBySlug(ctx, store.GetTeamBySlugParams{OrgID: org.ID, Slug: teamSlug})
	if errors.Is(err, pgx.ErrNoRows) {
		return none, ErrNoTeam
	} else if err != nil {
		return none, err
	}
	return team, nil
}

// ByLoad ordena a quién pedírselo cuando basta con uno. Primero quien no ha puesto en su perfil que está «ocupada» o «fuera»
// (quien está fuera, al final); después quien menos tiene pendiente; a igualdad, por turnos (primero a quien nunca se le pidió y
// después a quien hace más que no se le pide); y por nombre. Si todas están fuera, se le pide igual a una.
func ByLoad(ctx context.Context, q store.Querier, people []store.User) ([]store.User, error) {
	return inOrder(ctx, q, people, false)
}

// Split es a quién se le pide con el reparto del equipo encendido: faltan las de rule.Count (una, con one) menos las de able
// que ya la tienen pendiente, y se toman de las demás en el orden devuelto. want 0: el equipo ya está cubierto. Por turno es
// como ByLoad sin mirar la carga: a quien hace más que no se le pide.
func Split(ctx context.Context, q store.Querier, rule store.TeamReviewRule, able []store.User, pending func(store.User) bool, one bool) (ordered []store.User, want int, err error) {
	want = max(1, min(rule.Count, store.MaxReviewSplit))
	if one {
		want = 1
	}
	var free []store.User
	for _, u := range able {
		if pending(u) {
			want--
		} else {
			free = append(free, u)
		}
	}
	if want <= 0 || len(free) == 0 {
		return nil, 0, nil
	}
	ordered, err = inOrder(ctx, q, free, rule.Method == store.ReviewByTurn)
	return ordered, want, err
}

// inOrder es el orden de ByLoad; con turns no cuenta cuánto tiene pendiente cada quien.
func inOrder(ctx context.Context, q store.Querier, people []store.User, turns bool) ([]store.User, error) {
	if len(people) < 2 {
		return people, nil
	}
	ids := make([]uuid.UUID, len(people))
	for i, u := range people {
		ids[i] = u.ID
	}
	rows, err := q.ReviewLoad(ctx, ids)
	if err != nil {
		return nil, err
	}
	pending, last := map[uuid.UUID]int64{}, map[uuid.UUID]time.Time{}
	away := map[uuid.UUID]int32{}
	for _, r := range rows {
		pending[r.UserID] = r.Pending
		away[r.UserID] = r.Away
		if r.LastAsked.Valid {
			last[r.UserID] = r.LastAsked.Time
		}
	}
	out := slices.Clone(people)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].ID, out[j].ID
		if away[a] != away[b] {
			return away[a] < away[b]
		}
		if !turns && pending[a] != pending[b] {
			return pending[a] < pending[b]
		}
		if !last[a].Equal(last[b]) {
			return last[a].Before(last[b])
		}
		return out[i].Handle < out[j].Handle
	})
	return out, nil
}

// RequestTeam pide a «org/equipo» que revise @tx: a cada persona suya o, con one, a una sola (ByLoad); con el reparto del
// equipo encendido, a las que diga (Split). No cuentan quien pide,
// quien tiene parte en el cambio (quien lo escribió y quien responde por su agente: OwnChange) ni a quien may niegue. Con one,
// si alguien del equipo que puede ya la tiene pendiente no se pide a nadie más. asked son los nombres a los que se pidió ahora.
func (s *Service) RequestTeam(ctx context.Context, p conv.Project, tx uint64, actor conv.Actor, team, note string, one bool, may func(store.User) bool) (asked []string, err error) {
	if len(strings.TrimSpace(note)) > MaxRequestNote {
		return nil, ErrNoteLong
	}
	if actor.UserID == nil {
		return nil, ErrNoTeam
	}
	me, err := s.q.GetUser(ctx, *actor.UserID)
	if err != nil {
		return nil, err
	}
	people, err := TeamPeople(ctx, s.q, p.OrgID, me, team)
	if err != nil {
		return nil, err
	}
	if _, err := s.q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: p.ID, Tx: int64(tx)}); errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNoLand
	} else if err != nil {
		return nil, err
	}
	var able []store.User
	for _, u := range people {
		if u.ID == me.ID || !may(u) {
			continue
		}
		id := u.ID
		party, err := s.OwnChange(ctx, p, tx, conv.Actor{Kind: u.Kind, UserID: &id, Name: u.Handle})
		if err != nil {
			return nil, err
		}
		if !party {
			able = append(able, u)
		}
	}
	if len(able) == 0 {
		return nil, ErrNoneInTeam
	}
	rule, err := TeamRule(ctx, s.q, p.OrgID, me, team)
	if err != nil {
		return nil, err
	}
	limit := MaxTeamRequests
	if rule.On() || one {
		reqs, err := s.Requests(ctx, p, tx)
		if err != nil {
			return nil, err
		}
		pending := func(u store.User) bool {
			return slices.ContainsFunc(reqs, func(r Request) bool { return r.Pending() && strings.EqualFold(u.Handle, r.Name) })
		}
		if rule.On() {
			if able, limit, err = Split(ctx, s.q, rule, able, pending, one); err != nil || limit == 0 {
				return nil, err
			}
		} else {
			if slices.ContainsFunc(able, pending) {
				return nil, nil
			}
			if able, err = ByLoad(ctx, s.q, able); err != nil {
				return nil, err
			}
			limit = 1
		}
	}
	for _, u := range able {
		_, created, err := s.Request(ctx, p, tx, actor, u.Handle, note)
		if errors.Is(err, ErrNoReviewer) {
			continue
		} else if err != nil {
			return asked, err
		}
		if created {
			asked = append(asked, u.Handle)
		}
		if len(asked) >= limit {
			break
		}
	}
	return asked, nil
}
