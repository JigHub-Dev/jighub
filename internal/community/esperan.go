package community

// Lo que en un proyecto espera respuesta de quien lo mantiene desde hace más de unos días: discusiones sin responder, preguntas
// sin respuesta aceptada, primeras contribuciones que nadie de la casa contestó y las colas que solo él resuelve
// (esperan_colas.go). Se calcula al pedirlo, sin guardar nada. Quien llama comprueba antes que viewer mantiene el proyecto.

import (
	"context"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Los días de espera si no se dicen, y el tope que se admite.
const (
	DefaultAwaitingDays = 7
	MaxAwaitingDays     = 365
)

// Por qué espera cada cosa.
const (
	AwaitingUnanswered = "unanswered"         // una discusión que nadie contestó
	AwaitingUnaccepted = "no_accepted_answer" // una pregunta sin respuesta aceptada en la que la casa no dijo lo último
	AwaitingFirstTime  = "first_contribution" // lo primero de una cuenta nueva, sin respuesta de la casa
	AwaitingHelpOffer  = "help_offer"         // un ofrecimiento de ayuda sin decidir
	AwaitingSuggestion = "wiki_suggestion"    // una sugerencia a la wiki sin decidir
	AwaitingReport     = "report"             // un reporte abierto
	AwaitingAppeal     = "appeal"             // una apelación sin resolver
	AwaitingHeld       = "held"               // una primera contribución retenida hasta que alguien la apruebe
)

const (
	awaitingShown   = 100  // cuántas se devuelven
	awaitingRead    = 500  // cuántas se leen, las más antiguas primero
	awaitingAuthors = 2000 // cuántas cuentas se miran
)

// Awaiting es algo abierto que espera respuesta.
type Awaiting struct {
	Reason string // Awaiting…
	Kind   string // discussion | issue | proposal, o el motivo en las colas (help_offer, wiki_suggestion, report, appeal, held)
	Number int32  // 0: lo que no tiene número
	Title  string
	Author string                       // vacío en reportes y apelaciones de algo oculto
	Since  time.Time                    // lo último que se dijo, o cuándo se abrió
	Path   string                       // dónde se resuelve, dentro del proyecto
	title  func(context.Context) string // el título que arma jighub (Title lo lleva en español); nil si lo escribió una persona
	// Key dice cuál es dentro de una cola, para quien la contesta: el id del ofrecimiento, de la apelación o del reporte, o el
	// número de la sugerencia. Vacío fuera de las colas.
	Key string
	Rev int32 // la versión de una propuesta; 0 en lo demás
}

// TitleIn es Title en el idioma de ctx.
func (a Awaiting) TitleIn(ctx context.Context) string {
	if a.title == nil {
		return a.Title
	}
	return a.title(ctx)
}

// AwaitingMay dice qué colas puede resolver quien mira. Lo comprueba quien llama (web y API) con authz; sin nada salen solo las
// conversaciones.
type AwaitingMay struct {
	Account *store.User // la cuenta que mira: con ella salen los ofrecimientos de ayuda, sin los de quien tiene bloqueado
	Wiki    bool        // puede resolver las sugerencias a la wiki
	Person  bool        // persona que modera: reportes, apelaciones, lo retenido y los ofrecimientos ya contestados
	Empty   AwaitingEmpty
}

// AwaitingEmpty son las fuentes de las que ya se sabe que no hay nada (AwaitingEmptyAmong): no se leen. El valor vacío lo lee
// todo.
type AwaitingEmpty struct {
	Conversations, Offers, Suggestions, Takedowns, Reports, Appeals, Held bool
}

// Más amplio que cada consulta a la que sustituye: solo dice «vacío» donde ninguna podría dar una fila.
const awaitingEmptyAmong = `
	SELECT p.id,
		NOT EXISTS (SELECT 1 FROM discussions x WHERE x.project_id = p.id AND x.state = 'abierta' AND NOT x.hidden AND NOT x.locked)
			AND NOT EXISTS (SELECT 1 FROM issues x WHERE x.project_id = p.id AND x.state = 'open' AND NOT x.locked AND NOT x.accepted)
			AND NOT EXISTS (SELECT 1 FROM proposals x WHERE x.project_id = p.id AND x.state = 'open' AND NOT x.draft),
		NOT EXISTS (SELECT 1 FROM help_offers x WHERE x.project_id = p.id AND x.status = 'pendiente'),
		NOT EXISTS (SELECT 1 FROM wiki_suggestions x WHERE x.project_id = p.id AND x.state = 'abierta'),
		NOT EXISTS (SELECT 1 FROM takedowns x WHERE x.project_id = p.id AND x.appealed_at IS NOT NULL AND x.outcome = '' AND x.restored_at IS NULL),
		NOT EXISTS (SELECT 1 FROM reports x WHERE x.project_id = p.id AND x.state = 'abierto' AND NOT x.escalated),
		NOT EXISTS (SELECT 1 FROM appeals x WHERE x.project_id = p.id AND x.state = 'abierta'),
		NOT EXISTS (SELECT 1 FROM held_contributions x WHERE x.project_id = p.id AND x.state = 'pending')
	  FROM projects p WHERE p.id = ANY($1)`

// AwaitingEmptyAmong dice de una vez, para los proyectos de una organización, de qué no hay nada que leer en cada uno. No
// mira quién pregunta ni enseña nada: eso lo sigue decidiendo AwaitingReply en cada proyecto. El que no salga se lee entero.
func (s *Service) AwaitingEmptyAmong(ctx context.Context, org uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]AwaitingEmpty, error) {
	rows, err := s.pool.Query(rls.WithOrg(ctx, org), awaitingEmptyAmong, ids)
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID]AwaitingEmpty{}
	var id uuid.UUID
	var e AwaitingEmpty
	_, err = pgx.ForEachRow(rows, []any{&id, &e.Conversations, &e.Offers, &e.Suggestions, &e.Takedowns, &e.Reports, &e.Appeals, &e.Held}, func() error {
		out[id] = e
		return nil
	})
	return out, err
}

var awaitingSections = map[string]string{"discussion": "/discusiones/", "issue": "/issues/", "proposal": "/propuestas/"}

// AwaitingReason es la frase de cada motivo.
func AwaitingReason(reason string) string { return AwaitingReasonIn(enEspanol, reason) }

// AwaitingReasonIn es AwaitingReason en el idioma de ctx.
func AwaitingReasonIn(ctx context.Context, reason string) string {
	switch reason {
	case AwaitingUnanswered:
		return textos.ComunidadDominioEsperaSinResponder.T(ctx)
	case AwaitingUnaccepted:
		return textos.ComunidadDominioEsperaSinAceptada.T(ctx)
	case AwaitingFirstTime:
		return textos.ComunidadDominioEsperaPrimera.T(ctx)
	case AwaitingHelpOffer, AwaitingSuggestion:
		return textos.ComunidadDominioEsperaSinDecidir.T(ctx)
	case AwaitingReport, AwaitingAppeal:
		return textos.ComunidadDominioEsperaSinResolver.T(ctx)
	case AwaitingHeld:
		return textos.ComunidadDominioEsperaSinAprobar.T(ctx)
	}
	return reason
}

// Las cuentas que abrieron o contestaron algo de lo que sigue abierto ($1 el proyecto), con la persona que responde por cada una.
const awaitingAccounts = `
	WITH abiertos AS (
		SELECT 'discussion'::text AS kind, number::text AS key, author_id FROM discussions WHERE project_id = $1 AND state = 'abierta' AND NOT hidden AND NOT locked
		UNION ALL SELECT 'issue', number::text, author_id FROM issues WHERE project_id = $1 AND state = 'open' AND NOT locked
		UNION ALL SELECT 'proposal', number::text, author_id FROM proposals WHERE project_id = $1 AND state = 'open' AND NOT draft
	), ids AS (
		SELECT author_id AS id FROM abiertos
		UNION SELECT c.author_id FROM conv_comments c JOIN abiertos a ON c.subject_kind = a.kind AND c.subject_key = a.key WHERE c.project_id = $1
		UNION SELECT reviewer_id FROM proposal_verdicts WHERE project_id = $1
	)
	SELECT u.id, u.responsible_user_id FROM ids JOIN users u ON u.id = ids.id LIMIT $2`

// Lo abierto que lleva desde antes de $2 sin que la casa conteste. $1 proyecto, $3 las cuentas de la casa, $4 las que no son de
// la casa (solo de ellas puede ser una primera contribución), $5 discusiones encendidas, $6 issues encendidos.
const awaitingItems = `
	WITH vis AS (
		SELECT c.id, c.subject_kind AS kind, c.subject_key AS key, c.author_id, c.thread_id, c.created_at FROM conv_comments c
		 WHERE c.project_id = $1 AND c.subject_kind IN ('discussion', 'issue', 'proposal') AND c.role = 'comment'
		   AND c.pending_by IS NULL AND c.deleted_at IS NULL
		   AND NOT EXISTS (SELECT 1 FROM conv_moderation m WHERE m.comment_id = c.id AND m.kind = 'hidden')
	), tapadas AS (
		SELECT c.subject_kind AS kind, c.subject_key AS key FROM conv_comments c JOIN conv_moderation m ON m.comment_id = c.id AND m.kind = 'hidden'
		 WHERE c.project_id = $1 AND c.role = 'description'
	), abiertos AS (
		SELECT 'discussion'::text AS kind, d.number, d.title, d.author_id, d.author_name, d.created_at, 0 AS rev,
		       (k.kind = 'pregunta') AS question,
		       EXISTS (SELECT 1 FROM vis v WHERE v.kind = 'discussion' AND v.key = d.number::text AND v.id = d.answer_comment_id AND v.thread_id IS NULL) AS accepted,
		       EXISTS (SELECT 1 FROM vis v WHERE v.kind = 'discussion' AND v.key = d.number::text AND v.author_id IS DISTINCT FROM d.author_id) AS answered
		  FROM discussions d JOIN discussion_categories k ON k.id = d.category_id
		 WHERE $5 AND d.project_id = $1 AND d.state = 'abierta' AND NOT d.hidden AND NOT d.locked AND k.kind <> 'anuncio'
		UNION ALL
		SELECT 'issue', i.number, i.title, i.author_id, i.author_name, i.created_at, 0, false, false, false
		  FROM issues i WHERE $6 AND i.project_id = $1 AND i.state = 'open' AND NOT i.locked AND NOT i.accepted AND i.author_id = ANY($4)
		UNION ALL
		SELECT 'proposal', p.number, p.title, p.author_id, p.author_name, p.created_at, p.rev, false, false, false
		  FROM proposals p WHERE p.project_id = $1 AND p.state = 'open' AND NOT p.draft AND p.author_id = ANY($4)
		   AND NOT EXISTS (SELECT 1 FROM proposal_verdicts pv WHERE pv.proposal_id = p.id AND pv.reviewer_id = ANY($3))
	)
	SELECT a.kind, a.number, a.title, a.author_id, a.author_name, a.question, a.answered, COALESCE(l.created_at, a.created_at) AS since, a.rev
	  FROM abiertos a
	  LEFT JOIN LATERAL (SELECT v.author_id, v.created_at FROM vis v WHERE v.kind = a.kind AND v.key = a.number::text
	                      ORDER BY v.created_at DESC LIMIT 1) l ON true
	 WHERE (a.author_id IS NULL OR NOT a.author_id = ANY($3))
	   AND NOT EXISTS (SELECT 1 FROM users u WHERE u.id = a.author_id AND u.quarantined_at IS NOT NULL)
	   AND NOT EXISTS (SELECT 1 FROM tapadas t WHERE t.kind = a.kind AND t.key = a.number::text)
	   AND COALESCE(l.created_at, a.created_at) < $2
	   AND NOT a.accepted
	   AND CASE WHEN a.question THEN l.author_id IS NULL OR NOT l.author_id = ANY($3)
	            ELSE NOT EXISTS (SELECT 1 FROM vis v WHERE v.kind = a.kind AND v.key = a.number::text AND v.author_id = ANY($3))
	                 AND (a.kind <> 'discussion' OR NOT a.answered OR a.author_id = ANY($4)) END
	 ORDER BY since, a.kind, a.number
	 LIMIT $7`

// AwaitingReply es lo que espera respuesta de quien mantiene p desde hace más de days días, lo que más lleva primero. more dice
// que hay más de las que se devuelven. viewer tiene que mantener el proyecto; may, qué colas puede resolver.
func (s *Service) AwaitingReply(ctx context.Context, viewer authz.Actor, p store.Project, days int, may AwaitingMay) (out []Awaiting, more bool, err error) {
	days = min(max(days, 0), MaxAwaitingDays)
	before := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	out = []Awaiting{}
	if !may.Empty.Conversations {
		if out, more, err = s.awaitingConversations(ctx, viewer, p, before); err != nil {
			return nil, false, err
		}
	}
	queued, err := s.awaitingQueues(ctx, p, before, may)
	if err != nil {
		return nil, false, err
	}
	out = append(out, queued...)
	slices.SortStableFunc(out, func(a, b Awaiting) int { return a.Since.Compare(b.Since) })
	if len(out) > awaitingShown {
		out, more = out[:awaitingShown], true
	}
	return out, more, nil
}

// awaitingConversations son las discusiones, preguntas y primeras contribuciones de AwaitingReply.
func (s *Service) awaitingConversations(ctx context.Context, viewer authz.Actor, p store.Project, before time.Time) (out []Awaiting, more bool, err error) {
	house, outside, first, err := s.awaitingHouse(ctx, viewer, p)
	if err != nil {
		return nil, false, err
	}
	rows, err := s.pool.Query(ctx, awaitingItems, p.ID, before, house, outside, p.DiscussionsOn, !p.IssuesOff, awaitingRead)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	read := 0
	out = []Awaiting{}
	for rows.Next() {
		var a Awaiting
		var author *uuid.UUID
		var question, answered bool
		if err := rows.Scan(&a.Kind, &a.Number, &a.Title, &author, &a.Author, &question, &answered, &a.Since, &a.Rev); err != nil {
			return nil, false, err
		}
		read++
		newcomer := false
		if author != nil {
			f, wrote := first[*author]
			newcomer = wrote && slices.Contains(outside, *author) && f.kind == a.Kind && f.key == strconv.Itoa(int(a.Number))
		}
		switch {
		case newcomer:
			a.Reason = AwaitingFirstTime
		case a.Kind != "discussion":
			continue // lo demás de issues y propuestas está en su triaje y su cola de revisión
		case question:
			a.Reason = AwaitingUnaccepted
		case !answered:
			a.Reason = AwaitingUnanswered
		default:
			continue
		}
		if len(out) == awaitingShown {
			more = true
			break
		}
		a.Path = awaitingSections[a.Kind] + strconv.Itoa(int(a.Number))
		out = append(out, a)
	}
	if read == awaitingRead {
		more = true
	}
	rows.Close() // las colas consultan aparte: se suelta antes la conexión
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	return out, more, nil
}

// OutsideProposals son las propuestas abiertas de alguien de fuera que nadie de la casa contestó, ni con un comentario ni con
// un veredicto: la regla de AwaitingReply, desde el primer momento. Quien llama comprueba que viewer mantiene el proyecto.
func (s *Service) OutsideProposals(ctx context.Context, viewer authz.Actor, p store.Project) ([]Awaiting, error) {
	house, outside, _, err := s.awaitingHouse(ctx, viewer, p)
	if err != nil || len(outside) == 0 {
		return nil, err
	}
	// Un minuto por delante: la fecha la pone la base y su reloj puede ir algo adelantado.
	rows, err := db.Joined{Pool: s.pool}.Query(ctx, awaitingItems, p.ID, time.Now().Add(time.Minute), house, outside, false, false, awaitingRead)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Awaiting
	for rows.Next() {
		var a Awaiting
		var author *uuid.UUID
		var question, answered bool
		if err := rows.Scan(&a.Kind, &a.Number, &a.Title, &author, &a.Author, &question, &answered, &a.Since, &a.Rev); err != nil {
			return nil, err
		}
		a.Path = awaitingSections[a.Kind] + strconv.Itoa(int(a.Number))
		out = append(out, a)
	}
	return out, rows.Err()
}

// awaitingHouse separa a quienes abrieron o contestaron lo abierto de p entre la casa (quien mantiene) y los de fuera (sin
// cargo), y dice qué fue lo primero que escribió cada cuenta nueva.
func (s *Service) awaitingHouse(ctx context.Context, viewer authz.Actor, p store.Project) (house, outside []uuid.UUID, first map[uuid.UUID]firstWrite, err error) {
	responsible := map[uuid.UUID]uuid.UUID{}
	var ids []uuid.UUID
	rows, err := db.Joined{Pool: s.pool}.Query(ctx, awaitingAccounts, p.ID, awaitingAuthors)
	if err != nil {
		return nil, nil, nil, err
	}
	for rows.Next() {
		var id uuid.UUID
		var by *uuid.UUID
		if err := rows.Scan(&id, &by); err != nil {
			rows.Close()
			return nil, nil, nil, err
		}
		ids = append(ids, id)
		if by != nil {
			responsible[id] = *by
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, nil, err
	}
	ask := slices.Clone(ids)
	for _, by := range responsible {
		ask = append(ask, by)
	}
	slices.SortFunc(ask, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	ask = slices.Compact(ask)

	held := map[uuid.UUID]Relation{}
	first = map[uuid.UUID]firstWrite{}
	for chunk := range slices.Chunk(ask, maxRelationAuthors) {
		rel, err := s.RelationsOf(ctx, viewer, p, "", "", chunk)
		if err != nil {
			return nil, nil, nil, err
		}
		for id, r := range rel.held {
			held[id] = r
		}
		for id, f := range rel.first {
			first[id] = f
		}
	}
	// Las dos listas van siempre creadas: un nil llegaría a la base como NULL y dejaría fuera todo.
	house, outside = []uuid.UUID{}, []uuid.UUID{}
	for _, id := range ask {
		if held[id] == RelMaintains || held[responsible[id]] == RelMaintains {
			house = append(house, id)
		} else if held[id] == RelNone && held[responsible[id]] == RelNone {
			outside = append(outside, id)
		}
	}
	return house, outside, first, nil
}
