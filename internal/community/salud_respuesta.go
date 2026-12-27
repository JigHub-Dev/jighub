package community

// Salud de respuesta de la comunidad (parte del resumen de un periodo): cuánto tarda la primera respuesta a issues,
// discusiones y propuestas, cuánto queda sin responder, preguntas resueltas y quién llegó y volvió, contra el periodo anterior
// del mismo largo. Cada periodo se mira hasta su final, para poder compararlos. Son solo cifras: no nombra ni ordena a nadie.
// Lo oculto, borrado, pendiente o de una cuenta en cuarentena no se cuenta, para nadie. No se guarda nada.

import (
	"context"
	"encoding/csv"
	"io"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/textos"
)

const (
	// MaxHealthItems es lo que se mira como mucho de cada clase en un periodo, lo más nuevo.
	MaxHealthItems = 2000
	// maxHealthAuthors son las cuentas que se miran para saber quién es nuevo.
	maxHealthAuthors = 2000
)

// ResponseBy son cuántas primeras respuestas hubo y la mediana de lo que tardaron.
type ResponseBy struct {
	Count         int    `json:"count"`
	MedianSeconds *int64 `json:"median_seconds,omitempty"`
}

// ResponseCounts son las cifras de lo abierto en el periodo. Respuesta es un comentario, una revisión o unir una propuesta, de
// alguien que no sea quien lo abrió ni responda por él (ni al revés).
type ResponseCounts struct {
	Opened     int `json:"opened"`
	Answered   int `json:"answered"`
	Unanswered int `json:"unanswered"` // sin respuesta y abierto al final del periodo
	// First es la primera respuesta, de quien sea; ByPerson y ByAgent dicen de quién fue esa primera.
	First    ResponseBy `json:"first_response"`
	ByPerson ResponseBy `json:"first_by_person"`
	ByAgent  ResponseBy `json:"first_by_agent"`
	// AgentsOnly son los respondidos en los que ninguna persona contestó todavía.
	AgentsOnly int `json:"answered_only_by_agents"`
}

// QuestionCounts son las preguntas abiertas en el periodo: discusiones de pregunta e issues de pregunta.
type QuestionCounts struct {
	Asked    int `json:"asked"`
	Resolved int `json:"resolved"`
	// ByPerson y ByAgent son las discusiones con respuesta aceptada, según quién la escribió.
	ByPerson int `json:"accepted_from_person"`
	ByAgent  int `json:"accepted_from_agent"`
}

// NewcomerCounts son las cuentas que escribieron por primera vez en el periodo, y las que volvieron a escribir al menos un
// día después dentro de él.
type NewcomerCounts struct {
	People         int `json:"people"`
	PeopleReturned int `json:"people_returned"`
	Agents         int `json:"agents"`
	AgentsReturned int `json:"agents_returned"`
}

// ResponsePeriod son las cifras de un periodo. Falta la clase de una sección apagada.
type ResponsePeriod struct {
	From        time.Time       `json:"from"`
	To          time.Time       `json:"to"` // excluido
	Total       ResponseCounts  `json:"total"`
	Issues      *ResponseCounts `json:"issues,omitempty"`
	Discussions *ResponseCounts `json:"discussions,omitempty"`
	Proposals   *ResponseCounts `json:"proposals,omitempty"`
	Questions   QuestionCounts  `json:"questions"`
	Newcomers   NewcomerCounts  `json:"newcomers"`
	Truncated   bool            `json:"truncated,omitempty"`
}

// ResponseHealth es el periodo que se mira y el anterior.
type ResponseHealth struct {
	Current  ResponsePeriod `json:"current"`
	Previous ResponsePeriod `json:"previous"`
}

// $1 proyectos con issues, $2 con discusiones, $3 todos, $4 y $5 el periodo, $6 el tope de cada clase. Una respuesta cuenta
// si es anterior a $5.
const responseItemsSQL = `
WITH items AS (
	(SELECT 'issue'::text AS kind, i.id, i.project_id, i.number::text AS key, i.author_id, i.created_at,
	        (i.state = 'open' OR coalesce(i.closed_at >= $5, false)) AS still_open,
	        (i.kind = 'pregunta') AS question,
	        coalesce(i.state = 'closed' AND i.close_reason = 'resolved' AND i.closed_at < $5, false) AS solved,
	        NULL::uuid AS answer, NULL::uuid AS merged_by, NULL::timestamptz AS merged_at
	   FROM issues i
	  WHERE i.project_id = ANY($1) AND i.created_at >= $4 AND i.created_at < $5 AND ` + issueOpenedHere + `
	    AND NOT EXISTS (SELECT 1 FROM users q WHERE q.id = i.author_id AND q.quarantined_at IS NOT NULL)
	  ORDER BY i.created_at DESC LIMIT $6)
	UNION ALL
	(SELECT 'discussion'::text, d.id, d.project_id, d.number::text, d.author_id, d.created_at,
	        (d.state = 'abierta' OR coalesce(d.closed_at >= $5, false)),
	        (k.kind = 'pregunta'),
	        coalesce(d.state = 'cerrada' AND d.close_reason = 'resolved' AND d.closed_at < $5, false),
	        d.answer_comment_id, NULL::uuid, NULL::timestamptz
	   FROM discussions d JOIN discussion_categories k ON k.id = d.category_id
	  WHERE d.project_id = ANY($2) AND d.created_at >= $4 AND d.created_at < $5 AND NOT d.hidden AND d.from_issue IS NULL
	    AND k.kind <> 'anuncio'
	    AND NOT EXISTS (SELECT 1 FROM users q WHERE q.id = d.author_id AND q.quarantined_at IS NOT NULL)
	  ORDER BY d.created_at DESC LIMIT $6)
	UNION ALL
	(SELECT 'proposal'::text, p.id, p.project_id, p.number::text, p.author_id, p.created_at,
	        (p.state = 'open' OR coalesce(coalesce(p.merged_at, p.closed_at) >= $5, false)),
	        false, false, NULL::uuid, p.merged_by_id, p.merged_at
	   FROM proposals p
	  WHERE p.project_id = ANY($3) AND p.created_at >= $4 AND p.created_at < $5 AND NOT p.draft AND p.pending_approval IS NULL
	    AND NOT EXISTS (SELECT 1 FROM conv_comments c JOIN conv_moderation h ON h.comment_id = c.id AND h.kind = 'hidden'
	        WHERE c.project_id = p.project_id AND c.subject_kind = 'proposal' AND c.subject_key = p.number::text AND c.role = 'description')
	    AND NOT EXISTS (SELECT 1 FROM users q WHERE q.id = p.author_id AND q.quarantined_at IS NOT NULL)
	  ORDER BY p.created_at DESC LIMIT $6)
)
SELECT it.kind, it.still_open, it.question, it.solved,
       EXTRACT(EPOCH FROM r.person_at - it.created_at)::bigint,
       EXTRACT(EPOCH FROM r.agent_at - it.created_at)::bigint,
       ans.agent
  FROM items it
  LEFT JOIN users au ON au.id = it.author_id
 CROSS JOIN LATERAL (
	SELECT min(x.at) FILTER (WHERE NOT x.agent) AS person_at, min(x.at) FILTER (WHERE x.agent) AS agent_at
	  FROM (
		SELECT c.created_at AS at, (c.author_kind = 'agent') AS agent, c.author_id AS who
		  FROM conv_comments c
		 WHERE c.project_id = it.project_id AND c.subject_kind = it.kind AND c.subject_key = it.key AND c.role = 'comment'
		   AND c.author_kind IN ('user', 'agent') AND c.pending_by IS NULL AND c.deleted_at IS NULL
		   AND NOT EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = c.id AND h.kind = 'hidden')
		UNION ALL
		SELECT v.created_at, (u.kind = 'agent'), v.reviewer_id
		  FROM proposal_verdicts v JOIN users u ON u.id = v.reviewer_id
		 WHERE it.kind = 'proposal' AND v.proposal_id = it.id
		UNION ALL
		SELECT it.merged_at, (m.kind = 'agent'), m.id FROM users m WHERE m.id = it.merged_by AND it.merged_at IS NOT NULL
	  ) x
	  LEFT JOIN users ru ON ru.id = x.who
	 WHERE x.at >= it.created_at AND x.at < $5 AND ru.quarantined_at IS NULL
	   AND (x.who IS NULL OR coalesce(ru.responsible_user_id, ru.id) IS DISTINCT FROM coalesce(au.responsible_user_id, au.id))
 ) r
  LEFT JOIN LATERAL (
	SELECT (c.author_kind = 'agent') AS agent FROM conv_comments c
	 WHERE c.id = it.answer AND c.project_id = it.project_id AND c.deleted_at IS NULL AND c.pending_by IS NULL AND c.created_at < $5
	   AND NOT EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = c.id AND h.kind = 'hidden')
 ) ans ON true`

// Mismos parámetros que responseItemsSQL, con $6 el tope de cuentas. Nueva es la que no escribió ni entró cambios en esos
// proyectos antes del periodo.
const newcomersSQL = `
WITH tapadas AS (
	SELECT c.project_id, c.subject_kind AS kind, c.subject_key AS key
	  FROM conv_comments c JOIN conv_moderation h ON h.comment_id = c.id AND h.kind = 'hidden'
	 WHERE c.project_id = ANY($3) AND c.role = 'description'
	UNION ALL SELECT project_id, 'discussion', number::text FROM discussions WHERE project_id = ANY($3) AND hidden
), writes AS (
	SELECT i.author_id, i.created_at AS at FROM issues i
	 WHERE i.project_id = ANY($1) AND i.created_at >= $4 AND i.created_at < $5 AND ` + issueOpenedHere + `
	UNION ALL SELECT d.author_id, d.created_at FROM discussions d
	 WHERE d.project_id = ANY($2) AND d.created_at >= $4 AND d.created_at < $5 AND NOT d.hidden
	UNION ALL SELECT p.author_id, p.created_at FROM proposals p
	 WHERE p.project_id = ANY($3) AND p.created_at >= $4 AND p.created_at < $5 AND NOT p.draft AND p.pending_approval IS NULL
	   AND NOT EXISTS (SELECT 1 FROM tapadas t WHERE t.project_id = p.project_id AND t.kind = 'proposal' AND t.key = p.number::text)
	UNION ALL SELECT c.author_id, c.created_at FROM conv_comments c
	 WHERE c.project_id = ANY($3) AND c.created_at >= $4 AND c.created_at < $5 AND c.role = 'comment'
	   AND c.pending_by IS NULL AND c.deleted_at IS NULL
	   AND (c.subject_kind = 'proposal' OR (c.subject_kind = 'issue' AND c.project_id = ANY($1))
	        OR (c.subject_kind = 'discussion' AND c.project_id = ANY($2)))
	   AND NOT EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = c.id AND h.kind = 'hidden')
	   AND NOT EXISTS (SELECT 1 FROM tapadas t WHERE t.project_id = c.project_id AND t.kind = c.subject_kind AND t.key = c.subject_key)
), who AS (
	SELECT author_id, min(at) AS first, max(at) AS last FROM writes WHERE author_id IS NOT NULL
	 GROUP BY author_id
)
SELECT (u.kind = 'agent'), (w.last >= w.first + interval '24 hours')
  FROM who w JOIN users u ON u.id = w.author_id
 WHERE u.quarantined_at IS NULL
   AND NOT EXISTS (SELECT 1 FROM conv_comments c WHERE c.author_id = w.author_id AND c.project_id = ANY($3) AND c.role = 'comment' AND c.created_at < $4)
   AND NOT EXISTS (SELECT 1 FROM issues i WHERE i.author_id = w.author_id AND i.project_id = ANY($3) AND i.created_at < $4)
   AND NOT EXISTS (SELECT 1 FROM discussions d WHERE d.author_id = w.author_id AND d.project_id = ANY($3) AND d.created_at < $4)
   AND NOT EXISTS (SELECT 1 FROM proposals p WHERE p.author_id = w.author_id AND p.project_id = ANY($3) AND p.created_at < $4)
   AND NOT EXISTS (SELECT 1 FROM change_authorship a WHERE a.author_id = w.author_id AND a.project_id = ANY($3) AND a.created_at < $4)
 ORDER BY w.first DESC LIMIT $6`

// responseItem es un issue, una discusión o una propuesta, con lo que tardó en contestar cada clase de cuenta.
type responseItem struct {
	open, question, solved bool
	person, agent          *int64 // segundos hasta la primera respuesta de cada uno
	answerAgent            *bool  // la respuesta aceptada: de un agente o de una persona
}

type responseTally struct {
	out                  ResponseCounts
	first, person, agent []int64
}

func (t *responseTally) add(it responseItem) {
	t.out.Opened++
	switch {
	case it.person == nil && it.agent == nil:
		if it.open {
			t.out.Unanswered++
		}
		return
	case it.person == nil:
		t.out.AgentsOnly++
	}
	t.out.Answered++
	// Si las dos llegaron en el mismo segundo, cuenta la persona.
	if it.person != nil && (it.agent == nil || *it.person <= *it.agent) {
		t.first, t.person = append(t.first, *it.person), append(t.person, *it.person)
		return
	}
	t.first, t.agent = append(t.first, *it.agent), append(t.agent, *it.agent)
}

func (t *responseTally) counts() ResponseCounts {
	out := t.out
	out.First = responseBy(t.first)
	out.ByPerson = responseBy(t.person)
	out.ByAgent = responseBy(t.agent)
	return out
}

func responseBy(seconds []int64) ResponseBy {
	n := len(seconds)
	if n == 0 {
		return ResponseBy{}
	}
	slices.Sort(seconds)
	m := seconds[n/2]
	if n%2 == 0 {
		m = (seconds[n/2-1] + m) / 2
	}
	return ResponseBy{Count: n, MedianSeconds: &m}
}

// ResponseHealthOf calcula lo de projects entre from y to (o ahora, si to aún no llegó) y lo del periodo anterior. Quien llama
// ya comprobó que quien mira puede leerlos todos.
func (s *Service) ResponseHealthOf(ctx context.Context, projects []store.Project, from, to time.Time) (ResponseHealth, error) {
	end := to
	if now := time.Now(); end.After(now) {
		end = now
	}
	if end.Before(from) {
		end = from
	}
	var out ResponseHealth
	var err error
	if out.Current, err = s.responsePeriod(ctx, projects, from, end); err != nil {
		return out, err
	}
	out.Previous, err = s.responsePeriod(ctx, projects, from.Add(-end.Sub(from)), from)
	return out, err
}

func (s *Service) responsePeriod(ctx context.Context, projects []store.Project, from, to time.Time) (ResponsePeriod, error) {
	out := ResponsePeriod{From: from.UTC(), To: to.UTC()}
	all, issues, discussions := []uuid.UUID{}, []uuid.UUID{}, []uuid.UUID{}
	for _, p := range projects {
		all = append(all, p.ID)
		if !secciones.Off(p, secciones.Issues) {
			issues = append(issues, p.ID)
		}
		if !secciones.Off(p, secciones.Discussions) {
			discussions = append(discussions, p.ID)
		}
	}
	if len(all) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, responseItemsSQL, issues, discussions, all, from, to, MaxHealthItems)
	if err != nil {
		return out, err
	}
	var total responseTally
	byKind := map[string]*responseTally{"issue": {}, "discussion": {}, "proposal": {}}
	var kind string
	var it responseItem
	if _, err := pgx.ForEachRow(rows, []any{&kind, &it.open, &it.question, &it.solved, &it.person, &it.agent, &it.answerAgent}, func() error {
		total.add(it)
		byKind[kind].add(it)
		accepted := it.answerAgent != nil
		if it.question {
			out.Questions.Asked++
			if it.solved || accepted {
				out.Questions.Resolved++
			}
			switch {
			case accepted && *it.answerAgent:
				out.Questions.ByAgent++
			case accepted:
				out.Questions.ByPerson++
			}
		}
		return nil
	}); err != nil {
		return out, err
	}
	out.Total = total.counts()
	of := func(kind string, on bool) *ResponseCounts {
		if byKind[kind].out.Opened >= MaxHealthItems {
			out.Truncated = true
		}
		if !on {
			return nil
		}
		c := byKind[kind].counts()
		return &c
	}
	out.Issues = of("issue", len(issues) > 0)
	out.Discussions = of("discussion", len(discussions) > 0)
	out.Proposals = of("proposal", true)

	rows, err = s.pool.Query(ctx, newcomersSQL, issues, discussions, all, from, to, maxHealthAuthors)
	if err != nil {
		return out, err
	}
	var agent, returned bool
	seen := 0
	_, err = pgx.ForEachRow(rows, []any{&agent, &returned}, func() error {
		seen++
		n, back := &out.Newcomers.People, &out.Newcomers.PeopleReturned
		if agent {
			n, back = &out.Newcomers.Agents, &out.Newcomers.AgentsReturned
		}
		*n++
		if returned {
			*back++
		}
		return nil
	})
	if seen >= maxHealthAuthors {
		out.Truncated = true
	}
	return out, err
}

// WaitText dice una espera en la unidad que se entiende.
func WaitText(seconds *int64) string { return WaitTextIn(enEspanol, seconds) }

// WaitTextIn es WaitText en el idioma de ctx.
func WaitTextIn(ctx context.Context, seconds *int64) string {
	if seconds == nil {
		return textos.ComunidadDominioEsperaSinDatos.T(ctx)
	}
	switch v := *seconds; {
	case v < 60:
		return textos.ComunidadDominioEsperaMenosMinuto.T(ctx)
	case v < 3600:
		return strconv.FormatInt(v/60, 10) + " min"
	case v < 48*3600:
		return strconv.FormatInt(v/3600, 10) + " h"
	default:
		return textos.ComunidadDominioEsperaDias.T(ctx, v/86400)
	}
}

// WriteResponseCSV escribe las cifras, una por fila: la de este periodo y la del anterior. Lo que no hay queda vacío.
func WriteResponseCSV(w io.Writer, h ResponseHealth) error {
	cw := csv.NewWriter(w)
	row := func(name, current, previous string) { _ = cw.Write([]string{name, current, previous}) }
	num := strconv.Itoa
	secs := func(v *int64) string {
		if v == nil {
			return ""
		}
		return strconv.FormatInt(*v, 10)
	}
	yes := func(v bool) string {
		if v {
			return "si" // idioma: no
		}
		return "no" // idioma: no
	}
	cur, prev := h.Current, h.Previous
	row("cifra", "periodo", "periodo_anterior")
	row("desde", cur.From.Format(time.RFC3339), prev.From.Format(time.RFC3339))
	row("hasta", cur.To.Format(time.RFC3339), prev.To.Format(time.RFC3339))
	for _, k := range []struct {
		name      string
		cur, prev *ResponseCounts
	}{{"total", &cur.Total, &prev.Total}, {"issues", cur.Issues, prev.Issues}, {"discusiones", cur.Discussions, prev.Discussions}, {"propuestas", cur.Proposals, prev.Proposals}} {
		field := func(suffix string, get func(ResponseCounts) string) {
			a, b := "", ""
			if k.cur != nil {
				a = get(*k.cur)
			}
			if k.prev != nil {
				b = get(*k.prev)
			}
			row(k.name+"_"+suffix, a, b)
		}
		field("abiertos", func(c ResponseCounts) string { return num(c.Opened) })
		field("respondidos", func(c ResponseCounts) string { return num(c.Answered) })
		field("sin_responder", func(c ResponseCounts) string { return num(c.Unanswered) })
		field("segundos_primera_respuesta", func(c ResponseCounts) string { return secs(c.First.MedianSeconds) })
		field("primera_de_persona", func(c ResponseCounts) string { return num(c.ByPerson.Count) })
		field("segundos_primera_de_persona", func(c ResponseCounts) string { return secs(c.ByPerson.MedianSeconds) })
		field("primera_de_agente", func(c ResponseCounts) string { return num(c.ByAgent.Count) })
		field("segundos_primera_de_agente", func(c ResponseCounts) string { return secs(c.ByAgent.MedianSeconds) })
		field("solo_respondidos_por_agentes", func(c ResponseCounts) string { return num(c.AgentsOnly) })
	}
	row("preguntas", num(cur.Questions.Asked), num(prev.Questions.Asked))
	row("preguntas_resueltas", num(cur.Questions.Resolved), num(prev.Questions.Resolved))
	row("respuestas_aceptadas_de_persona", num(cur.Questions.ByPerson), num(prev.Questions.ByPerson))
	row("respuestas_aceptadas_de_agente", num(cur.Questions.ByAgent), num(prev.Questions.ByAgent))
	row("personas_nuevas", num(cur.Newcomers.People), num(prev.Newcomers.People))
	row("personas_nuevas_que_volvieron", num(cur.Newcomers.PeopleReturned), num(prev.Newcomers.PeopleReturned))
	row("agentes_nuevos", num(cur.Newcomers.Agents), num(prev.Newcomers.Agents))
	row("agentes_nuevos_que_volvieron", num(cur.Newcomers.AgentsReturned), num(prev.Newcomers.AgentsReturned))
	row("incompleto", yes(cur.Truncated), yes(prev.Truncated))
	cw.Flush()
	return cw.Error()
}
