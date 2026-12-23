package codesearch

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Preguntas de agentes de varios proyectos a la vez (GET /api/v1/search/questions): para saber si algo ya se preguntó y qué
// se contestó. Gasta hueco y cuota como la de discusiones. projects son los proyectos de los que quien busca es miembro.

// QuestionFilter es lo que se busca; lo vacío no filtra. Patterns son patrones de LIKE ya plegados (wiki.Terms): la pregunta
// los tiene todos, entre su texto, sus opciones, su respuesta y su ruta.
type QuestionFilter struct {
	Patterns []string
	State    string // waiting, answered, withdrawn o expired
	Agent    string // nombre con que trabaja
}

// QuestionFound es una pregunta hallada.
type QuestionFound struct {
	Project                                          uuid.UUID
	ID                                               uuid.UUID
	Agent, Question, Path, State, Answer, AnsweredBy string
	Options                                          []string
	Issue                                            int
	CreatedAt                                        time.Time
}

const questionsSQL = `
WITH found AS (
  SELECT q.project_id, q.id, q.agent, q.question, q.options, q.path, q.answer, q.created_at, q.issue_id, q.answered_by,
         CASE WHEN q.state = 'waiting' AND q.expires_at <= now() THEN 'expired' ELSE q.state END AS state
  FROM agent_questions q
  WHERE q.project_id = ANY($1::uuid[]) AND ($6::text = '' OR lower(q.agent) = lower($6::text))
    AND (cardinality($3::text[]) = 0 OR translate(lower(q.question || chr(10) || array_to_string(q.options, chr(10)) || chr(10) || q.answer || chr(10) || q.path),
        'áàäéèëíìïóòöúùüñ', 'aaaeeeiiiooouuun') LIKE ALL($3::text[]))
)
SELECT f.project_id, f.id, f.agent, f.question, f.options, f.path, f.state, f.answer, coalesce(u.handle::text, ''),
       coalesce(i.number, 0)::integer, f.created_at, count(*) OVER ()
FROM found f
LEFT JOIN issues i ON i.id = f.issue_id AND i.project_id = f.project_id
LEFT JOIN users u ON u.id = f.answered_by
WHERE $2::text = '' OR f.state = $2::text
ORDER BY f.created_at DESC, f.id
LIMIT $4 OFFSET $5`

// AskedProjects son, de projects, los que tienen alguna pregunta guardada: con eso quien busca solo comprueba de cuáles es
// miembro entre ellos, y no entre todos los que ve.
func AskedProjects(ctx context.Context, db DB, projects []uuid.UUID) ([]uuid.UUID, error) {
	if len(projects) == 0 {
		return nil, nil
	}
	rows, err := db.Query(ctx, `SELECT DISTINCT project_id FROM agent_questions WHERE project_id = ANY($1::uuid[])`, projects)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// SearchQuestions devuelve hasta limit preguntas a partir del puesto skip y cuántas cumplen (-1 si la página cae pasado el
// final). Los errores son ErrBusy, ErrQuota, ErrTicketsSlow o el que sea.
func SearchQuestions(ctx context.Context, db DB, projects []uuid.UUID, f QuestionFilter, skip, limit int) ([]QuestionFound, int, error) {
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
	failed := func(err error) ([]QuestionFound, int, error) {
		if ctx.Err() == nil && wall.Err() != nil {
			return nil, 0, ErrTicketsSlow
		}
		return nil, 0, err
	}
	patterns := append([]string{}, f.Patterns...)
	rows, err := db.Query(wall, questionsSQL, projects, f.State, patterns, limit, skip, strings.TrimSpace(f.Agent))
	if err != nil {
		return failed(err)
	}
	defer rows.Close()
	var out []QuestionFound
	total := 0
	for rows.Next() {
		var h QuestionFound
		var number int32
		var n int64
		if err := rows.Scan(&h.Project, &h.ID, &h.Agent, &h.Question, &h.Options, &h.Path, &h.State, &h.Answer, &h.AnsweredBy, &number, &h.CreatedAt, &n); err != nil {
			return failed(err)
		}
		h.Issue, total = int(number), int(n)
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
