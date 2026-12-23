package codesearch

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/issues"
)

// Discusiones de varios proyectos a la vez (GET /api/v1/search/discussions). Gasta hueco y cuota como la de issues
// (tickets.go). No salen las ocultas ni las de proyectos con las discusiones apagadas, y un texto oculto o borrado no
// coincide, igual que en la lista de un proyecto (store/queries/comunidad.sql).

// DiscussionFilter es lo que se busca; lo vacío no filtra.
type DiscussionFilter struct {
	Text     string // en el título, en el texto o en las respuestas
	State    string // abierta o cerrada
	Answered string // «si» o «no»: solo preguntas, con o sin respuesta aceptada a la vista
	Author   string // quien la abrió
	Kind     string // tipo de categoría: general, pregunta, anuncio o encuesta
	Reason   string // motivo del cierre: resolved, outdated o duplicate

	HideAgents bool // sin las que abrió un agente (el chip «Ocultar agentes» de la lista de un proyecto)

	// Los de la caja (discusiones_filtros.go).
	AnsweredBy    string   // «agent» o «user»: quién escribió la respuesta aceptada
	AuthorKind    string   // «agent» o «user»: quién la abrió
	Authors       []string // la abrió cualquiera de ellos
	NotAuthors    []string
	Categories    []string // nombre corto o nombre de la categoría
	NotCategories []string
	LabelGroups   []string // todos los grupos; de cada uno (nombres separados por coma) basta una etiqueta
	NotLabels     []string
	NoLabel       bool
	Commenter     string
	Created       issues.DateRange
	Updated       issues.DateRange // la última actividad
	Sort          string           // "" (título primero y actividad) | actividad | recientes | antiguos | comentados | votos
	Org           string
	Projects      []string // nombre del proyecto u organización/proyecto
	Qualified     bool     // lo escrito llevaba algún filtro

	Viewer *uuid.UUID // quien mira: las de cuentas que bloqueó no salen ni cuentan
}

// DiscussionFound es una discusión hallada.
type DiscussionFound struct {
	Project                                       uuid.UUID
	Number                                        int
	Title, Category, State, Author, Kind, Snippet string
	Answered                                      *bool // nil si no es una pregunta
	LastActivityAt                                time.Time
}

const discussionMatch = `s.project_id = %s.project_id AND s.subject_kind = 'discussion' AND s.subject_key = %s.number::text AND s.pending_by IS NULL
  AND s.deleted_at IS NULL AND s.body ILIKE '%%' || $4::text || '%%'
  AND NOT EXISTS (SELECT 1 FROM conv_moderation sm WHERE sm.comment_id = s.id AND sm.kind = 'hidden')`

var discussionsSQL = `
WITH found AS (
  SELECT d.id, d.project_id, d.number, d.title, c.slug AS category, d.state, d.author_id, d.author_name, d.created_at, d.last_activity_at,
         CASE WHEN c.kind = 'pregunta' THEN ` + discussionAnswered + ` END AS answered
  FROM discussions d
  JOIN discussion_categories c ON c.id = d.category_id
  JOIN projects p ON p.id = d.project_id
  WHERE d.project_id = ANY($1) AND p.discussions_on AND NOT d.hidden
    AND ($2::text = '' OR d.state = $2::text)
    AND ($3::text = '' OR (c.kind = 'pregunta' AND ($3::text = 'si') = ` + discussionAnswered + `))
    AND ($9::text = '' OR c.kind = $9::text)
    AND ($8::text = '' OR d.author_id IN (SELECT fu.id FROM users fu WHERE lower(fu.handle) = lower($8::text)))
    AND ($4::text = '' OR d.title ILIKE '%' || $4::text || '%' OR EXISTS (SELECT 1 FROM conv_comments s WHERE ` + matchOf("d") + `))
    AND ($10::text = '' OR EXISTS (SELECT 1 FROM conv_comments a WHERE a.id = d.answer_comment_id AND a.project_id = d.project_id AND a.thread_id IS NULL
          AND a.deleted_at IS NULL AND a.author_kind = $10::text
          AND NOT EXISTS (SELECT 1 FROM conv_moderation m WHERE m.comment_id = a.id AND m.kind = 'hidden')))
    -- users.kind es person|agent y el filtro llega como user|agent.
    AND ($11::text = '' OR d.author_id IN (SELECT fu.id FROM users fu WHERE (fu.kind = 'agent') = ($11::text = 'agent')))
    AND (coalesce(cardinality($12::text[]), 0) = 0 OR d.author_id IN (SELECT fu.id FROM users fu WHERE lower(fu.handle) = ANY($12::text[])))
    AND (d.author_id IS NULL OR d.author_id NOT IN (SELECT fu.id FROM users fu WHERE lower(fu.handle) = ANY($13::text[])))
    AND (coalesce(cardinality($14::text[]), 0) = 0 OR lower(c.slug) = ANY($14::text[]) OR lower(c.name) = ANY($14::text[]))
    AND (coalesce(cardinality($15::text[]), 0) = 0 OR NOT (lower(c.slug) = ANY($15::text[]) OR lower(c.name) = ANY($15::text[])))
    AND NOT EXISTS (SELECT 1 FROM unnest($16::text[]) g WHERE NOT EXISTS (SELECT 1 FROM label_applications la JOIN labels l ON l.id = la.label_id
          WHERE ` + discussionLabel + ` AND lower(l.name) = ANY(string_to_array(g, ','))))
    AND NOT EXISTS (SELECT 1 FROM label_applications la JOIN labels l ON l.id = la.label_id
          WHERE ` + discussionLabel + ` AND lower(l.name) = ANY($17::text[]))
    AND (NOT $18::boolean OR NOT EXISTS (SELECT 1 FROM label_applications la WHERE ` + discussionLabel + `))
    AND ($19::text = '' OR EXISTS (SELECT 1 FROM conv_comments cm WHERE cm.project_id = d.project_id AND cm.subject_kind = 'discussion'
          AND cm.subject_key = (SELECT d.number::text) AND cm.role = 'comment' AND cm.deleted_at IS NULL AND cm.pending_by IS NULL
          AND cm.author_id IN (SELECT fu.id FROM users fu WHERE lower(fu.handle) = lower($19::text))
          AND NOT EXISTS (SELECT 1 FROM conv_moderation m WHERE m.comment_id = cm.id AND m.kind = 'hidden')))
    AND ($20::timestamptz IS NULL OR d.created_at >= $20::timestamptz)
    AND ($21::timestamptz IS NULL OR d.created_at < $21::timestamptz)
    AND ($22::timestamptz IS NULL OR d.last_activity_at >= $22::timestamptz)
    AND ($23::timestamptz IS NULL OR d.last_activity_at < $23::timestamptz)
    AND ($25::text = '' OR p.org_id IN (SELECT po.id FROM organizations po WHERE lower(po.slug) = $25::text))
    AND (coalesce(cardinality($26::text[]), 0) = 0 OR lower(p.slug) = ANY($26::text[])
          OR EXISTS (SELECT 1 FROM organizations po WHERE po.id = p.org_id AND lower(po.slug || '/' || p.slug) = ANY($26::text[])))
    -- De una cuenta bloqueada (o de sus agentes) no sale ni se cuenta nada.
    AND ($27::uuid IS NULL OR NOT EXISTS (SELECT 1 FROM users a JOIN user_blocks ub ON ub.blocked_id = coalesce(a.responsible_user_id, a.id)
          WHERE a.id = d.author_id
            AND ub.blocker_id = (SELECT coalesce(me.responsible_user_id, me.id) FROM users me WHERE me.id = $27::uuid)))
    AND ($28::text = '' OR d.close_reason = $28::text)
    AND (NOT $29::boolean OR NOT EXISTS (SELECT 1 FROM users au WHERE au.id = d.author_id AND au.kind = 'agent'))
), page AS (
  SELECT f.*, count(*) OVER () AS total, ($4::text <> '' AND f.title ILIKE '%' || $4::text || '%') AS in_title,
         row_number() OVER (ORDER BY
           (CASE $24::text
              WHEN '' THEN CASE WHEN $4::text <> '' AND f.title ILIKE '%' || $4::text || '%' THEN 1 ELSE 0 END
              WHEN 'comentados' THEN (SELECT count(*) FROM conv_comments n WHERE n.project_id = f.project_id AND n.subject_kind = 'discussion'
                     AND n.subject_key = f.number::text AND n.role = 'comment' AND n.deleted_at IS NULL AND n.pending_by IS NULL)
              WHEN 'votos' THEN (SELECT count(*) FROM discussion_votes v WHERE v.target_id = f.id)
              ELSE 0 END) DESC,
           (CASE WHEN $24::text = 'recientes' THEN f.created_at END) DESC,
           (CASE WHEN $24::text = 'antiguos' THEN f.created_at END) ASC,
           f.last_activity_at DESC, f.id) AS pos
  FROM found f
  ORDER BY pos
  LIMIT $6 OFFSET $7
)
SELECT g.project_id, g.number, g.title, g.category, g.state, g.author_name, coalesce(u.kind, 'user'), g.last_activity_at, g.answered,
       CASE WHEN $4::text = '' OR g.in_title THEN '' ELSE coalesce((
         SELECT regexp_replace(substr(s.body, greatest(strpos(lower(s.body), lower($5::text)) - 60, 1), 200), '\s+', ' ', 'g')
         FROM conv_comments s WHERE ` + matchOf("g") + `
         ORDER BY (s.role = 'description') DESC, s.created_at, s.id LIMIT 1), '') END,
       g.total
FROM page g LEFT JOIN users u ON u.id = g.author_id
ORDER BY g.pos`

const discussionLabel = `la.project_id = d.project_id AND la.subject_kind = 'discussion' AND la.subject_key = (SELECT d.number::text)`

const discussionAnswered = `EXISTS (SELECT 1 FROM conv_comments a WHERE a.id = d.answer_comment_id AND a.project_id = d.project_id AND a.thread_id IS NULL
  AND a.deleted_at IS NULL AND NOT EXISTS (SELECT 1 FROM conv_moderation m WHERE m.comment_id = a.id AND m.kind = 'hidden'))`

func matchOf(table string) string {
	return strings.NewReplacer("%s", table, "%%", "%").Replace(discussionMatch)
}

// folded es una copia en minúsculas, nunca nil: en SQL, `NOT IN` de un nulo no deja pasar nada.
func folded(vs []string) []string {
	out := make([]string, len(vs))
	for i, v := range vs {
		out[i] = strings.ToLower(v)
	}
	return out
}

func optionalTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// Discussions devuelve hasta limit discusiones a partir del puesto skip y cuántas cumplen (-1 si la página cae pasado el
// final). projects son los que quien busca puede leer. Los errores son ErrBusy, ErrQuota, ErrTicketsSlow o el que sea.
func Discussions(ctx context.Context, db DB, projects []uuid.UUID, f DiscussionFilter, skip, limit int) ([]DiscussionFound, int, error) {
	if len(projects) == 0 {
		return nil, 0, nil
	}
	done, err := turn(ctx)
	if err != nil {
		return nil, 0, err
	}
	defer done()
	wall, cancel := context.WithTimeout(ctx, TicketsWall)
	defer cancel()
	failed := func(err error) ([]DiscussionFound, int, error) {
		if ctx.Err() == nil && wall.Err() != nil {
			return nil, 0, ErrTicketsSlow
		}
		return nil, 0, err
	}
	// El % y el _ de lo escrito son texto, no comodines de ILIKE.
	like := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(f.Text)
	rows, err := db.Query(wall, discussionsSQL, projects, f.State, f.Answered, like, f.Text, limit, skip, f.Author, f.Kind,
		f.AnsweredBy, f.AuthorKind, folded(f.Authors), folded(f.NotAuthors), folded(f.Categories), folded(f.NotCategories),
		folded(f.LabelGroups), folded(f.NotLabels), f.NoLabel, f.Commenter, optionalTime(f.Created.From), optionalTime(f.Created.To),
		optionalTime(f.Updated.From), optionalTime(f.Updated.To), f.Sort, strings.ToLower(f.Org), folded(f.Projects), f.Viewer,
		f.Reason, f.HideAgents)
	if err != nil {
		return failed(err)
	}
	defer rows.Close()
	var out []DiscussionFound
	total := 0
	for rows.Next() {
		var h DiscussionFound
		var number int32
		var n int64
		if err := rows.Scan(&h.Project, &number, &h.Title, &h.Category, &h.State, &h.Author, &h.Kind, &h.LastActivityAt, &h.Answered, &h.Snippet, &n); err != nil {
			return failed(err)
		}
		h.Number, total = int(number), int(n)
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
