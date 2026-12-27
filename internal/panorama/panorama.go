// Package panorama dice cómo va cada proyecto de una organización, una fila por proyecto, para quien lleva muchos proyectos y
// agentes: tronco, incidente y quién lo tiene, agentes trabajando y atascados, la cola, lo que espera a una persona y el gasto
// declarado, con lo que pide atención arriba. Lo usan /orgs/{org}/enjambre y GET /api/v1/orgs/{org}/swarm. El detalle de cada
// cosa sigue en el enjambre de su proyecto (internal/vistazo).
//
// Solo salen los proyectos de los que quien mira es miembro (authz.Member): todo esto es de miembros. Ser dueño de la
// organización no añade ninguno que hoy no vea. Las tareas por aprobar y las aportaciones retenidas solo se cuentan a quien
// mantiene el proyecto (authz.MaintainsAmong), como en «Lo que espera de mí».
//
// Lo que es de jig no se pregunta aquí proyecto por proyecto: el vigilante (internal/live) deja en project_now lo que acaba de
// leer (Save). Lo demás son consultas que piden todos los proyectos de una vez.
package panorama

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/authz"
	"jighub/internal/deployments"
	"jighub/internal/incidentes"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/vistazo"
)

const (
	// Fresh es cuánto vale una lectura de jig: pasado, de ese proyecto no se dice ni tronco ni agentes.
	Fresh = 15 * time.Minute
	// rewrite es cada cuánto se reescribe una lectura sin cambios, para que se note que sigue viva.
	rewrite  = 5 * time.Minute
	maxNames = 5
)

// Cómo está el tronco principal.
const (
	Red        = "red"        // hay un incidente abierto
	Green      = "green"      // sin incidente y con @verde
	Unverified = "unverified" // sin incidente y nada probado en verde
	Unknown    = "unknown"    // sin lectura reciente de jig
)

// Project es la fila de un proyecto.
type Project struct {
	ID        uuid.UUID
	Org, Slug string

	Trunk    string // Red, Green, Unverified o Unknown
	Green    uint64 // @verde; 0 si no hay
	RedSince time.Time
	Incident int64  // el incidente abierto; 0 si no hay o no se sabe cuál
	Owner    string // quién lo tiene; vacío: nadie
	// OwnerQuiet: la toma lleva más del plazo sin señales y otro puede relevarla.
	OwnerQuiet bool
	ReadAt     time.Time // cuándo se leyó de jig; cero si nunca

	Agents      int // carpetas ocupadas con señal
	Idle        int // ocupadas, paradas o sin latido
	StuckAgents []string
	SaysStuck   int // cuántos dicen de sí que están atascados (StuckAgents nombra los primeros)
	Halted      bool

	Taken, Free, Exhausted, Changed int // la cola de agentes
	Paused                          bool

	Questions, Blocked, Approvals, Held, Deployments, Budgets int
	// Scripts son las tareas que no corren hasta que alguien las apruebe y Posts las aportaciones retenidas por moderación.
	// Para quien no mantiene el proyecto son cero.
	Scripts, Posts int

	TokensToday, TokensWeek int64
}

// Path es «organización/proyecto».
func (p Project) Path() string { return p.Org + "/" + p.Slug }

// Waiting es cuántas cosas del proyecto esperan a una persona.
func (p Project) Waiting() int {
	return p.Questions + p.Approvals + p.Held + p.Deployments + p.Budgets + p.Scripts + p.Posts + p.Exhausted + p.Changed
}

// Stuck es cuántos agentes están atascados: parados, sin latido o porque lo dicen.
func (p Project) Stuck() int { return p.Idle + p.SaysStuck }

// Los niveles de atención, de más a menos urgente.
const (
	rankRedAlone = iota
	rankRed
	rankWaiting
	rankStuck
	rankStopped
	rankUnknown
	rankBusy
	rankQuiet
)

func (p Project) rank() int {
	switch {
	case p.Trunk == Red && (p.Owner == "" || p.OwnerQuiet):
		return rankRedAlone
	case p.Trunk == Red:
		return rankRed
	case p.Waiting() > 0:
		return rankWaiting
	case p.Stuck() > 0:
		return rankStuck
	case p.Halted || p.Paused:
		return rankStopped
	case p.Trunk == Unknown:
		return rankUnknown
	case p.Agents > 0 || p.Taken+p.Free > 0:
		return rankBusy
	}
	return rankQuiet
}

// Attention dice si la fila pide que alguien mire: rojo, algo esperando, agentes atascados, parado o pausado.
func (p Project) Attention() bool { return p.rank() <= rankStopped }

// Sort pone arriba lo que pide atención.
func Sort(ps []Project) {
	slices.SortStableFunc(ps, func(a, b Project) int {
		return cmp.Or(cmp.Compare(a.rank(), b.rank()), cmp.Compare(b.Waiting(), a.Waiting()), cmp.Compare(b.Stuck(), a.Stuck()),
			a.RedSince.Compare(b.RedSince), strings.Compare(a.Slug, b.Slug))
	})
}

// Report es la organización vista por alguien.
type Report struct {
	Projects []Project
	// Others son los proyectos que quien mira ve y de los que no es miembro: no salen.
	Others int
}

// Attention es cuántas filas piden que alguien mire.
func (r Report) Attention() int {
	n := 0
	for _, p := range r.Projects {
		if p.Attention() {
			n++
		}
	}
	return n
}

// Load arma el informe de la organización para actor. Quien llama ya decidió que la organización se ve. Sin los archivados.
func Load(ctx context.Context, pool *pgxpool.Pool, az *authz.Authorizer, actor authz.Actor, org store.Organization, now time.Time) (Report, error) {
	visible, err := az.VisibleProjects(ctx, actor)
	if err != nil {
		return Report{}, fmt.Errorf("panorama: proyectos: %w", err)
	}
	var mine []store.Project
	for _, p := range visible {
		if p.OrgID == org.ID && !p.ArchivedAt.Valid {
			mine = append(mine, p)
		}
	}
	members, err := membersOf(ctx, pool, az, actor, org.ID, mine)
	if err != nil {
		return Report{}, fmt.Errorf("panorama: miembros: %w", err)
	}
	rep := Report{Others: len(mine) - len(members), Projects: make([]Project, 0, len(members))}
	if len(members) == 0 {
		return rep, nil
	}
	ids := make([]uuid.UUID, len(members))
	at := make(map[uuid.UUID]int, len(members))
	for i, p := range members {
		ids[i], at[p.ID] = p.ID, i
		rep.Projects = append(rep.Projects, Project{ID: p.ID, Org: org.Slug, Slug: p.Slug, Trunk: Unknown})
	}
	decides, err := az.MaintainsAmong(ctx, actor, org.ID, members, func(account uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]bool, error) {
		return maintained(ctx, pool, account, ids)
	})
	if err != nil {
		return Report{}, fmt.Errorf("panorama: quién decide: %w", err) // idioma: no: registro y motivo interno de RLS
	}
	if err := fill(ctx, pool, rep.Projects, members, ids, at, decides, now); err != nil {
		return Report{}, fmt.Errorf("panorama: %w", err)
	}
	Sort(rep.Projects)
	return rep, nil
}

// membersOf son, de los proyectos que actor ve, aquellos de los que es miembro.
func membersOf(ctx context.Context, pool *pgxpool.Pool, az *authz.Authorizer, actor authz.Actor, org uuid.UUID, seen []store.Project) ([]store.Project, error) {
	needs, ok, err := az.MemberNeeds(ctx, actor, org)
	if err != nil || !ok || len(seen) == 0 {
		return nil, err
	}
	if len(needs) == 0 {
		return seen, nil
	}
	ids := make([]uuid.UUID, len(seen))
	for i, p := range seen {
		ids[i] = p.ID
	}
	var project, user uuid.UUID
	has := map[uuid.UUID]int{}
	err = each(ctx, pool, `SELECT pr.project_id, pr.user_id FROM project_roles_live pr WHERE pr.project_id = ANY($1) AND pr.user_id = ANY($2)
		UNION
		SELECT pr.project_id, tm.user_id FROM project_roles_live pr JOIN team_reach tm ON tm.team_id = pr.team_id
		WHERE pr.project_id = ANY($1) AND tm.user_id = ANY($2)`,
		[]any{ids, needs}, []any{&project, &user}, func() { has[project]++ })
	if err != nil {
		return nil, err
	}
	var out []store.Project
	for _, p := range seen {
		if has[p.ID] == len(needs) {
			out = append(out, p)
		}
	}
	return out, nil
}

// maintained son los proyectos en que la cuenta tiene un rol propio de mantenedor o más, directo o por equipo.
func maintained(ctx context.Context, pool *pgxpool.Pool, account uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]bool, error) {
	var project uuid.UUID
	out := map[uuid.UUID]bool{}
	err := each(ctx, pool, `SELECT pr.project_id FROM project_roles_live pr WHERE pr.project_id = ANY($1) AND pr.user_id = $2 AND pr.role = ANY($3)
		UNION
		SELECT pr.project_id FROM project_roles_live pr JOIN team_reach tm ON tm.team_id = pr.team_id
		WHERE pr.project_id = ANY($1) AND tm.user_id = $2 AND pr.role = ANY($3)`,
		[]any{ids, account, []string{string(authz.RoleMaintainer), string(authz.RoleOwner)}}, []any{&project}, func() { out[project] = true })
	return out, err
}

func each(ctx context.Context, pool *pgxpool.Pool, sql string, args, into []any, row func()) error {
	rows, err := pool.Query(ctx, sql, args...)
	if err != nil {
		return err
	}
	_, err = pgx.ForEachRow(rows, into, func() error {
		row()
		return nil
	})
	return err
}

// fill pone en out lo de cada proyecto; at dice la posición de cada id en out y en projects, y decides cuáles mantiene quien
// mira.
func fill(ctx context.Context, pool *pgxpool.Pool, out []Project, projects []store.Project, ids []uuid.UUID, at map[uuid.UUID]int,
	decides map[uuid.UUID]bool, now time.Time) error {
	var id uuid.UUID

	var red bool
	var incident, green *int64
	var redSince *time.Time
	var busy, idle, approvals, held, scripts int
	var readAt time.Time
	err := each(ctx, pool, `SELECT project_id, red, incident_id, red_since, green, busy, idle, approvals, held, scripts, read_at
		FROM project_now WHERE project_id = ANY($1)`, []any{ids},
		[]any{&id, &red, &incident, &redSince, &green, &busy, &idle, &approvals, &held, &scripts, &readAt}, func() {
			i := at[id]
			p := &out[i]
			p.ReadAt = readAt
			// Una lectura vieja, o la de un nombre que ya no es de jig, no dice nada: mejor «sin datos» que un verde de ayer.
			if now.Sub(readAt) > Fresh || projects[i].JigdUnlinkedName != nil {
				return
			}
			p.Agents, p.Idle, p.Approvals, p.Held = busy, idle, approvals, held
			if decides[id] {
				p.Scripts = scripts
			}
			if green != nil {
				p.Green = uint64(*green)
			}
			switch {
			case red:
				p.Trunk = Red
				if incident != nil {
					p.Incident = *incident
				}
				if redSince != nil {
					p.RedSince = *redSince
				}
			case green != nil:
				p.Trunk = Green
			default:
				p.Trunk = Unverified
			}
		})
	if err != nil {
		return fmt.Errorf("lecturas de jig: %w", err) // idioma: no: registro y motivo interno de RLS
	}

	var handle string
	var seen time.Time
	err = each(ctx, pool, `SELECT o.project_id, u.handle::text, o.renewed_at FROM incident_owners o
		JOIN project_now n ON n.project_id = o.project_id AND n.incident_id = o.incident_id
		JOIN users u ON u.id = o.user_id
		WHERE o.project_id = ANY($1) AND o.trunk = ''`, []any{ids}, []any{&id, &handle, &seen}, func() {
		if p := &out[at[id]]; p.Trunk == Red {
			p.Owner, p.OwnerQuiet = handle, incidentes.Caducada(seen, now)
		}
	})
	if err != nil {
		return fmt.Errorf("quién tiene los incidentes: %w", err) // idioma: no: registro y motivo interno de RLS
	}

	var count int
	var names []string
	err = each(ctx, pool, `SELECT project_id, count(*)::int, (array_agg(agent ORDER BY stuck_since, agent))[1:$3]
		FROM agent_progress WHERE project_id = ANY($1) AND stuck AND expires_at > $2 GROUP BY project_id`,
		[]any{ids, now, maxNames}, []any{&id, &count, &names}, func() {
			p := &out[at[id]]
			p.SaysStuck, p.StuckAgents = count, slices.Clone(names)
		})
	if err != nil {
		return fmt.Errorf("lo que dicen los agentes: %w", err) // idioma: no: registro y motivo interno de RLS
	}

	err = each(ctx, pool, `SELECT project_id FROM project_halts WHERE project_id = ANY($1)`, []any{ids}, []any{&id}, func() {
		out[at[id]].Halted = true
	})
	if err != nil {
		return fmt.Errorf("enjambres parados: %w", err)
	}

	// La cola y las preguntas van con la sección Issues: apagada, no se dicen.
	on := func(id uuid.UUID) bool { return !secciones.Off(projects[at[id]], secciones.Issues) }

	var taken, free, exhausted, changed int
	err = each(ctx, pool, `SELECT q.project_id,
			count(*) FILTER (WHERE q.holder <> '' AND q.expires_at > $2)::int,
			count(*) FILTER (WHERE (q.holder = '' OR q.expires_at <= $2) AND NOT q.changed AND q.tries < COALESCE(s.max_tries, $3))::int,
			count(*) FILTER (WHERE q.holder = '' AND q.tries >= COALESCE(s.max_tries, $3))::int,
			count(*) FILTER (WHERE q.holder = '' AND q.changed AND q.tries < COALESCE(s.max_tries, $3))::int
		FROM issue_queue q
		JOIN issues i ON i.id = q.issue_id AND i.project_id = q.project_id
		LEFT JOIN issue_queue_settings s ON s.project_id = q.project_id
		WHERE q.project_id = ANY($1) AND i.state = 'open'
		GROUP BY q.project_id`, []any{ids, now, issues.QueueMaxTries}, []any{&id, &taken, &free, &exhausted, &changed}, func() {
		if on(id) {
			p := &out[at[id]]
			p.Taken, p.Free, p.Exhausted, p.Changed = taken, free, exhausted, changed
		}
	})
	if err != nil {
		return fmt.Errorf("la cola: %w", err) // idioma: no: registro y motivo interno de RLS
	}

	err = each(ctx, pool, `SELECT project_id FROM issue_queue_settings WHERE paused_at IS NOT NULL AND project_id = ANY($1)`,
		[]any{ids}, []any{&id}, func() {
			if on(id) {
				out[at[id]].Paused = true
			}
		})
	if err != nil {
		return fmt.Errorf("repartos pausados: %w", err)
	}

	var blocked int
	err = each(ctx, pool, `SELECT project_id, count(*)::int, count(*) FILTER (WHERE blocked)::int FROM agent_questions
		WHERE project_id = ANY($1) AND state = 'waiting' AND expires_at > $2 GROUP BY project_id`,
		[]any{ids, now}, []any{&id, &count, &blocked}, func() {
			if on(id) {
				p := &out[at[id]]
				p.Questions, p.Blocked = count, blocked
			}
		})
	if err != nil {
		return fmt.Errorf("preguntas: %w", err)
	}

	err = each(ctx, pool, `SELECT project_id, count(*)::int FROM token_budgets
		WHERE project_id = ANY($1) AND stopped_at IS NOT NULL GROUP BY project_id`, []any{ids}, []any{&id, &count}, func() {
		out[at[id]].Budgets = count
	})
	if err != nil {
		return fmt.Errorf("presupuestos: %w", err)
	}

	err = each(ctx, pool, `SELECT project_id, count(*)::int FROM deployments
		WHERE project_id = ANY($1) AND state = $2 GROUP BY project_id`, []any{ids, deployments.StateRequested}, []any{&id, &count}, func() {
		out[at[id]].Deployments = count
	})
	if err != nil {
		return fmt.Errorf("despliegues: %w", err)
	}

	var kept []uuid.UUID
	for _, i := range ids {
		if decides[i] {
			kept = append(kept, i)
		}
	}
	if len(kept) > 0 {
		err = each(ctx, pool, `SELECT project_id, count(*)::int FROM held_contributions
			WHERE project_id = ANY($1) AND state = 'pending' GROUP BY project_id`, []any{kept}, []any{&id, &count}, func() {
			out[at[id]].Posts = count
		})
		if err != nil {
			return fmt.Errorf("aportaciones retenidas: %w", err)
		}
	}

	// El día lo pone la máquina que declara, en su hora: «hoy» es desde el día de hoy en UTC.
	var today, week int64
	err = each(ctx, pool, `SELECT project_id,
			COALESCE(sum(input_tokens + output_tokens + cache_read_tokens + cache_write_tokens) FILTER (WHERE day >= $2::date), 0)::bigint,
			COALESCE(sum(input_tokens + output_tokens + cache_read_tokens + cache_write_tokens), 0)::bigint
		FROM agent_token_usage WHERE project_id = ANY($1) AND day >= $3::date GROUP BY project_id`,
		[]any{ids, now.UTC().Format(time.DateOnly), now.UTC().AddDate(0, 0, -6).Format(time.DateOnly)},
		[]any{&id, &today, &week}, func() {
			p := &out[at[id]]
			p.TokensToday, p.TokensWeek = today, week
		})
	if err != nil {
		return fmt.Errorf("gasto: %w", err)
	}
	return nil
}

// Save anota lo que el vigilante acaba de leer de jig de un proyecto: f es `folders`, in el incidente abierto si
// `verify_status` lo dio, approvals las aprobaciones pendientes, held los cambios en rojo sin revertir y scripts las tareas que
// esperan aprobación (tasks.WaitingApproval). Sin cambios solo reescribe cada pocos minutos.
func Save(ctx context.Context, pool *pgxpool.Pool, project uuid.UUID, f jigd.Folders, in *jigd.Incident, approvals, held, scripts int, now time.Time) error {
	busy, idle := 0, 0
	for _, s := range vistazo.Signs(f.Folders, jigd.Board{}, now) {
		if s.Stalled || s.NoSignal {
			idle++
		} else {
			busy++
		}
	}
	raw := string(f.Trunk.Incident)
	red := raw != "" && raw != "null"
	var incident, green *int64
	var redSince *time.Time
	if in != nil {
		red = true
		incident = &in.ID
		if in.OpenedMs > 0 {
			t := time.UnixMilli(in.OpenedMs)
			redSince = &t
		}
	}
	if f.Trunk.Green != nil {
		n := int64(*f.Trunk.Green)
		green = &n
	}
	ctx = rls.Maintenance(ctx, "vivo: cómo está ahora un proyecto, para la pantalla de su organización") // idioma: no: registro y motivo interno de RLS
	_, err := pool.Exec(ctx, `INSERT INTO project_now (project_id, red, incident_id, red_since, green, tip, busy, idle, approvals, held, read_at, scripts)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $13)
		ON CONFLICT (project_id) DO UPDATE SET red = EXCLUDED.red, incident_id = EXCLUDED.incident_id, red_since = EXCLUDED.red_since,
			green = EXCLUDED.green, tip = EXCLUDED.tip, busy = EXCLUDED.busy, idle = EXCLUDED.idle, approvals = EXCLUDED.approvals,
			held = EXCLUDED.held, read_at = EXCLUDED.read_at, scripts = EXCLUDED.scripts
		WHERE (project_now.red, project_now.incident_id, project_now.red_since, project_now.green, project_now.tip, project_now.busy,
				project_now.idle, project_now.approvals, project_now.held, project_now.scripts)
			IS DISTINCT FROM (EXCLUDED.red, EXCLUDED.incident_id, EXCLUDED.red_since, EXCLUDED.green, EXCLUDED.tip, EXCLUDED.busy,
				EXCLUDED.idle, EXCLUDED.approvals, EXCLUDED.held, EXCLUDED.scripts)
			OR project_now.read_at < EXCLUDED.read_at - make_interval(secs => $12)`,
		project, red, incident, redSince, green, int64(f.Tip), busy, idle, approvals, held, now, rewrite.Seconds(), scripts)
	return err
}

// Confirm dice que esos proyectos siguen como los dejó Save.
func Confirm(ctx context.Context, pool *pgxpool.Pool, projects []uuid.UUID, now time.Time) error {
	ctx = rls.Maintenance(ctx, "vivo: los proyectos sin novedades siguen como estaban") // idioma: no: registro y motivo interno de RLS
	_, err := pool.Exec(ctx, "UPDATE project_now SET read_at = $2 WHERE project_id = ANY($1) AND read_at < $2", projects, now)
	return err
}
