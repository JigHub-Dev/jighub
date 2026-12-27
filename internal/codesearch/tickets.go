package codesearch

// Buscar issues y propuestas de varios proyectos a la vez (docs/diseno/BUSCAR-ISSUES-Y-PROPUESTAS.md). Lee solo las tablas de
// jighub; no pide nada a jig. Los reportes de seguridad están en otra tabla que aquí no se toca.
//
// Quien llama pasa SOLO los proyectos que la persona puede leer: de los demás no sale nada, ni siquiera en el total. El texto se
// busca en lo mismo que las listas de cada cosa, sin borradores de revisión (pending_by) ni comentarios borrados u ocultos.
//
// Gasta el hueco y la cuota de una búsqueda normal.

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/textos"
)

// TicketsWall es lo que dura como mucho la consulta; es variable para las pruebas.
var TicketsWall = 5 * time.Second

const (
	maxTicketQuery = 300 // bytes
	maxTicketTerms = 20  // palabras y filtros
	// MaxTicketDepth es hasta qué puesto de los resultados se puede paginar.
	MaxTicketDepth = 10_000
)

// ErrTicketsSlow dice que la consulta no acabó en su plazo.
var ErrTicketsSlow = idioma.NuevoError(textos.CodigoBuscaTooSlow)

// TicketFilter es lo que se pide. Issues y Proposals dicen de qué se busca; al menos uno es cierto.
type TicketFilter struct {
	Issues, Proposals      bool
	State                  string // "" | open | closed | merged (solo propuestas)
	Draft                  string // "" | borrador | lista (solo propuestas)
	Review                 string // "" | sin-revisar | cambios-pedidos | aprobada (solo propuestas)
	Stale, Waiting         bool   // no entran limpias; se unen solas al pasar (solo propuestas)
	Blocked                bool   // esperan a otra que no ha entrado (solo propuestas)
	Kind, TypeName, Reason string // solo issues
	Accepted               bool   // solo issues: los aceptados para contribuir
	Author, AuthorKind     string
	Assignee, AssigneeKind string // solo issues
	Labels                 []string
	NoLabel                bool
	Text                   string // en minúsculas
	Since, Until           time.Time
	UpdatedSince           time.Time
	UpdatedUntil           time.Time
	Sort                   string // "" (recientes) | antiguos | actualizados | comentados
}

var ticketDates = map[string]string{
	"desde": "desde", "since": "desde", "hasta": "hasta", "until": "hasta",
	"actualizado-desde": "actualizado-desde", "updated-since": "actualizado-desde",
	"actualizado-hasta": "actualizado-hasta", "updated-until": "actualizado-hasta",
}

// ParseTickets lee la consulta: la sintaxis de la lista de issues más `is:issue`, `is:propuesta`, `is:unida`, `is:borrador`,
// `is:lista`, los de revisión de las propuestas (`is:cambios-pedidos`, `is:aprobada`, `is:sin-revisar`, `is:desactualizada`,
// `is:esperando`, `is:bloqueada`), `is:aceptado` y las fechas. me es quien busca, para `yo`. La issues.Query que devuelve sirve para estrechar los proyectos con
// `org:` y `proyecto:` (issues.Scope). Los errores son *QueryError.
func ParseTickets(raw, me string) (TicketFilter, issues.Query, error) {
	f := TicketFilter{Issues: true, Proposals: true}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return f, issues.Query{}, NuevoQueryError(textos.CodigoBuscaNothingToFind.T, textos.CodigoBuscaOneWordOrOpen)
	}
	if len(raw) > maxTicketQuery {
		return f, issues.Query{}, NuevoQueryError(textos.CodigoBuscaQueryLong.T, textos.CodigoBuscaMax300)
	}
	onlyIssues, onlyProposals := false, false
	openOnly := "" // el filtro que solo tiene sentido en una propuesta abierta
	var rest []string
	terms := 0
	for left := strings.TrimLeft(raw, " \t\r\n"); left != ""; left = strings.TrimLeft(left, " \t\r\n") {
		tok, after := nextToken(left)
		left = after
		if terms++; terms > maxTicketTerms {
			return f, issues.Query{}, NuevoQueryError(textos.CodigoBuscaTooManyTerms.T, textos.CodigoBuscaTwentyTerms)
		}
		key, val, found := strings.Cut(tok, ":")
		key = strings.ToLower(key)
		val = strings.TrimSpace(strings.Trim(val, `"`))
		if !found || val == "" {
			rest = append(rest, tok)
			continue
		}
		low := strings.ToLower(val)
		switch {
		case key == "is" || key == "es":
			switch low {
			case "issue", "issues":
				onlyIssues = true
			case "pr", "propuesta", "propuestas", "proposal":
				onlyProposals = true
			case "unida", "unidas", "merged":
				f.State, onlyProposals = "merged", true
			case "borrador", "borradores", "draft":
				f.Draft, onlyProposals = "borrador", true
			case "lista", "listas", "ready":
				f.Draft, onlyProposals = "lista", true
			case "cambios-pedidos", "changes-requested":
				f.Review, openOnly, onlyProposals = "cambios-pedidos", "is:"+low, true
			case "aprobada", "aprobadas", "approved":
				f.Review, openOnly, onlyProposals = "aprobada", "is:"+low, true
			case "sin-revisar", "sinrevisar", "unreviewed":
				f.Review, onlyProposals = "sin-revisar", true
			case "desactualizada", "desactualizadas", "atrasada", "atrasadas", "stale":
				f.Stale, openOnly, onlyProposals = true, "is:"+low, true
			case "esperando", "waiting", "auto-merge", "unir-cuando-pase":
				f.Waiting, openOnly, onlyProposals = true, "is:"+low, true
			case "bloqueada", "bloqueadas", "blocked":
				f.Blocked, openOnly, onlyProposals = true, "is:"+low, true
			case "abierta", "abiertas":
				rest = append(rest, "is:open")
			case "cerrada", "cerradas":
				rest = append(rest, "is:closed")
			default:
				rest = append(rest, tok)
			}
		case (key == "tipo" || key == "type") && (low == "propuesta" || low == "pr" || low == "proposal"):
			onlyProposals = true
		case ticketDates[key] != "":
			day, err := time.Parse(time.DateOnly, val)
			if err != nil || day.Year() < 1970 || day.Year() > 9999 {
				return f, issues.Query{}, NuevoQueryError(func(ctx context.Context) string { return textos.CodigoBuscaWantsDate.T(ctx, key) }, idioma.Texto{})
			}
			switch ticketDates[key] {
			case "desde":
				f.Since = day
			case "hasta":
				f.Until = day.AddDate(0, 0, 1) // el día entero
			case "actualizado-desde":
				f.UpdatedSince = day
			case "actualizado-hasta":
				f.UpdatedUntil = day.AddDate(0, 0, 1)
			}
		default:
			rest = append(rest, tok)
		}
	}
	q := issues.ParseQuery(strings.Join(rest, " ")).Resolve(me)
	for _, no := range []struct {
		used bool
		name string
	}{
		{q.Status != "", "columna:"}, {q.Milestone != "", "hito:"}, {q.Mentions != "", "menciona:"}, {q.Parent > 0 || q.NoParent, "padre:"},
		{q.Children != "", "hijos:"}, {q.Blocked != "", "bloqueado:"}, {q.Blocks != "", "bloquea:"}, {q.Pinned, "is:fijado"},
		{q.Queued != "", "cola:"},
		{q.Response != "", "respuesta:"},
		{len(q.Estimate) > 0 || q.Estimated != "", "estimacion:"},
		{q.UsesDue(), "vence:"},
		{q.Sort == "estimacion" || q.Sort == "vence", "orden:" + q.Sort},
		// Lo que ticketsSQL no filtra se rechaza: pasarlo por alto daría de más.
		{q.Commenter != "", "comenta:"}, {q.Involves != "", "participa:"}, {!q.Closed.IsZero(), "cerrado:"},
		{len(q.NotLabels)+len(q.NotAuthors)+len(q.NotAssignees)+len(q.NotMilestones) > 0, textos.CodigoBuscaExcludeDash.En(idioma.ES)},
		{len(q.AnyLabels)+len(q.Authors)+len(q.Assignees) > 0, textos.CodigoBuscaCommaValues.En(idioma.ES)},
	} {
		if no.used {
			name, en := no.name, no.name
			switch name { // los dos que no son un filtro tal cual
			case textos.CodigoBuscaExcludeDash.En(idioma.ES):
				en = textos.CodigoBuscaExcludeDash.En(idioma.EN)
			case textos.CodigoBuscaCommaValues.En(idioma.ES):
				en = textos.CodigoBuscaCommaValues.En(idioma.EN)
			}
			bad := NuevoQueryError(func(ctx context.Context) string {
				return textos.CodigoBuscaNotHere.T(ctx, enIdioma(ctx, name, en))
			}, textos.CodigoBuscaUseIssueList)
			return f, q, bad
		}
	}
	// `creado:` y `actualizado:` son otra forma de decir `desde:`/`hasta:`: se cumplen a la vez.
	narrow := func(since, until *time.Time, r issues.DateRange) {
		if r.From.After(*since) {
			*since = r.From
		}
		if !r.To.IsZero() && (until.IsZero() || r.To.Before(*until)) {
			*until = r.To
		}
	}
	narrow(&f.Since, &f.Until, q.Created)
	narrow(&f.UpdatedSince, &f.UpdatedUntil, q.Updated)
	if q.State != "" {
		if f.State == "merged" {
			return f, q, NuevoQueryError(textos.CodigoBuscaMergedState.T, idioma.Texto{})
		}
		f.State = q.State
	}
	if openOnly != "" {
		if f.State != "" && f.State != "open" {
			return f, q, NuevoQueryError(func(ctx context.Context) string { return textos.CodigoBuscaOpenOnly.T(ctx, openOnly) }, idioma.Texto{})
		}
		f.State = "open"
	}
	f.Kind, f.TypeName, f.Reason = q.Kind, q.TypeName, q.Reason
	f.Author, f.AuthorKind = q.Author, q.AuthorKind
	f.Assignee, f.AssigneeKind, f.Accepted = q.Assignee, q.AssigneeKind, q.Accepted
	for _, l := range q.Labels {
		f.Labels = append(f.Labels, strings.ToLower(l))
	}
	f.NoLabel, f.Sort = q.NoLabel, q.Sort
	f.Text = strings.ToLower(Unquote(strings.TrimSpace(q.Text)))
	if f.Kind != "" || f.TypeName != "" || f.Reason != "" || f.Assignee != "" || f.AssigneeKind != "" || f.Accepted {
		onlyIssues = true
	}
	if onlyIssues && onlyProposals {
		return f, q, NuevoQueryError(textos.CodigoBuscaExclusive.T, textos.CodigoBuscaExclusiveHint)
	}
	f.Issues, f.Proposals = !onlyProposals, !onlyIssues
	return f, q, nil
}

// TicketHit es un resultado: qué es y dónde está. Lo demás lo lee quien llama.
type TicketHit struct {
	Proposal bool
	Project  uuid.UUID
	Number   int
}

// Las ramas van con las mismas condiciones que ListIssues y SearchProposals: lo que allí cambie sobre qué texto se puede buscar,
// cambia aquí. El último desempate es el id, así dos páginas no repiten ni saltan.
const ticketsSQL = `WITH found AS (
SELECT 'issue'::text AS kind, i.project_id, i.number, i.id, i.created_at, i.updated_at
FROM issues i
WHERE $2::boolean AND i.project_id = ANY($1::uuid[])
  AND ($4::text = '' OR i.state = $4::text)
  AND ($5::text = '' OR lower(i.author_name) = lower($5::text))
  AND ($6::text = '' OR i.author_kind = $6::text)
  AND ($10::timestamptz IS NULL OR i.created_at >= $10::timestamptz)
  AND ($11::timestamptz IS NULL OR i.created_at < $11::timestamptz)
  AND ($12::timestamptz IS NULL OR i.updated_at >= $12::timestamptz)
  AND ($13::timestamptz IS NULL OR i.updated_at < $13::timestamptz)
  AND ($14::text = '')
  AND ($15::text = '' OR i.kind = $15::text)
  AND ($16::text = '' OR ($16::text = 'ninguno') <> EXISTS (
        SELECT 1 FROM issue_types ty JOIN projects tp ON tp.org_id = ty.org_id
        WHERE ty.id = i.type_id AND tp.id = i.project_id AND ($16::text = 'ninguno' OR lower(ty.name) = lower($16::text))))
  AND ($17::text = '' OR i.close_reason = $17::text)
  AND ($18::text = '' OR ($18::text = 'ninguno' AND NOT EXISTS (SELECT 1 FROM issue_assignees a WHERE a.issue_id = i.id))
       OR ($18::text = '*' AND EXISTS (SELECT 1 FROM issue_assignees a WHERE a.issue_id = i.id))
       OR EXISTS (SELECT 1 FROM issue_assignees a WHERE a.issue_id = i.id AND lower(a.name) = lower($18::text)))
  AND ($19::text = '' OR EXISTS (SELECT 1 FROM issue_assignees a WHERE a.issue_id = i.id AND a.kind = $19::text))
  AND (NOT $26::boolean OR i.accepted)
  AND (NOT $8::boolean OR NOT EXISTS (SELECT 1 FROM label_applications la
        WHERE la.project_id = i.project_id AND la.subject_kind = 'issue' AND la.subject_key = (SELECT i.number::text)))
  AND (cardinality($7::text[]) = 0 OR NOT EXISTS (
        SELECT 1 FROM unnest($7::text[]) AS want(name)
        WHERE NOT EXISTS (SELECT 1 FROM label_applications la JOIN labels l ON l.id = la.label_id
              WHERE la.project_id = i.project_id AND la.subject_kind = 'issue' AND la.subject_key = (SELECT i.number::text) AND lower(l.name) = want.name)))
  AND ($9::text = '' OR strpos(lower(i.title), $9::text) > 0 OR i.number::text = ltrim($9::text, '#')
       OR EXISTS (SELECT 1 FROM conv_comments c WHERE c.project_id = i.project_id AND c.subject_kind = 'issue' AND c.subject_key = (SELECT i.number::text)
             AND c.deleted_at IS NULL AND c.pending_by IS NULL AND strpos(lower(c.body), $9::text) > 0
             AND NOT EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = c.id AND h.kind = 'hidden')))
UNION ALL
SELECT 'proposal'::text, p.project_id, p.number, p.id, p.created_at, p.updated_at
FROM proposals p
WHERE $3::boolean AND p.project_id = ANY($1::uuid[])
  AND ($4::text = '' OR p.state = $4::text)
  AND ($5::text = '' OR lower(p.author_name) = lower($5::text))
  AND ($6::text = '' OR p.author_kind = $6::text)
  AND ($10::timestamptz IS NULL OR p.created_at >= $10::timestamptz)
  AND ($11::timestamptz IS NULL OR p.created_at < $11::timestamptz)
  AND ($12::timestamptz IS NULL OR p.updated_at >= $12::timestamptz)
  AND ($13::timestamptz IS NULL OR p.updated_at < $13::timestamptz)
  AND ($14::text = '' OR (p.state = 'open' AND p.draft = ($14::text = 'borrador')))
  -- Los de revisión, con las mismas condiciones que SearchProposals. De cada persona manda su último veredicto que no sea solo
  -- comentario; uno cerrado (retirado o descartado) no pesa.
  AND ($23::text = ''
       OR ($23::text = 'sin-revisar' AND NOT EXISTS (
            SELECT 1 FROM conv_comments c WHERE c.project_id = p.project_id AND c.subject_kind = 'proposal' AND c.subject_key = (SELECT p.number::text)
              AND c.role = 'comment' AND c.deleted_at IS NULL AND c.pending_by IS NULL AND lower(c.author_name) <> lower(p.author_name)))
       OR ($23::text = 'cambios-pedidos' AND EXISTS (
            SELECT 1 FROM proposal_verdicts v WHERE v.proposal_id = p.id AND v.verdict = 'request_changes' AND v.closed_at IS NULL
              AND NOT EXISTS (SELECT 1 FROM proposal_verdicts n WHERE n.proposal_id = v.proposal_id AND n.reviewer_id = v.reviewer_id
                    AND n.verdict <> 'comment' AND (n.created_at, n.id) > (v.created_at, v.id))))
       OR ($23::text = 'aprobada' AND EXISTS (
            SELECT 1 FROM proposal_verdicts v WHERE v.proposal_id = p.id AND v.verdict = 'approve' AND v.closed_at IS NULL AND v.rev = p.rev
              AND NOT EXISTS (SELECT 1 FROM proposal_verdicts n WHERE n.proposal_id = v.proposal_id AND n.reviewer_id = v.reviewer_id
                    AND n.verdict <> 'comment' AND (n.created_at, n.id) > (v.created_at, v.id)))
            AND NOT EXISTS (
            SELECT 1 FROM proposal_verdicts v WHERE v.proposal_id = p.id AND v.verdict = 'request_changes' AND v.closed_at IS NULL
              AND NOT EXISTS (SELECT 1 FROM proposal_verdicts n WHERE n.proposal_id = v.proposal_id AND n.reviewer_id = v.reviewer_id
                    AND n.verdict <> 'comment' AND (n.created_at, n.id) > (v.created_at, v.id)))))
  AND (NOT $24::boolean OR EXISTS (SELECT 1 FROM proposal_checks k WHERE k.proposal_id = p.id AND k.rev = p.rev AND k.name = 'aplica' AND k.state = 'fail'))
  AND (NOT $25::boolean OR EXISTS (SELECT 1 FROM proposal_auto_merges am WHERE am.project_id = p.project_id AND am.proposal_id = p.id))
  AND (NOT $27::boolean OR EXISTS (SELECT 1 FROM proposals x
        WHERE x.project_id = p.project_id AND (x.number = ANY(p.depends_on) OR x.number = p.below_number) AND x.state <> 'merged'))
  AND (NOT $8::boolean OR NOT EXISTS (SELECT 1 FROM label_applications la
        WHERE la.project_id = p.project_id AND la.subject_kind = 'proposal' AND la.subject_key = (SELECT p.number::text)))
  AND (cardinality($7::text[]) = 0 OR NOT EXISTS (
        SELECT 1 FROM unnest($7::text[]) AS want(name)
        WHERE NOT EXISTS (SELECT 1 FROM label_applications la JOIN labels l ON l.id = la.label_id
              WHERE la.project_id = p.project_id AND la.subject_kind = 'proposal' AND la.subject_key = (SELECT p.number::text) AND lower(l.name) = want.name)))
  AND ($9::text = '' OR strpos(lower(p.title), $9::text) > 0 OR p.number::text = ltrim($9::text, '#')
       OR EXISTS (SELECT 1 FROM conv_comments c WHERE c.project_id = p.project_id AND c.subject_kind = 'proposal' AND c.subject_key = (SELECT p.number::text)
             AND c.deleted_at IS NULL AND c.pending_by IS NULL AND strpos(lower(c.body), $9::text) > 0
             AND NOT EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = c.id AND h.kind = 'hidden')))
)
SELECT f.kind, f.project_id, f.number, count(*) OVER ()::bigint
FROM found f
ORDER BY
  CASE WHEN $20::text = 'antiguos' THEN f.created_at END ASC,
  CASE WHEN $20::text = 'actualizados' THEN f.updated_at END DESC,
  CASE WHEN $20::text = 'comentados' THEN (SELECT count(*) FROM conv_comments c WHERE c.project_id = f.project_id AND c.subject_kind = f.kind
       AND c.subject_key = (SELECT f.number::text) AND c.role = 'comment' AND c.deleted_at IS NULL AND c.pending_by IS NULL) END DESC,
  f.created_at DESC, f.id
LIMIT $21 OFFSET $22`

// Tickets devuelve hasta limit resultados a partir del puesto skip y cuántos cumplen en total (-1 si la página cae pasado el
// final y no se sabe). projects son los que quien busca puede leer. Los errores son ErrBusy, ErrQuota, ErrTicketsSlow o el que sea.
func Tickets(ctx context.Context, db DB, projects []uuid.UUID, f TicketFilter, skip, limit int) ([]TicketHit, int, error) {
	if len(projects) == 0 {
		return nil, 0, nil
	}
	done, err := turn(ctx)
	if err != nil {
		return nil, 0, err
	}
	defer done()
	when := func(t time.Time) *time.Time {
		if t.IsZero() {
			return nil
		}
		return &t
	}
	wall, cancel := context.WithTimeout(ctx, TicketsWall)
	defer cancel()
	failed := func(err error) ([]TicketHit, int, error) {
		if ctx.Err() == nil && wall.Err() != nil {
			return nil, 0, ErrTicketsSlow
		}
		return nil, 0, err
	}
	rows, err := db.Query(wall, ticketsSQL, projects, f.Issues, f.Proposals, f.State, f.Author, f.AuthorKind, append([]string{}, f.Labels...),
		f.NoLabel, f.Text, when(f.Since), when(f.Until), when(f.UpdatedSince), when(f.UpdatedUntil), f.Draft, f.Kind, f.TypeName, f.Reason,
		f.Assignee, f.AssigneeKind, f.Sort, limit, skip, f.Review, f.Stale, f.Waiting, f.Accepted, f.Blocked)
	if err != nil {
		return failed(err)
	}
	defer rows.Close()
	var out []TicketHit
	total := 0
	for rows.Next() {
		var kind string
		var h TicketHit
		var number int32
		var n int64
		if err := rows.Scan(&kind, &h.Project, &number, &n); err != nil {
			return failed(err)
		}
		h.Proposal, h.Number, total = kind == "proposal", int(number), int(n)
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		return failed(err)
	}
	if len(out) == 0 && skip > 0 {
		total = -1
	}
	return out, total, nil
}
