// Package bitacora contesta «¿qué ha hecho mi agente?»: la cronología de sus acciones en los proyectos (cambios,
// propuestas, issues, discusiones, comentarios, ejecuciones y lo que dejó en la auditoría) y el resumen de un periodo. La
// usan la web, la API y, por la API, `jh` y MCP.
//
// Quién la lee:
//   - el propio agente y la persona que responde por él: todo;
//   - quien mantiene la organización responsable de un agente: solo lo de esa organización;
//   - quien es dueña de una organización (con un token, `org.audit.read`), de cualquier agente: solo lo de esa organización.
//
// En los tres casos solo sale lo que quien pregunta puede leer hoy. Un registro de auditoría de una organización del que no se
// sabe de qué proyecto es puede ser de uno privado: solo lo ve una dueña, que lee todo lo de ella. Una cuenta sin relación recibe lo mismo que si el agente
// no existiera.
package bitacora

import (
	"context"
	"errors"
	"hash/fnv"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/tapado"
)

// Los tipos de acción.
const (
	Change     = "cambio"
	Proposal   = "propuesta"
	Issue      = "issue"
	Discussion = "discusion"
	Comment    = "comentario"
	Run        = "ejecucion"
	Audit      = "auditoria"
)

// Kinds son los tipos, en el orden en que se ofrecen.
var Kinds = []string{Change, Proposal, Issue, Discussion, Comment, Run, Audit}

const (
	// DefaultDays es el periodo cuando no se pide ninguno; MaxDays, el más largo de una sola vez.
	DefaultDays = 7
	MaxDays     = 366
	// MaxEntries es lo más que trae la cronología de un periodo (las más nuevas). El resumen cuenta todas.
	MaxEntries = 500
)

var (
	// ErrNotFound es la respuesta única para un agente que no existe y para uno del que quien pregunta no puede saber nada.
	ErrNotFound = errors.New("No hay ningún agente con ese nombre a tu cargo.") // idioma: no
	// ErrNoProject: el proyecto pedido no existe o quien pregunta no lo lee.
	ErrNoProject = errors.New("Ese proyecto no existe o no lo puedes leer.") // idioma: no
)

// BadFilter es un filtro mal escrito; su texto se enseña tal cual.
type BadFilter string

func (e BadFilter) Error() string { return string(e) }

// Filter recorta la cronología. From incluido y Until excluido; a cero, los últimos DefaultDays días hasta ahora.
type Filter struct {
	From, Until time.Time
	Org         string // solo lo de esta organización
	Project     string // «org/proyecto»
	Kind        string // uno de Kinds
	// Kinds son varios a la vez; con Kind no se mira. Vacío: todos.
	Kinds []string
}

// kinds son los tipos que se piden; vacía (no nil: la consulta la cuenta), todos.
func (f Filter) kinds() []string {
	if f.Kind != "" {
		return []string{f.Kind}
	}
	return append([]string{}, f.Kinds...)
}

// Entry es una acción.
type Entry struct {
	At      time.Time
	Kind    string
	Org     string // nombre corto; vacío: es de la cuenta, de ninguna organización
	Project string // «org/proyecto»; vacío: no es de un proyecto
	Ref     string // «@12», «#3»
	Title   string // el motivo, el título o la tarea; en un comentario, dónde; en la auditoría, el nombre de la acción
	State   string
	Path    string // ruta de jighub, sin dirección base; vacía si no hay a dónde ir
	seq     string // distingue entradas iguales de la auditoría
}

// Key ordena las entradas y sirve de cursor: texto corto que crece con el tiempo.
func (e Entry) Key() string {
	h := fnv.New64a()
	_, _ = h.Write([]byte(strings.Join([]string{e.Project, e.Ref, e.Path, e.Title, e.seq}, "\x00")))
	return e.At.UTC().Format("20060102150405.000000") + "/" + e.Kind + "/" + strconv.FormatUint(h.Sum64(), 16)
}

// Count es cuántas acciones hay de algo.
type Count struct {
	Name string
	N    int
}

// Summary resume el periodo entero, también lo que no cabe en la cronología.
type Summary struct {
	Total    int
	Kinds    []Count // en el orden de Kinds, solo los que hay
	Projects []Count // de más a menos
	// Tokens son los que el agente dijo haber gastado esos días, solo en proyectos de los que quien pregunta es miembro.
	Tokens int64
}

// Report es lo que contesta una pregunta.
type Report struct {
	Agent       store.User
	From, Until time.Time
	Only        string // nombre corto de la organización a la que se ciñe la respuesta; vacío: a ninguna
	Entries     []Entry
	Summary     Summary
	Truncated   bool // hay más acciones que MaxEntries
}

// Service lee la bitácora.
type Service struct {
	pool *pgxpool.Pool
	q    *store.Queries
	az   *authz.Authorizer
}

// New arma el servicio.
func New(pool *pgxpool.Pool, az *authz.Authorizer) *Service {
	return &Service{pool: pool, q: store.New(pool), az: az}
}

// Period lee un periodo escrito: `from` y `until` son un día (AAAA-MM-DD, el final entero) o un instante RFC 3339; `days`,
// cuántos días hacia atrás contando hoy, cuando no hay `from`.
func Period(from, until, days string, now time.Time) (time.Time, time.Time, error) {
	parse := func(s string, end bool) (time.Time, error) {
		if d, err := time.Parse("2006-01-02", s); err == nil {
			if end {
				d = d.AddDate(0, 0, 1)
			}
			return d, nil
		}
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			return t, BadFilter("from y until son una fecha (AAAA-MM-DD) o un instante RFC 3339.") // idioma: no
		}
		return t, nil
	}
	var f, u time.Time
	var err error
	if until = strings.TrimSpace(until); until != "" {
		if u, err = parse(until, true); err != nil {
			return f, u, err
		}
	}
	if from = strings.TrimSpace(from); from != "" {
		if f, err = parse(from, false); err != nil {
			return f, u, err
		}
	}
	if days = strings.TrimSpace(days); days != "" {
		n, err := strconv.Atoi(days)
		if err != nil || n < 1 || n > MaxDays {
			return f, u, BadFilter("days es un número entre 1 y " + strconv.Itoa(MaxDays) + ".") // idioma: no
		}
		if f.IsZero() {
			end := u
			if end.IsZero() {
				end = now.UTC().Truncate(24*time.Hour).AddDate(0, 0, 1)
			}
			f = end.AddDate(0, 0, -n)
		}
	}
	return f, u, nil
}

func (f *Filter) normalize(now time.Time) error {
	if f.Until.IsZero() {
		f.Until = now.Add(time.Minute)
	}
	if f.From.IsZero() {
		f.From = f.Until.AddDate(0, 0, -DefaultDays)
	}
	switch {
	case !f.Until.After(f.From):
		return BadFilter("La fecha final debe ser posterior a la inicial.") // idioma: no
	case f.Until.Sub(f.From) > (MaxDays+1)*24*time.Hour:
		return BadFilter("El periodo admite como mucho " + strconv.Itoa(MaxDays) + " días.") // idioma: no
	}
	f.Kind = strings.TrimSpace(f.Kind)
	if f.Kind != "" && !slices.Contains(Kinds, f.Kind) {
		return BadFilter("El tipo es uno de: " + strings.Join(Kinds, ", ") + ".") // idioma: no
	}
	f.Org = strings.ToLower(strings.TrimSpace(f.Org))
	f.Project = strings.ToLower(strings.Trim(strings.TrimSpace(f.Project), "/"))
	return nil
}

// Responds dice si quien pregunta es la persona que responde hoy por el agente, también con su token si lleva
// account.sessions (la misma regla que para frenarlo, sin el atajo de quien administra la instalación). La usa también el
// informe de un agente (internal/parte).
func Responds(ctx context.Context, az *authz.Authorizer, actor authz.Actor, agent store.User) (bool, error) {
	if !actor.IsHuman() {
		return false, nil
	}
	ok, err := az.RespondsFor(ctx, actor.ID, agent)
	if err != nil || !ok || actor.Token == nil {
		return ok, err
	}
	if !az.Can(ctx, actor, authz.AccountSessions, authz.UserRes(actor.ID)) {
		return false, nil
	}
	if org := agent.ResponsibleOrgID; org != nil {
		if actor.Token.DenyOrgs[*org] {
			return false, nil
		}
		shut, err := az.SSOShutsToken(ctx, actor, *org)
		return !shut && err == nil, err
	}
	return true, nil
}

// scope decide qué parte de lo del agente puede ver actor: nil es todo (lo que además pueda leer), o solo una organización.
func (s *Service) scope(ctx context.Context, actor authz.Actor, agent store.User, orgSlug string) (*store.Organization, error) {
	if actor.IsAnonymous() || actor.Disabled {
		return nil, ErrNotFound
	}
	self := actor.ID == agent.ID
	responds := self
	if !self {
		var err error
		if responds, err = Responds(ctx, s.az, actor, agent); err != nil {
			return nil, err
		}
	}
	org := func(o store.Organization, err error) (*store.Organization, error) {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		return &o, nil
	}
	if orgSlug != "" {
		o, err := org(s.q.GetOrgBySlug(ctx, orgSlug))
		if err != nil {
			return nil, err
		}
		if responds && (self || agent.ResponsibleOrgID == nil || *agent.ResponsibleOrgID == o.ID) {
			return o, nil
		}
		if !actor.Token.ProjectBounded(o.ID) && s.az.Can(ctx, actor, authz.OrgAudit, authz.OrgRes(o.ID)) {
			return o, nil
		}
		return nil, ErrNotFound
	}
	if !responds {
		return nil, ErrNotFound
	}
	if !self && agent.ResponsibleOrgID != nil {
		return org(s.q.GetOrg(ctx, *agent.ResponsibleOrgID))
	}
	return nil, nil
}

// reach son los proyectos y organizaciones de los que puede salir algo en la respuesta.
type reach struct {
	all, issues, discussions, wiki, members []uuid.UUID
	orgs                                    []uuid.UUID // de la auditoría sin proyecto
	personal                                bool        // la auditoría sin organización
	names                                   map[uuid.UUID]string
	orgNames                                map[uuid.UUID]string
}

func (s *Service) reachOf(ctx context.Context, actor authz.Actor, agent store.User, only *store.Organization, f Filter) (reach, error) {
	r := reach{names: map[uuid.UUID]string{}, orgNames: map[uuid.UUID]string{}}
	visible, err := s.az.VisibleProjects(ctx, actor)
	if err != nil {
		return r, err
	}
	if only != nil {
		r.orgNames[only.ID] = only.Slug
		visible = slices.DeleteFunc(slices.Clone(visible), func(p store.Project) bool { return p.OrgID != only.ID })
	}
	ids := make([]uuid.UUID, len(visible))
	for i, p := range visible {
		ids[i] = p.ID
	}
	slugs, err := s.q.ListOrgSlugsOfProjects(ctx, ids)
	if err != nil {
		return r, err
	}
	orgOf := map[uuid.UUID]string{}
	for _, x := range slugs {
		orgOf[x.ID] = x.OrgSlug
	}
	byID := map[uuid.UUID]store.Project{}
	for _, p := range visible {
		name := orgOf[p.ID] + "/" + p.Slug
		if f.Project != "" && !strings.EqualFold(name, f.Project) {
			continue
		}
		byID[p.ID], r.names[p.ID], r.orgNames[p.OrgID] = p, name, orgOf[p.ID]
		r.all = append(r.all, p.ID)
		if !p.IssuesOff {
			r.issues = append(r.issues, p.ID)
		}
		if p.DiscussionsOn {
			r.discussions = append(r.discussions, p.ID)
		}
		if !p.WikiOff {
			r.wiki = append(r.wiki, p.ID)
		}
	}
	if f.Project != "" && len(r.all) == 0 {
		return r, ErrNoProject
	}

	// Las ejecuciones y el gasto son de los miembros: se pregunta solo por los proyectos donde los hay.
	rows, err := s.pool.Query(ctx, `
		SELECT project_id FROM task_runs WHERE actor_id = $1 AND project_id = ANY($2) AND created_at >= $3 AND created_at < $4
		UNION SELECT project_id FROM agent_token_usage WHERE account_id = $1 AND project_id = ANY($2)`,
		agent.ID, r.all, f.From, f.Until)
	if err != nil {
		return r, err
	}
	used, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return r, err
	}
	for _, id := range used {
		if s.az.Member(ctx, actor, authz.ProjectRes(byID[id])) {
			r.members = append(r.members, id)
		}
	}

	if f.Project != "" {
		return r, nil
	}
	r.personal = only == nil
	rows, err = s.pool.Query(ctx, `SELECT DISTINCT org_id FROM audit_events WHERE actor_id = $1 AND at >= $2 AND at < $3 AND org_id IS NOT NULL`,
		agent.ID, f.From, f.Until)
	if err != nil {
		return r, err
	}
	orgs, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return r, err
	}
	for _, id := range orgs {
		if only != nil && id != only.ID {
			continue
		}
		ok, err := s.readsAll(ctx, actor, id)
		if err != nil {
			return r, err
		}
		if !ok {
			continue
		}
		o, err := s.q.GetOrg(ctx, id)
		if err != nil {
			return r, err
		}
		r.orgs, r.orgNames[id] = append(r.orgs, id), o.Slug
	}
	return r, nil
}

// readsAll dice si actor puede ver hoy la auditoría de la organización de la que no se sabe el proyecto: es dueña (con un
// token, con org.audit.read y sin lista de proyectos) y las políticas de la organización le dejan entrar. Ser miembro no basta.
func (s *Service) readsAll(ctx context.Context, actor authz.Actor, org uuid.UUID) (bool, error) {
	if actor.Token.ProjectBounded(org) || (actor.Token != nil && actor.Token.DenyOrgs[org]) {
		return false, nil
	}
	if !s.az.Can(ctx, actor, authz.OrgAudit, authz.OrgRes(org)) {
		return false, nil
	}
	for _, blocked := range []func(context.Context, authz.Actor, uuid.UUID) (bool, error){s.az.StrongAuthBlocked, s.az.SSOBlocked, s.az.SessionTooOld} {
		if b, err := blocked(ctx, actor, org); err != nil || b {
			return false, err
		}
	}
	return true, nil
}

// events son todas las acciones del agente que la respuesta puede contar. $1 nombres, $2 proyectos, $3 el agente, $4 y $5
// el periodo, $6 a $8 los proyectos con issues, discusiones y wiki, $9 donde quien pregunta es miembro, $10 organizaciones,
// $11 la auditoría sin organización, $12 la organización a la que se ciñe.
const events = `WITH ev AS (
	SELECT t.landed_at AS at, 'cambio'::text AS kind, t.project_id, NULL::uuid AS org_id, '@' || t.tx::text AS ref, t.motive::text AS title,
	       CASE WHEN t.kind = 'revert' THEN 'reversión'
	            WHEN EXISTS (SELECT 1 FROM trunk_index rv WHERE rv.project_id = t.project_id AND rv.kind = 'revert' AND rv.of_tx = t.tx) THEN 'revertido'
	            ELSE '' END AS state,
	       '/cambio/' || t.tx::text AS path
	FROM trunk_index t
	WHERE t.kind IN ('land', 'revert') AND t.project_id = ANY($2::uuid[]) AND t.landed_at >= $4 AND t.landed_at < $5 AND ` + community.AuthoredSQL + `
	UNION ALL
	SELECT p.created_at, 'propuesta', p.project_id, NULL, '#' || p.number::text, p.title, p.state, '/propuestas/' || p.number::text
	FROM proposals p WHERE p.author_id = $3 AND p.project_id = ANY($2::uuid[]) AND p.created_at >= $4 AND p.created_at < $5
	UNION ALL
	SELECT i.created_at, 'issue', i.project_id, NULL, '#' || i.number::text, i.title, i.state, '/issues/' || i.number::text
	FROM issues i WHERE i.author_id = $3 AND i.project_id = ANY($6::uuid[]) AND i.created_at >= $4 AND i.created_at < $5
	UNION ALL
	SELECT d.created_at, 'discusion', d.project_id, NULL, '#' || d.number::text, d.title, d.state, '/discusiones/' || d.number::text
	FROM discussions d WHERE d.author_id = $3 AND NOT d.hidden AND d.project_id = ANY($7::uuid[]) AND d.created_at >= $4 AND d.created_at < $5
	UNION ALL
	SELECT c.created_at, 'comentario', c.project_id, NULL, CASE c.subject_kind WHEN 'land' THEN '@' ELSE '#' END || c.subject_key,
	       c.subject_kind, '',
	       CASE c.subject_kind WHEN 'land' THEN '/cambio/' WHEN 'issue' THEN '/issues/' WHEN 'proposal' THEN '/propuestas/'
	            WHEN 'wiki' THEN '/wiki/' ELSE '/discusiones/' END || c.subject_key
	FROM conv_comments c
	WHERE c.author_id = $3 AND c.role = 'comment' AND c.pending_by IS NULL AND c.deleted_at IS NULL AND c.created_at >= $4 AND c.created_at < $5
	  AND CASE c.subject_kind
	        WHEN 'land' THEN c.project_id = ANY($2::uuid[])
	        WHEN 'proposal' THEN c.project_id = ANY($2::uuid[])
	        WHEN 'issue' THEN c.project_id = ANY($6::uuid[])
	        WHEN 'wiki' THEN c.project_id = ANY($8::uuid[])
	        WHEN 'discussion' THEN c.project_id = ANY($7::uuid[]) AND NOT EXISTS (SELECT 1 FROM discussions h
	             WHERE h.project_id = c.project_id AND h.number::text = c.subject_key AND h.hidden)
	        ELSE false END
	UNION ALL
	SELECT r.created_at, 'ejecucion', r.project_id, NULL, '@' || r.tx::text, r.task, r.state, '/tareas/ejecuciones/' || r.id::text
	FROM task_runs r WHERE r.actor_id = $3 AND r.project_id = ANY($9::uuid[]) AND r.created_at >= $4 AND r.created_at < $5
	UNION ALL
	SELECT k.updated_at, 'ejecucion', k.project_id, NULL, '@' || k.tx::text, k.name, k.state, '/cambio/' || k.tx::text
	FROM change_checks k WHERE k.reported_by_id = $3 AND k.project_id = ANY($2::uuid[]) AND k.updated_at >= $4 AND k.updated_at < $5
	UNION ALL
	SELECT a.at, 'auditoria', x.id, a.org_id, a.id::text, a.action, CASE a.result WHEN 'ok' THEN '' ELSE a.result END, ''::text
	FROM audit_events a
	-- El proyecto es el de su identificador; las líneas sin él, solo si son de cuando el actual ya se llamaba así.
	CROSS JOIN LATERAL (SELECT jighub_audit_proyecto_de(a.org_id, a.at, a.project_id, a.resource_kind, a.resource_id, a.detail) AS id OFFSET 0) d
	LEFT JOIN projects x ON x.id = d.id
	-- Ceñido a una organización, lo de un proyecto va con quien lo tiene hoy (la lista ya es solo lo suyo), también lo de antes de traspasarlo.
	WHERE a.actor_id = $3 AND a.at >= $4 AND a.at < $5 AND ($12::uuid IS NULL OR a.org_id = $12::uuid OR x.id IS NOT NULL)
	  -- De un proyecto, solo si se lee; lo que nombra un proyecto que ya no se encuentra no sale.
	  AND CASE WHEN x.id IS NOT NULL THEN x.id = ANY($2::uuid[])
	           WHEN a.resource_kind = 'project' THEN false
	           WHEN a.org_id IS NULL THEN $11::boolean
	           ELSE a.org_id = ANY($10::uuid[]) END
)`

// commentedOn dice dónde se comentó, por tipo de sujeto de la conversación.
var commentedOn = map[string]string{
	"land": "en un cambio", "issue": "en un issue", "proposal": "en una propuesta", "discussion": "en una discusión", "wiki": "en la wiki", // idioma: no
}

// Read contesta qué hizo el agente handle en el periodo, para actor.
func (s *Service) Read(ctx context.Context, actor authz.Actor, handle string, f Filter) (Report, error) {
	var out Report
	if err := f.normalize(time.Now()); err != nil {
		return out, err
	}
	ctx = rls.Maintenance(ctx, "bitácora de un agente: cruza organizaciones; cada fuente se filtra por lo que lee quien pregunta") // idioma: no
	agent, err := s.q.GetUserByHandle(ctx, strings.ToLower(strings.TrimPrefix(strings.TrimSpace(handle), "@")))
	if errors.Is(err, pgx.ErrNoRows) {
		return out, ErrNotFound
	}
	if err != nil {
		return out, err
	}
	if agent.Kind != "agent" || agent.DeletedAt.Valid {
		return out, ErrNotFound
	}
	only, err := s.scope(ctx, actor, agent, f.Org)
	if err != nil {
		return out, err
	}
	in, err := s.reachOf(ctx, actor, agent, only, f)
	if err != nil {
		return out, err
	}
	out = Report{Agent: agent, From: f.From, Until: f.Until}
	var onlyID *uuid.UUID
	if only != nil {
		onlyID, out.Only = &only.ID, only.Slug
	}
	args := []any{community.Handles([]store.User{agent}), in.all, agent.ID, f.From, f.Until, in.issues, in.discussions, in.wiki,
		in.members, in.orgs, in.personal, onlyID, f.kinds()}

	rows, err := s.pool.Query(ctx, events+`
		SELECT at, kind, project_id, org_id, ref, title, state, path FROM ev WHERE cardinality($13::text[]) = 0 OR kind = ANY($13::text[])
		ORDER BY at DESC, kind, project_id, ref LIMIT `+strconv.Itoa(MaxEntries+1), args...)
	if err != nil {
		return out, err
	}
	var at pgtype.Timestamptz
	var e Entry
	var project, org *uuid.UUID
	if _, err := pgx.ForEachRow(rows, []any{&at, &e.Kind, &project, &org, &e.Ref, &e.Title, &e.State, &e.Path}, func() error {
		x := e
		x.At, x.Org, x.Project, x.seq = at.Time.UTC(), "", "", ""
		x.Title = tapado.Texto(x.Title) // lleva motivos y tareas
		switch x.Kind {
		case Audit:
			x.seq, x.Ref = x.Ref, ""
		case Comment:
			x.Title = commentedOn[x.Title]
		}
		switch {
		case project != nil:
			x.Project = in.names[*project]
			x.Org, _, _ = strings.Cut(x.Project, "/")
			if x.Path != "" {
				x.Path = "/" + x.Project + x.Path
			}
		case org != nil:
			x.Org = in.orgNames[*org]
		}
		out.Entries = append(out.Entries, x)
		return nil
	}); err != nil {
		return out, err
	}
	if len(out.Entries) > MaxEntries {
		out.Entries, out.Truncated = out.Entries[:MaxEntries], true
	}
	slices.SortStableFunc(out.Entries, func(a, b Entry) int { return strings.Compare(b.Key(), a.Key()) })

	rows, err = s.pool.Query(ctx, events+`
		SELECT kind, project_id, count(*)::int FROM ev WHERE cardinality($13::text[]) = 0 OR kind = ANY($13::text[]) GROUP BY kind, project_id`, args...)
	if err != nil {
		return out, err
	}
	var kind string
	var n int
	kinds, projects := map[string]int{}, map[string]int{}
	if _, err := pgx.ForEachRow(rows, []any{&kind, &project, &n}, func() error {
		out.Summary.Total += n
		kinds[kind] += n
		if project != nil {
			projects[in.names[*project]] += n
		}
		return nil
	}); err != nil {
		return out, err
	}
	for _, k := range Kinds {
		if kinds[k] > 0 {
			out.Summary.Kinds = append(out.Summary.Kinds, Count{Name: k, N: kinds[k]})
		}
	}
	for name, n := range projects {
		out.Summary.Projects = append(out.Summary.Projects, Count{Name: name, N: n})
	}
	slices.SortFunc(out.Summary.Projects, func(a, b Count) int {
		if a.N != b.N {
			return b.N - a.N
		}
		return strings.Compare(a.Name, b.Name)
	})

	err = s.pool.QueryRow(ctx, `SELECT COALESCE(sum(input_tokens + output_tokens + cache_read_tokens + cache_write_tokens), 0)::bigint
		FROM agent_token_usage WHERE account_id = $1 AND project_id = ANY($2) AND day >= $3::date AND day <= $4::date`,
		agent.ID, in.members, f.From.UTC(), f.Until.Add(-time.Second).UTC()).Scan(&out.Summary.Tokens)
	return out, err
}
