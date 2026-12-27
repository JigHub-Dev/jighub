package jobs

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"jighub/internal/rls"
)

// Una pasada periódica que no va a encontrar nada cuesta encolarla, repartirla, sus consultas y darla por terminada. A la hora de
// cada una se mira antes, en una sola consulta para todas, cuáles tienen algo: las que no, no se encolan esa vez. Se mira a la
// misma hora a la que se encolaba, así que nada sale más tarde.

// compuertaCada es cada cuánto se encola una pasada aunque su condición diga que no hay nada: la red de seguridad, y lo que limpia
// lo viejo de esas mismas pasadas.
const compuertaCada = 10 * time.Minute

// conAlgo dice, por trabajo, si su pasada encontraría algo. La condición puede decir que sí de más, nunca que no de más: pide lo
// mismo que la primera consulta de la pasada o menos. $1 es el emisor de los grupos de jig.
var conAlgo = map[string]string{
	PushTickArgs{}.Kind(): `SELECT 1 FROM project_push_mirrors WHERE status = 'activo' AND next_run_at <= now()
		UNION ALL SELECT 1 FROM project_push_mirrors WHERE status = 'pausado' AND failures < 0`,
	PublishReleasesArgs{}.Kind(): `SELECT 1 FROM releases WHERE state = 'draft' AND publish_at <= now()`,
	DeploymentTickArgs{}.Kind(): `SELECT 1 FROM deployments WHERE state IN ('pedido', 'autorizado', 'en_curso')
		UNION ALL SELECT 1 FROM environments WHERE (auto_rollback OR auto_request <> '') AND removed_at IS NULL`,
	TickTasksArgs{}.Kind(): `SELECT 1 FROM task_runs WHERE state IN ('queued', 'running')
		UNION ALL SELECT 1 FROM runner_projects rp JOIN runners r ON r.id = rp.runner_id WHERE r.revoked_at IS NULL`,
	ProjectOrgsArgs{}.Kind(): `SELECT 1 FROM project_redirects WHERE settled_at IS NULL
		UNION ALL SELECT 1 FROM projects p LEFT JOIN org_origins oo ON oo.organization_id = p.org_id AND oo.personal
			WHERE p.jigd_doubt_ms IS NULL AND p.jig_org IS DISTINCT FROM $1::text || ' ' ||
				CASE WHEN oo.organization_id IS NULL THEN 'org:org:' || p.org_id::text ELSE 'person:user:' || oo.created_by::text END
			AND NOT EXISTS (SELECT 1 FROM projects o WHERE o.jigd_project = p.jigd_project AND NOT o.jigd_doubt_taken
				AND (o.created_at, o.id) < (p.created_at, p.id))`,
	FreezeSyncArgs{}.Kind(): `SELECT 1 FROM freeze_windows
		WHERE (ends_at > now() OR repeat_weekly) AND (cancelled_at IS NULL OR jig_removing OR jig_id IS NOT NULL)`,
	RetireAccessArgs{}.Kind(): `SELECT 1 FROM project_roles WHERE expires_at <= now()
		UNION ALL SELECT 1 FROM interaction_limits WHERE lifted_at IS NULL AND expiry_notified_at IS NULL AND expires_at <= now()
		UNION ALL SELECT 1 FROM org_interaction_limits WHERE lifted_at IS NULL AND expiry_notified_at IS NULL AND expires_at <= now()
		UNION ALL SELECT 1 FROM org_blocks WHERE expires_at <= now()`,
	ExpireCIArgs{}.Kind(): `SELECT 1 FROM trust_policies WHERE expires_at > now() AND created_by IS NOT NULL`,
	RunAutomationsArgs{}.Kind(): `SELECT 1 FROM automation_rules WHERE enabled
		UNION ALL SELECT 1 FROM recurring_issues WHERE enabled`,
	SearchWatchArgs{}.Kind(): `SELECT 1 FROM code_searches WHERE off_at IS NULL`,
	CodeWatchArgs{}.Kind():   `SELECT 1 FROM code_watches w JOIN trunk_index_state s ON s.project_id = w.project_id AND w.tx < s.touch_tip`,
	PathWatchArgs{}.Kind():   `SELECT 1 FROM path_watches w JOIN trunk_index_state s ON s.project_id = w.project_id AND w.tx < s.touch_tip`,
	MarkerWatchArgs{}.Kind(): `SELECT 1 FROM release_watches WHERE marker <> ''
		UNION ALL SELECT 1 FROM release_fixes_pending UNION ALL SELECT 1 FROM release_notices_pending`,
	// Los avisos de la auditoría y de las solicitudes se buscan en lo de los últimos minutos: la pasada es cada 30 segundos, así
	// que cada uno pasa por varias.
	SecurityNoticesArgs{}.Kind(): `SELECT 1 FROM audit_events WHERE at > now() - interval '3 minutes'
		UNION ALL SELECT 1 FROM oauth_org_requests WHERE requested_at > now() - interval '3 minutes'
		UNION ALL SELECT 1 FROM token_sightings WHERE noticed_at IS NULL
		UNION ALL SELECT 1 FROM agent_questions WHERE state = 'waiting' AND expires_at <= now()
		UNION ALL SELECT 1 FROM issue_queue
		UNION ALL SELECT 1 FROM issue_queue_drain WHERE armed
		UNION ALL SELECT 1 FROM issue_filter_alerts WHERE checked_at <= now() - interval '` + strconv.Itoa(int(filterAlertEvery/time.Second)) + ` seconds'
		UNION ALL SELECT 1 FROM issues i WHERE i.state = 'open' AND i.due_quiet IS DISTINCT FROM i.due_on
			AND i.due_on BETWEEN (now() AT TIME ZONE 'utc')::date - ` + strconv.Itoa(dueLate) + ` AND (now() AT TIME ZONE 'utc')::date + ` + strconv.Itoa(dueAhead) + `
			AND NOT EXISTS (SELECT 1 FROM events e WHERE e.dedupe_key = 'vence:' || i.id::text || ':' || to_char(i.due_on, 'YYYY-MM-DD'))`,
	AuditTickArgs{}.Kind(): `SELECT 1 FROM audit_streams`,
	SendPushArgs{}.Kind(): `SELECT 1 FROM push_devices d WHERE d.next_at <= now() AND (
		EXISTS (SELECT 1 FROM notifications n WHERE n.user_id = d.user_id AND n.updated_at > d.seen_until)
		OR EXISTS (SELECT 1 FROM conv_notices c WHERE c.recipient_user_id = d.user_id AND c.read_at IS NULL AND c.created_at > d.seen_until))`,
}

// compuerta la usa el proceso que encola lo periódico (el líder de la cola). El que toma el relevo empieza encolándolo todo.
type compuerta struct {
	pool   *pgxpool.Pool
	issuer string

	mu     sync.Mutex
	asked  time.Time            // cuándo se preguntó lo de found
	found  map[string]bool      // qué trabajos tienen algo
	queued map[string]time.Time // cuándo se encoló cada uno por última vez
}

const compuertaRato = time.Second // lo que vale una respuesta: la de las pasadas que tocan a la vez

// pasada es el constructor de un trabajo periódico que solo se encola si hay algo que hacer.
func (c *compuerta) pasada(args river.JobArgs) func() (river.JobArgs, *river.InsertOpts) {
	kind := args.Kind()
	return func() (river.JobArgs, *river.InsertOpts) {
		if !c.toca(kind, time.Now()) {
			return nil, nil
		}
		return args, nil
	}
}

func (c *compuerta) toca(kind string, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if now.Sub(c.queued[kind]) >= compuertaCada-time.Second || c.hay(kind, now) {
		if c.queued == nil {
			c.queued = map[string]time.Time{}
		}
		c.queued[kind] = now
		return true
	}
	return false
}

// hay pregunta por todos a la vez. Si no se puede saber, hay.
func (c *compuerta) hay(kind string, now time.Time) bool {
	if now.Sub(c.asked) >= compuertaRato || now.Before(c.asked) {
		found, err := c.preguntar()
		if err != nil {
			slog.Warn("cola: no se pudo saber qué pasadas tienen algo; se encolan todas", "error", err)
			return true
		}
		c.asked, c.found = now, found
	}
	return c.found[kind]
}

func (c *compuerta) preguntar() (map[string]bool, error) {
	ctx, cancel := context.WithTimeout(rls.Maintenance(context.Background(), "cola: qué pasadas periódicas tienen algo que hacer, de cualquier organización"), 5*time.Second) // idioma: no
	defer cancel()
	var found []string
	if err := c.pool.QueryRow(ctx, compuertaSQL, c.issuer).Scan(&found); err != nil {
		return nil, err
	}
	m := make(map[string]bool, len(found))
	for _, k := range found {
		m[k] = true
	}
	return m, nil
}

var compuertaSQL = func() string {
	var b strings.Builder
	b.WriteString("SELECT array_remove(ARRAY[")
	first := true
	for kind, sql := range conAlgo {
		if !first {
			b.WriteString(",\n")
		}
		first = false
		b.WriteString("CASE WHEN EXISTS (" + sql + ") THEN '" + kind + "' END")
	}
	b.WriteString("]::text[], NULL)")
	return b.String()
}()

// sinSaltos quita del registro de River la línea que escribe por cada pasada que no se encoló.
type sinSaltos struct{ slog.Handler }

func (h sinSaltos) Handle(ctx context.Context, r slog.Record) error {
	if strings.HasSuffix(r.Message, "nil returned from periodic job constructor, skipping") {
		return nil
	}
	return h.Handler.Handle(ctx, r)
}

func (h sinSaltos) WithAttrs(a []slog.Attr) slog.Handler { return sinSaltos{h.Handler.WithAttrs(a)} }
func (h sinSaltos) WithGroup(g string) slog.Handler      { return sinSaltos{h.Handler.WithGroup(g)} }
