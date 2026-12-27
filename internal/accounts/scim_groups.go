package accounts

// SCIM Groups: los equipos de la organización.
//
// Un grupo es un equipo. Sus miembros son personas de la organización (los agentes de un equipo no se ven ni se tocan).
// Quien no es miembro activo de la organización no puede estar en un grupo: el proveedor debe dar de alta a la persona antes.
// Borrar un grupo borra el equipo y con él los accesos a proyectos que daba, igual que desde la web.

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/candado"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// ScimMember es una persona dentro de un grupo.
type ScimMember struct {
	ID      uuid.UUID
	Display string
}

// ScimGroup es un equipo tal como lo ve SCIM.
type ScimGroup struct {
	ID         uuid.UUID
	Slug       string
	Name       string
	ExternalID string
	Members    []ScimMember
	Linked     bool
	Created    time.Time
}

// ScimGroupFilter son los criterios de `filter=` para grupos. Cada campo vacío no filtra.
type ScimGroupFilter struct {
	DisplayName string
	ExternalID  string
	ID          string
}

// ScimGroupInput son los datos que manda el proveedor. Un puntero nulo es «no se menciona».
// SetMembers sustituye a todos los miembros; Add y Remove suman y quitan solo esos.
type ScimGroupInput struct {
	DisplayName *string
	ExternalID  *string
	SetMembers  *[]uuid.UUID
	Add         []uuid.UUID
	Remove      []uuid.UUID
	// Rejected son valores de miembro que no son un id de usuario: se rechazan solos, como un desconocido.
	Rejected []string
	// Invalid es lo que la petición trae y no se puede aplicar (una operación mal formada): las bajas que sí se entienden se
	// aplican y después se devuelve.
	Invalid error
}

const scimMaxGroupName = 100

func groupFilterParams(org uuid.UUID, f ScimGroupFilter) (store.ScimListGroupsParams, bool) {
	p := store.ScimListGroupsParams{OrgID: org, DisplayName: optText(strings.ToLower(strings.TrimSpace(f.DisplayName))), ExternalID: optText(f.ExternalID)}
	if f.ID != "" {
		id, err := uuid.Parse(f.ID)
		if err != nil {
			return p, false
		}
		p.OnlyID = &id
	}
	return p, true
}

// groupsWithMembers completa los miembros de varios equipos con una sola consulta.
func groupsWithMembers(ctx context.Context, q *store.Queries, org uuid.UUID, rows []store.ScimListGroupsRow) ([]ScimGroup, error) {
	out := make([]ScimGroup, 0, len(rows))
	ids := make([]uuid.UUID, 0, len(rows))
	at := map[uuid.UUID]int{}
	for _, r := range rows {
		g := ScimGroup{ID: r.ID, Slug: r.Slug, Name: r.Name, Linked: r.Linked, Created: r.CreatedAt.Time}
		if r.ExternalID != nil {
			g.ExternalID = *r.ExternalID
		}
		at[r.ID] = len(out)
		out = append(out, g)
		ids = append(ids, r.ID)
	}
	if len(ids) == 0 {
		return out, nil
	}
	ms, err := q.ScimGroupMembers(ctx, store.ScimGroupMembersParams{OrgID: org, TeamIds: ids})
	if err != nil {
		return nil, err
	}
	for _, m := range ms {
		g := &out[at[m.TeamID]]
		g.Members = append(g.Members, ScimMember{ID: m.ID, Display: m.DisplayName})
	}
	return out, nil
}

// ScimListGroups lista los equipos con paginación (start desde 1).
func (s *Service) ScimListGroups(ctx context.Context, p ScimPrincipal, f ScimGroupFilter, start, count int) ([]ScimGroup, int, error) {
	params, ok := groupFilterParams(p.Org.ID, f)
	if !ok {
		return nil, 0, nil
	}
	if start < 1 {
		start = 1
	}
	if count < 0 {
		count = 0
	}
	params.Off, params.Lim = int32(start-1), int32(count)
	var out []ScimGroup
	var total int32
	err := s.tx(ctx, &p.Org.ID, func(q *store.Queries) error {
		n, err := q.ScimCountGroups(ctx, store.ScimCountGroupsParams{OrgID: params.OrgID, DisplayName: params.DisplayName, ExternalID: params.ExternalID, OnlyID: params.OnlyID})
		if err != nil {
			return err
		}
		total = n
		if count == 0 {
			return nil
		}
		rows, err := q.ScimListGroups(ctx, params)
		if err != nil {
			return err
		}
		out, err = groupsWithMembers(ctx, q, p.Org.ID, rows)
		return err
	})
	return out, int(total), err
}

// ScimGetGroup devuelve un equipo.
func (s *Service) ScimGetGroup(ctx context.Context, p ScimPrincipal, id uuid.UUID) (ScimGroup, error) {
	var out ScimGroup
	err := s.tx(ctx, &p.Org.ID, func(q *store.Queries) (err error) {
		out, err = scimLoadGroup(ctx, q, p.Org.ID, id)
		return err
	})
	return out, err
}

func scimLoadGroup(ctx context.Context, q *store.Queries, org, id uuid.UUID) (ScimGroup, error) {
	rows, err := q.ScimListGroups(ctx, store.ScimListGroupsParams{OrgID: org, OnlyID: &id, Lim: 1})
	if err != nil {
		return ScimGroup{}, err
	}
	if len(rows) == 0 {
		return ScimGroup{}, errFijo(KindNotFound, textos.OrgFScimNoGroup)
	}
	gs, err := groupsWithMembers(ctx, q, org, rows)
	if err != nil {
		return ScimGroup{}, err
	}
	return gs[0], nil
}

// scimSlug saca el nombre corto de un equipo del displayName.
func scimSlug(name string) string {
	var b strings.Builder
	dash := true
	for _, r := range strings.ToLower(name) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			dash = false
		case !dash:
			b.WriteByte('-')
			dash = true
		}
	}
	s := strings.Trim(b.String(), "-")
	if len(s) > 39 {
		s = strings.Trim(s[:39], "-")
	}
	if s == "" {
		s = "grupo"
	}
	return s
}

func normalizeGroupName(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" || len(v) > scimMaxGroupName {
		return "", errCon1(KindInvalid, textos.OrgFScimNameMax, scimMaxGroupName)
	}
	return v, nil
}

// checkGroupName comprueba que ningún otro equipo tenga ese nombre (el filtro `displayName eq` debe dar uno solo).
func checkGroupName(ctx context.Context, q *store.Queries, org uuid.UUID, name string, self uuid.UUID) error {
	lower := strings.ToLower(name)
	rows, err := q.ScimListGroups(ctx, store.ScimListGroupsParams{OrgID: org, DisplayName: &lower, Lim: 2})
	if err != nil {
		return err
	}
	for _, r := range rows {
		if r.ID != self {
			return errCon1(KindConflict, textos.OrgFScimGroupTaken, name)
		}
	}
	return nil
}

// groupAdds separa quién puede entrar en un grupo. Quien está invitado y no es miembro (del directorio: sin contestar,
// rechazada o vencida) queda pendiente (invited): pasa al equipo cuando entre. Los demás que no son personas miembros activas
// se rechazan uno a uno.
func groupAdds(ctx context.Context, q *store.Queries, org uuid.UUID, ids []uuid.UUID) (ok, invited []uuid.UUID, rejected []string, err error) {
	for _, id := range ids {
		rows, err := q.ScimListUsers(ctx, store.ScimListUsersParams{OrgID: org, OnlyID: &id, Lim: 1})
		if err != nil {
			return nil, nil, nil, err
		}
		if len(rows) > 0 && rows[0].MemberRole != "" && !rows[0].DisabledAt.Valid {
			ok = append(ok, id)
			continue
		}
		waits, err := q.IsInvitedNotMember(ctx, store.IsInvitedNotMemberParams{OrgID: org, UserID: id})
		if err != nil {
			return nil, nil, nil, err
		}
		if waits {
			invited = append(invited, id)
		} else {
			rejected = append(rejected, id.String())
		}
	}
	return ok, invited, rejected, nil
}

func addPending(ctx context.Context, q *store.Queries, org, team uuid.UUID, ids []uuid.UUID) error {
	for _, id := range ids {
		if err := q.AddPendingTeamMember(ctx, store.AddPendingTeamMemberParams{OrgID: org, TeamID: team, UserID: id}); err != nil {
			return err
		}
	}
	return nil
}

// dropPending olvida los pendientes que la petición quita: los de `remove` o, si trae la lista entera, los que no están.
func dropPending(ctx context.Context, q *store.Queries, org, team uuid.UUID, in ScimGroupInput) error {
	// Lo que faltaba de un alta por tandas: una lista entera manda sobre ello; una baja lo saca de ahí.
	if in.SetMembers != nil {
		if err := q.ScimDeleteGroupRest(ctx, store.ScimDeleteGroupRestParams{OrgID: org, TeamID: team}); err != nil {
			return err
		}
	} else if err := dropRest(ctx, q, org, team, in.Remove); err != nil {
		return err
	}
	if in.SetMembers != nil {
		// No nil aunque quede vacía: pgx la mandaría como NULL y no se borraría ninguno (slices.Concat la devuelve nil).
		keep := append([]uuid.UUID{}, *in.SetMembers...)
		keep = append(keep, in.Add...)
		keep = slices.DeleteFunc(keep, func(id uuid.UUID) bool { return slices.Contains(in.Remove, id) })
		return q.KeepPendingTeamMembers(ctx, store.KeepPendingTeamMembersParams{OrgID: org, TeamID: team, Keep: keep})
	}
	for _, id := range in.Remove {
		if err := q.DeletePendingTeamMember(ctx, store.DeletePendingTeamMemberParams{OrgID: org, TeamID: team, UserID: id}); err != nil {
			return err
		}
	}
	return nil
}

// Topes de lo que se repite de una petición en un error y en la auditoría: los valores los elige el proveedor.
const (
	scimRejectedShown  = 10
	scimRejectedLogged = 50
	scimRejectedLen    = 64
)

func clipValues(values []string) []string {
	out := make([]string, len(values))
	for i, v := range values {
		if r := []rune(v); len(r) > scimRejectedLen {
			v = string(r[:scimRejectedLen]) + "…"
		}
		out[i] = v
	}
	return out
}

// auditRejected deja ver a la administración a quién no se pudo poner en el grupo.
func auditRejected(ctx context.Context, q *store.Queries, p ScimPrincipal, team string, rejected []string) error {
	if len(rejected) == 0 {
		return nil
	}
	return audit.Write(ctx, q, p.event(audit.ScimGroupReject, "team", team, map[string]any{
		"rechazados": rejected[:min(len(rejected), scimRejectedLogged)], "total": len(rejected)}))
}

// rejectedMembers es la respuesta a un cambio de grupo del que quedaron miembros fuera y todo lo demás se aplicó.
func rejectedMembers(rejected []string) error {
	shown := strings.Join(rejected[:min(len(rejected), scimRejectedShown)], ", ")
	extra := len(rejected) - scimRejectedShown
	return errVisto(KindInvalid, func(ctx context.Context) string {
		list := shown
		if extra > 0 {
			list += textos.OrgFScimMore.T(ctx, extra)
		}
		return textos.OrgFScimRejected.T(ctx, list)
	})
}

// groupChanges calcula el conjunto de miembros que pide in y devuelve las diferencias con el que hay.
func groupChanges(cur []ScimMember, in ScimGroupInput) (add, remove []uuid.UUID) {
	have := map[uuid.UUID]bool{}
	for _, m := range cur {
		have[m.ID] = true
	}
	want := map[uuid.UUID]bool{}
	if in.SetMembers != nil {
		for _, m := range *in.SetMembers {
			want[m] = true
		}
	} else {
		for m := range have {
			want[m] = true
		}
	}
	for _, m := range in.Add {
		want[m] = true
	}
	for _, m := range in.Remove {
		delete(want, m)
	}
	for m := range want {
		if !have[m] {
			add = append(add, m)
		}
	}
	for m := range have {
		if !want[m] {
			remove = append(remove, m)
		}
	}
	// El orden fijo: lo que se rechaza se enseña igual en cada reintento.
	byID := func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) }
	slices.SortFunc(add, byID)
	slices.SortFunc(remove, byID)
	return add, remove
}

// scimTurns ordena dentro del proceso los cambios de grupo de cada organización. Entre procesos (al actualizar jighub hay dos
// a la vez) los ordena el cerrojo de PostgreSQL.
var scimTurns sync.Map // organización → chan struct{} de un hueco

// scimTurnSlots limita cuántos cambios de grupo (cada uno de una organización) tienen cerrojo a la vez en el proceso: pueden
// durar minutos y los cerrojos a la vez son pocos (package candado), que también los piden unir y subir propuestas.
var scimTurnSlots sync.Map // *pgxpool.Pool → chan struct{}

// scimSlots es un tercio de los cerrojos de turno que admite el proceso (un cuarto del pool), y uno como poco: con el pool por
// omisión caben dos organizaciones a la vez y un cambio largo de una no frena los de las demás.
func scimSlots(maxConns int32) int { return max(1, int(maxConns)/12) }

const (
	// scimBudget es cuánto puede seguir un alta o un cambio de grupo aunque el proveedor deje de esperar. Cuenta desde que tiene el
	// turno: la espera no lo gasta.
	scimBudget      = 10 * time.Minute
	scimUndoTimeout = 30 * time.Second
)

// scimGoesOn es el contexto de lo que no se corta porque el proveedor se canse de esperar: con su propio plazo.
func scimGoesOn(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), scimBudget)
}

// inGroupTurn corre fn sin ningún otro alta o cambio de grupo de la organización a la vez: un alta de miles va por varias
// transacciones, y una retirada que llegara entre dos quedaría deshecha. Dentro del proceso entran por orden de llegada (un
// canal sirve a quienes esperan en ese orden). Espera mientras viva ctx.
func (s *Service) inGroupTurn(ctx context.Context, org uuid.UUID, fn func() error) error {
	v, _ := scimTurns.LoadOrStore(org, make(chan struct{}, 1))
	turn := v.(chan struct{})
	select {
	case turn <- struct{}{}:
		defer func() { <-turn }()
	case <-ctx.Done():
		return ctx.Err()
	}
	// Después del de la organización: quien espera a la suya no ocupa hueco.
	w, ok := scimTurnSlots.Load(s.pool)
	if !ok {
		w, _ = scimTurnSlots.LoadOrStore(s.pool, make(chan struct{}, scimSlots(s.pool.Config().MaxConns)))
	}
	slots := w.(chan struct{})
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	case <-ctx.Done():
		return ctx.Err()
	}
	return candado.EnTurno(ctx, s.pool, "jighub:scim-grupos:"+org.String(), func(context.Context) error { return fn() })
}

// scimBatch es cuántas cuentas entran en un grupo por transacción. Cada una es un cerrojo en la tabla de cerrojos de
// PostgreSQL, que es finita y de todos: un grupo de miles en una sola la llena.
const scimBatch = 500

// batches parte ids, sin repetir y en orden fijo, en tandas de scimBatch. Siempre hay al menos una, para que el resto del cambio
// tenga su transacción aunque no entre nadie.
func batches(ids []uuid.UUID) [][]uuid.UUID {
	ids = sortedIDs(ids)
	var out [][]uuid.UUID
	for len(ids) > scimBatch {
		out, ids = append(out, ids[:scimBatch]), ids[scimBatch:]
	}
	return append(out, ids)
}

// addMembers mete en el equipo a quienes de ids siguen pudiendo entrar y deja pendientes a quienes están invitados. Devuelve
// cuántos metió y a quién dejó fuera (dejó de poder entrar desde que se miró): quien llama lo audita. La transacción tiene el
// cerrojo de esas cuentas: no se llama con ninguna otra.
func addMembers(ctx context.Context, q *store.Queries, org, team uuid.UUID, ids []uuid.UUID) (int, []string, error) {
	ok, invited, rejected, err := groupAdds(ctx, q, org, ids)
	if err != nil {
		return 0, nil, err
	}
	for _, m := range ok {
		if err := q.AddDirectoryTeamMember(ctx, store.AddDirectoryTeamMemberParams{TeamID: team, OrgID: org, UserID: m}); err != nil {
			return 0, nil, err
		}
	}
	return len(ok), rejected, addPending(ctx, q, org, team, invited)
}

// addRest mete las tandas que no fueron en la primera transacción del cambio, cada una en la suya, y deja en out el grupo como
// quedó. Devuelve a quién dejó fuera. Si una tanda falla, repetir un cambio completa el resto (meter a quien ya está no hace
// nada); un alta a medias se deshace (undoGroup) o la completa el alta repetida (ScimUnfinishedGroup).
func (s *Service) addRest(ctx context.Context, p ScimPrincipal, team uuid.UUID, rest [][]uuid.UUID, out *ScimGroup) (gone []string, err error) {
	for i, batch := range rest {
		err := s.scimLocked(ctx, p, false, batch, func(ctx context.Context, q *store.Queries) error {
			cur, err := scimLoadGroup(ctx, q, p.Org.ID, team) // que no lo hayan borrado entre una tanda y otra
			if err != nil {
				return err
			}
			added, left, err := addMembers(ctx, q, p.Org.ID, team, batch)
			if err != nil {
				return err
			}
			if err := dropRest(ctx, q, p.Org.ID, team, batch); err != nil {
				return err
			}
			gone = append(gone, left...)
			if err := auditRejected(ctx, q, p, cur.Slug, left); err != nil {
				return err
			}
			if added > 0 {
				if err := audit.Write(ctx, q, p.event(audit.ScimGroupUpdate, "team", cur.Slug, map[string]any{"miembros_añadidos": added})); err != nil { // idioma: no, auditoría
					return err
				}
			}
			if i == len(rest)-1 {
				if err := q.ScimSetGroupComplete(ctx, store.ScimSetGroupCompleteParams{Complete: true, OrgID: p.Org.ID, TeamID: team}); err != nil {
					return err
				}
				*out, err = scimLoadGroup(ctx, q, p.Org.ID, team)
			}
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	return gone, nil
}

// undoGroup borra el grupo cuya alta quedó a medias: el proveedor recibe un error y no su id, así que al repetir toparía con él
// (409) sin poder seguir. No depende del plazo de la petición ni de que el token siga vivo: solo deshace lo que ella creó.
func (s *Service) undoGroup(ctx context.Context, p ScimPrincipal, team uuid.UUID, slug string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), scimUndoTimeout)
	defer cancel()
	return s.txIn(ctx, &p.Org.ID, func(ctx context.Context, q *store.Queries) error {
		if err := LockAccess(ctx, q, []uuid.UUID{p.Org.ID}, nil); err != nil {
			return err
		}
		if n, err := q.DeleteTeam(ctx, store.DeleteTeamParams{ID: team, OrgID: p.Org.ID}); err != nil || n == 0 {
			return err
		}
		return audit.Write(ctx, q, p.event(audit.ScimGroupDelete, "team", slug, map[string]any{"motivo": "alta a medias"}))
	})
}

// ScimCreateGroup crea un equipo. Si el nombre corto ya existe es un conflicto (409).
func (s *Service) ScimCreateGroup(ctx context.Context, p ScimPrincipal, in ScimGroupInput) (out ScimGroup, err error) {
	err = s.inGroupTurn(ctx, p.Org.ID, func() error {
		out, err = s.createGroup(ctx, p, in)
		return err
	})
	return out, err
}

func (s *Service) createGroup(ctx context.Context, p ScimPrincipal, in ScimGroupInput) (ScimGroup, error) {
	if in.DisplayName == nil {
		return ScimGroup{}, errFijo(KindInvalid, textos.OrgFScimNameRequired)
	}
	name, err := normalizeGroupName(*in.DisplayName)
	if err != nil {
		return ScimGroup{}, err
	}
	external := ""
	if in.ExternalID != nil {
		if external, err = normalizeExternalID(*in.ExternalID); err != nil {
			return ScimGroup{}, err
		}
	}
	slug := scimSlug(name)
	if !teamRe.MatchString(slug) {
		return ScimGroup{}, errCon1(KindInvalid, textos.OrgFScimNoSlug, name)
	}
	var members []uuid.UUID
	if in.SetMembers != nil {
		members = *in.SetMembers
	}
	// Antes de tomar ningún cerrojo se mira quién puede entrar o quedar pendiente: solo esas cuentas se bloquean, por tandas.
	var joins []uuid.UUID
	var unknown []string
	if err := s.txIn(ctx, &p.Org.ID, func(ctx context.Context, q *store.Queries) error {
		ok, invited, rejected, err := groupAdds(ctx, q, p.Org.ID, members)
		joins, unknown = append(ok, invited...), rejected
		return err
	}); err != nil {
		return ScimGroup{}, err
	}
	parts := batches(joins)
	var out ScimGroup
	var resumed bool // completa un alta que se cortó a medias
	// El cerrojo de cada cuenta que entra, antes que el de la organización. Sin él, guardar a alguien que se está borrando y su
	// borrado se esperan el uno al otro.
	err = s.scimLocked(ctx, p, false, parts[0], func(ctx context.Context, q *store.Queries) error {
		// Si el proceso murió entre dos tandas, el grupo quedó marcado como sin terminar y el proveedor, sin su id: repetir el
		// alta lo completa. Con el turno de la organización, nadie más lo está creando.
		team, err := q.ScimUnfinishedGroup(ctx, store.ScimUnfinishedGroupParams{OrgID: p.Org.ID, Name: name, ExternalID: external})
		resumed = err == nil
		switch {
		case resumed: // quien el alta repetida ya no nombra, fuera
			if _, _, err := dropMembers(ctx, q, p, team, ScimGroupInput{SetMembers: &members}); err != nil {
				return err
			}
		case errors.Is(err, pgx.ErrNoRows):
			if team, err = newGroupTeam(ctx, q, p.Org.ID, name, slug, external); err != nil {
				return err
			}
		default:
			return err
		}
		added, left, err := addMembers(ctx, q, p.Org.ID, team, parts[0])
		if err != nil {
			return err
		}
		if err := q.ScimUpsertTeamLink(ctx, store.ScimUpsertTeamLinkParams{OrgID: p.Org.ID, TeamID: &team, ExternalID: optText(external), ScimCreated: true}); err != nil {
			return err
		}
		// Lo que queda para las tandas siguientes se anota aquí: si el alta se corta, la cola la completa (scim_resto.go).
		if err := saveGroupRest(ctx, q, p, team, parts[1:]); err != nil {
			return err
		}
		// Con más tandas, el grupo queda sin terminar hasta que entre la última (addRest).
		if err := q.ScimSetGroupComplete(ctx, store.ScimSetGroupCompleteParams{Complete: len(parts) == 1, OrgID: p.Org.ID, TeamID: team}); err != nil {
			return err
		}
		if err := audit.Write(ctx, q, p.event(audit.ScimGroupCreate, "team", slug, map[string]any{"nombre": name, "external_id": external, "miembros": added})); err != nil {
			return err
		}
		// El alta contesta bien aunque alguno quede fuera: con un error, el proveedor se quedaría sin el id del grupo creado.
		if err := auditRejected(ctx, q, p, slug, slices.Concat(clipValues(in.Rejected), unknown, left)); err != nil {
			return err
		}
		out, err = scimLoadGroup(ctx, q, p.Org.ID, team)
		return err
	})
	if isUnique(err) {
		return ScimGroup{}, errFijo(KindConflict, textos.OrgFScimTeamOrExternal)
	}
	if err != nil {
		return ScimGroup{}, err
	}
	team, made := out.ID, out.Slug
	// Ya creado, se termina aunque el proveedor deje de esperar: cortado por su plazo, un alta que tarde más que él se crearía y
	// se borraría en cada reintento. Así queda hecha, y al repetir el proveedor la encuentra.
	rest, cancel := scimGoesOn(ctx)
	defer cancel()
	if _, err := s.addRest(rest, p, team, parts[1:], &out); err != nil {
		// El que ya estaba de un alta cortada no se borra (pudo recibir accesos entretanto): sigue sin terminar.
		if !resumed {
			err = errors.Join(err, s.undoGroup(ctx, p, team, made))
		}
		return ScimGroup{}, err
	}
	return out, nil
}

// newGroupTeam crea el equipo de un alta, si no choca con ningún otro.
func newGroupTeam(ctx context.Context, q *store.Queries, org uuid.UUID, name, slug, external string) (uuid.UUID, error) {
	if err := checkGroupName(ctx, q, org, name, uuid.Nil); err != nil {
		return uuid.Nil, err
	}
	if external != "" {
		rows, err := q.ScimListGroups(ctx, store.ScimListGroupsParams{OrgID: org, ExternalID: &external, Lim: 1})
		if err != nil {
			return uuid.Nil, err
		}
		if len(rows) > 0 {
			return uuid.Nil, errCon1(KindConflict, textos.OrgFScimExternalTaken, external)
		}
	}
	if _, err := q.GetTeamBySlug(ctx, store.GetTeamBySlugParams{OrgID: org, Slug: slug}); err == nil {
		return uuid.Nil, errCon1(KindConflict, textos.OrgFScimTeamTaken, slug)
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, err
	}
	t, err := q.CreateTeam(ctx, store.CreateTeamParams{OrgID: org, Slug: slug, Name: name})
	return t.ID, err
}

// ScimUpdateGroup aplica un PUT o un PATCH ya interpretado: nombre, externalId y miembros. Lo que no se menciona no cambia.
//
// Va en dos pasos. Primero las bajas, que quedan hechas aunque falle cualquier otra cosa de la petición: RFC 7644 §3.5.2 pide
// que un PATCH sea atómico, y aquí no lo es a propósito, porque dejar con acceso a quien el proveedor quitó es peor. Después
// el resto, todo o nada salvo los miembros que no pueden entrar, que se rechazan uno a uno. Si entran más de scimBatch, los que
// pasan de ahí van en transacciones aparte (addRest).
func (s *Service) ScimUpdateGroup(ctx context.Context, p ScimPrincipal, id uuid.UUID, in ScimGroupInput) (out ScimGroup, err error) {
	// Las bajas no esperan el turno: detrás de un alta larga, el proveedor se cansaría y quien salió conservaría el acceso. El
	// cambio las repite ya con el turno, por si el que iba delante volvió a meter a alguien, y sigue aunque nadie lo espere.
	if err := s.scimLocked(ctx, p, false, nil, func(ctx context.Context, q *store.Queries) error {
		_, _, err := dropMembers(ctx, q, p, id, in)
		return err
	}); err != nil {
		return ScimGroup{}, err
	}
	stays := context.WithoutCancel(ctx) // sin plazo: la repetición de las bajas tiene que llegar, se tarde lo que se tarde
	err = s.inGroupTurn(stays, p.Org.ID, func() error {
		out, err = s.updateGroup(stays, p, id, in)
		return err
	})
	return out, err
}

// dropMembers quita del grupo a quien el cambio quita y olvida sus pendientes; repetirlo no hace nada más. Devuelve el grupo como
// estaba y a quién pide sumar.
func dropMembers(ctx context.Context, q *store.Queries, p ScimPrincipal, id uuid.UUID, in ScimGroupInput) (cur ScimGroup, add []uuid.UUID, err error) {
	cur, err = scimLoadGroup(ctx, q, p.Org.ID, id)
	if err != nil {
		return cur, nil, err
	}
	add, remove := groupChanges(cur.Members, in)
	for _, m := range remove {
		if _, err := q.RemoveTeamMember(ctx, store.RemoveTeamMemberParams{TeamID: id, UserID: m}); err != nil {
			return cur, nil, err
		}
	}
	if len(remove) > 0 {
		if err := audit.Write(ctx, q, p.event(audit.ScimGroupUpdate, "team", cur.Slug, map[string]any{"miembros_quitados": len(remove)})); err != nil {
			return cur, nil, err
		}
	}
	return cur, add, dropPending(ctx, q, p.Org.ID, id, in)
}

func (s *Service) updateGroup(ctx context.Context, p ScimPrincipal, id uuid.UUID, in ScimGroupInput) (ScimGroup, error) {
	var rejected []string
	var adds []uuid.UUID // quienes reciben en el segundo paso: solo los que aún no están en el grupo
	// Cada paso con su plazo: lo que tarde el primero, que repite las bajas, no se lo quita a las altas.
	first, done := scimGoesOn(ctx)
	defer done()
	err := s.scimLocked(first, p, false, nil, func(ctx context.Context, q *store.Queries) error {
		cur, add, err := dropMembers(ctx, q, p, id, in)
		if err != nil {
			return err
		}
		// Quien cambia el grupo ya tiene su id: un alta cortada deja de esperar que la repitan.
		if err := q.ScimSetGroupComplete(ctx, store.ScimSetGroupCompleteParams{Complete: true, OrgID: p.Org.ID, TeamID: id}); err != nil {
			return err
		}
		// Lo que el directorio nombra es suyo aunque ya estuviera puesto a mano: desde aquí la web no lo quita.
		listed := slices.Clone(in.Add)
		if in.SetMembers != nil {
			listed = append(listed, *in.SetMembers...)
		}
		listed = slices.DeleteFunc(listed, func(m uuid.UUID) bool { return slices.Contains(in.Remove, m) })
		if err := q.MarkTeamMembersFromDirectory(ctx, store.MarkTeamMembersFromDirectoryParams{TeamID: id, Ids: listed}); err != nil {
			return err
		}
		ok, invited, unknown, err := groupAdds(ctx, q, p.Org.ID, add)
		if err != nil {
			return err
		}
		adds = append(ok, invited...)
		rejected = append(clipValues(in.Rejected), unknown...)
		return auditRejected(ctx, q, p, cur.Slug, rejected)
	})
	if err != nil {
		return ScimGroup{}, err
	}
	if in.Invalid != nil {
		return ScimGroup{}, in.Invalid
	}
	parts := batches(adds)
	var out ScimGroup
	// El cerrojo de cada cuenta que entra, antes que el de la organización (como en el alta del grupo). Solo entran las que se
	// bloquean: lo que el cambio pida de más porque el grupo varió entre un paso y otro no se suma sin cerrojo.
	adding, cancel := scimGoesOn(ctx)
	defer cancel()
	err = s.scimLocked(adding, p, false, parts[0], func(ctx context.Context, q *store.Queries) error {
		cur, err := scimLoadGroup(ctx, q, p.Org.ID, id)
		if err != nil {
			return err
		}
		changed := map[string]any{}
		if in.DisplayName != nil {
			name, err := normalizeGroupName(*in.DisplayName)
			if err != nil {
				return err
			}
			if name != cur.Name {
				if err := checkGroupName(ctx, q, p.Org.ID, name, id); err != nil {
					return err
				}
				if err := q.ScimRenameTeam(ctx, store.ScimRenameTeamParams{ID: id, OrgID: p.Org.ID, Name: name}); err != nil {
					return err
				}
				changed["nombre_antes"], changed["nombre"] = cur.Name, name
			}
		}
		linkNeeded := false
		external := cur.ExternalID
		if in.ExternalID != nil {
			if external, err = normalizeExternalID(*in.ExternalID); err != nil {
				return err
			}
			if external != cur.ExternalID {
				linkNeeded = true
				changed["external_id"] = external
			}
		}
		// Conectar al proveedor un equipo que cuelga de otro (enlazarlo o meterle gente) reparte lo heredado: antes lo permite
		// un dueño (AllowProviderFill). Las bajas ya entraron en la transacción anterior.
		joining := len(parts[0]) > 0
		if !cur.Linked && (joining || linkNeeded) {
			t, err := q.GetTeam(ctx, id)
			if err != nil {
				return err
			}
			if t.ParentTeamID != nil {
				return errProviderBlocked
			}
		}
		added, left, err := addMembers(ctx, q, p.Org.ID, id, parts[0])
		if err != nil {
			return err
		}
		rejected = append(rejected, left...)
		if err := auditRejected(ctx, q, p, cur.Slug, left); err != nil {
			return err
		}
		if added > 0 {
			changed["miembros_añadidos"] = added // idioma: no, auditoría
		}
		// Meter gente ya conecta el equipo, aunque el proveedor no mande externalId: desde ahí, ponerle un padre pide dueño.
		if linkNeeded || (joining && !cur.Linked) {
			if err := q.ScimUpsertTeamLink(ctx, store.ScimUpsertTeamLinkParams{OrgID: p.Org.ID, TeamID: &id, ExternalID: optText(external), ScimCreated: false}); err != nil {
				return err
			}
		}
		if len(changed) > 0 {
			if err := audit.Write(ctx, q, p.event(audit.ScimGroupUpdate, "team", cur.Slug, changed)); err != nil {
				return err
			}
		}
		out, err = scimLoadGroup(ctx, q, p.Org.ID, id)
		return err
	})
	if isUnique(err) {
		return ScimGroup{}, errFijo(KindConflict, textos.OrgFScimTeamOrExternal)
	}
	if errors.Is(err, errProviderBlocked) {
		// En su propia transacción: la del cambio se deshizo entera.
		if werr := s.scimLocked(adding, p, false, nil, func(ctx context.Context, q *store.Queries) error {
			cur, err := scimLoadGroup(ctx, q, p.Org.ID, id)
			if err != nil {
				return err
			}
			ev := p.event(audit.ScimGroupReject, "team", cur.Slug, map[string]any{"motivo": "cuelga de otro equipo y ningún dueño permitió llenarlo"}) // idioma: no, auditoría
			ev.Result = audit.Denied                                                                                                                   // no se aplicó (403)
			return audit.Write(ctx, q, ev)
		}); werr != nil {
			return ScimGroup{}, werr
		}
	}
	if err == nil {
		var left []string
		left, err = s.addRest(adding, p, id, parts[1:], &out)
		rejected = append(rejected, left...)
	}
	if err == nil && len(rejected) > 0 {
		return ScimGroup{}, rejectedMembers(rejected)
	}
	return out, err
}

// ScimDeleteGroup borra un equipo (y con él los accesos a proyectos que daba). No espera el turno: cada tanda en curso mira,
// con el cerrojo de la organización, que el equipo siga ahí.
func (s *Service) ScimDeleteGroup(ctx context.Context, p ScimPrincipal, id uuid.UUID) error {
	// Sin cuentas que reciban: borrar no inserta filas que apunten a ellas, así que no tiene que tomar sus cerrojos.
	return s.scimLocked(ctx, p, false, nil, func(ctx context.Context, q *store.Queries) error {
		cur, err := scimLoadGroup(ctx, q, p.Org.ID, id)
		if err != nil {
			return err
		}
		children, err := childSlugs(ctx, q, p.Org.ID, id)
		if err != nil {
			return err
		}
		if _, err := q.DeleteTeam(ctx, store.DeleteTeamParams{ID: id, OrgID: p.Org.ID}); err != nil {
			return err
		}
		return audit.Write(ctx, q, p.event(audit.ScimGroupDelete, "team", cur.Slug, withOrphans(map[string]any{"nombre": cur.Name, "miembros": len(cur.Members)}, children)))
	})
}
