package community

// Lo enviado a proyectos ajenos: en qué quedó cada propuesta, issue, discusión, texto en espera, ofrecimiento de ayuda y tarea
// apartada de una persona y sus agentes, y a quién le toca mover ahora. No sabe quién puede ver qué: la web y la API piden
// primero los proyectos (SentProjects), se quedan con los ajenos que quien mira puede leer y piden solo esos (Sent). De los
// comentarios de otros sale quién y cuándo, nunca el texto.

import (
	"context"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"

	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// De quién es el turno.
const (
	SentYours  = "yours"  // te toca hacer algo
	SentTheirs = "theirs" // esperas a quien mantiene
	SentDone   = "done"   // terminado
)

// Clases de envío.
const (
	SentProposal   = "proposal"
	SentIssue      = "issue"
	SentDiscussion = "discussion"
	SentHeld       = "held"
	SentOffer      = "offer"
	SentClaim      = "claim"
)

const (
	// SentDoneDays son los días que lo terminado sigue en la lista.
	SentDoneDays = 30
	// sentPerKind acota cada clase, y SentMaxProjects, en cuántos proyectos ajenos se mira.
	sentPerKind     = 100
	SentMaxProjects = 200
)

// SentItem es una cosa enviada y en qué quedó.
type SentItem struct {
	Project uuid.UUID
	Kind    string
	Number  int // 0: no tiene (texto en espera de publicarse, ofrecimiento)
	Title   string
	By      string // la cuenta que lo mandó: la persona o uno de sus agentes
	Turn    string
	Summary string // qué pasa o qué hay que hacer, en una frase
	At      time.Time
	Path    string // dentro del proyecto: /propuestas/3, /issues/4…
	// title y summary escriben lo que arma jighub (Title y Summary lo llevan en español, para la API); title es nil cuando el
	// título lo escribió una persona.
	title, summary func(context.Context) string
}

// TitleIn es Title en el idioma de ctx.
func (it SentItem) TitleIn(ctx context.Context) string {
	if it.title == nil {
		return it.Title
	}
	return it.title(ctx)
}

// SummaryIn es Summary en el idioma de ctx.
func (it SentItem) SummaryIn(ctx context.Context) string {
	if it.summary == nil {
		return it.Summary
	}
	return it.summary(ctx)
}

func (it *SentItem) name(f func(context.Context) string) { it.title, it.Title = f, f(enEspanol) }

func (it *SentItem) say(f func(context.Context) string) { it.summary, it.Summary = f, f(enEspanol) }

type sentFamily struct {
	root    uuid.UUID
	ids     []uuid.UUID
	handles []string
}

func (s *Service) sentFamily(ctx context.Context, viewer store.User) (sentFamily, error) {
	f := sentFamily{root: Root(viewer)}
	members, err := s.Family(ctx, f.root)
	if err != nil {
		return f, err
	}
	for _, m := range members {
		f.ids, f.handles = append(f.ids, m.ID), append(f.handles, m.Handle)
	}
	return f, nil
}

// SentProjects son los proyectos donde la persona de viewer o sus agentes mandaron algo, lo más reciente primero. Salen
// todos: el tope (SentMaxProjects) lo aplica quien llama después de quedarse con los ajenos.
func (s *Service) SentProjects(ctx context.Context, viewer store.User) ([]uuid.UUID, error) {
	f, err := s.sentFamily(ctx, viewer)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT project_id FROM (
			SELECT project_id, max(updated_at) AS at FROM proposals WHERE author_id = ANY($1) GROUP BY project_id
			UNION ALL SELECT project_id, max(updated_at) FROM issues WHERE author_id = ANY($1) GROUP BY project_id
			UNION ALL SELECT project_id, max(last_activity_at) FROM discussions WHERE author_id = ANY($1) GROUP BY project_id
			UNION ALL SELECT project_id, max(created_at) FROM held_contributions WHERE author_id = ANY($1) GROUP BY project_id
			UNION ALL SELECT project_id, max(created_at) FROM help_offers WHERE root_id = $2 GROUP BY project_id
			UNION ALL SELECT project_id, max(claimed_at) FROM issue_claims WHERE user_id = ANY($1) GROUP BY project_id
		) x GROUP BY project_id ORDER BY max(at) DESC, project_id`, f.ids, f.root)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// Sent es lo enviado a esos proyectos, que quien llama ya comprobó que viewer puede leer: primero lo que te toca, después lo
// que espera y al final lo terminado; dentro de cada grupo, lo más reciente arriba.
func (s *Service) Sent(ctx context.Context, viewer store.User, projects []uuid.UUID) ([]SentItem, error) {
	if len(projects) == 0 {
		return nil, nil
	}
	f, err := s.sentFamily(ctx, viewer)
	if err != nil {
		return nil, err
	}
	since := time.Now().AddDate(0, 0, -SentDoneDays)
	var out []SentItem
	for _, read := range []func(context.Context, sentFamily, []uuid.UUID, time.Time) ([]SentItem, error){
		s.sentProposals, s.sentIssues, s.sentDiscussions, s.sentHeld, s.sentOffers,
	} {
		items, err := read(ctx, f, projects, since)
		if err != nil {
			return nil, err
		}
		out = append(out, items...)
	}
	claims, err := s.ClaimsBy(ctx, viewer)
	if err != nil {
		return nil, err
	}
	for _, c := range claims {
		// La que ya tiene propuesta abierta sale como propuesta.
		if c.InProposal || !slices.Contains(projects, c.ProjectID) {
			continue
		}
		it := SentItem{Project: c.ProjectID, Kind: SentClaim, Number: c.Number, Title: c.Title, By: c.Handle, Turn: SentYours,
			At: c.Seen, Path: "/issues/" + strconv.Itoa(c.Number)}
		until := c.Until.UTC().Format("2006-01-02")
		it.say(func(ctx context.Context) string { return textos.ComunidadDominioEnviadoApartada.T(ctx, until) })
		out = append(out, it)
	}
	rank := map[string]int{SentYours: 0, SentTheirs: 1, SentDone: 2}
	slices.SortStableFunc(out, func(a, b SentItem) int {
		if d := rank[a.Turn] - rank[b.Turn]; d != 0 {
			return d
		}
		return b.At.Compare(a.At)
	})
	return out, nil
}

// sentReplied es la última palabra de alguien de fuera en la conversación de un asunto, posterior a la última de la familia: sin
// borrados, ocultos, pendientes de enviar, avisos del sistema ni cuentas que la persona bloqueó. $2 es la familia y $3 la raíz.
func sentReplied(project, kind, key, after string) string {
	return `(SELECT c.author_name AS name, c.created_at AS at FROM conv_comments c
		WHERE c.project_id = ` + project + ` AND c.subject_kind = '` + kind + `' AND c.subject_key = (SELECT ` + key + `::text)
		  AND c.role = 'comment' AND c.deleted_at IS NULL AND c.pending_by IS NULL AND c.author_kind <> 'system'
		  AND (c.author_id IS NULL OR NOT c.author_id = ANY($2))
		  AND NOT EXISTS (SELECT 1 FROM conv_moderation m WHERE m.comment_id = c.id AND m.kind = 'hidden')
		  AND NOT EXISTS (SELECT 1 FROM user_blocks ub WHERE ub.blocker_id = $3
		        AND ub.blocked_id = coalesce((SELECT a.responsible_user_id FROM users a WHERE a.id = c.author_id), c.author_id))
		  AND NOT EXISTS (SELECT 1 FROM proposal_verdicts a WHERE a.comment_id = c.id AND a.verdict = 'approve')
		  AND c.created_at > greatest(` + after + `, coalesce((SELECT max(o.created_at) FROM conv_comments o
		        WHERE o.project_id = ` + project + ` AND o.subject_kind = '` + kind + `' AND o.subject_key = (SELECT ` + key + `::text)
		          AND o.author_id = ANY($2) AND o.pending_by IS NULL AND o.deleted_at IS NULL), ` + after + `))
		ORDER BY c.created_at DESC LIMIT 1)`
}

// standingVerdict: el veredicto v es el último de su persona que no sea solo un comentario, y sigue sin retirar.
const standingVerdict = `v.closed_at IS NULL AND NOT EXISTS (SELECT 1 FROM proposal_verdicts n WHERE n.proposal_id = v.proposal_id
	AND n.reviewer_id = v.reviewer_id AND n.verdict <> 'comment' AND (n.created_at, n.id) > (v.created_at, v.id))`

func (s *Service) sentProposals(ctx context.Context, f sentFamily, projects []uuid.UUID, since time.Time) ([]SentItem, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT p.project_id, p.number, p.title, p.author_name, p.state, p.draft, p.updated_at,
		       EXISTS (SELECT 1 FROM proposal_checks k WHERE k.proposal_id = p.id AND k.rev = p.rev AND k.name = 'aplica' AND k.state = 'fail'),
		       coalesce((SELECT k.state FROM proposal_checks k WHERE k.proposal_id = p.id AND k.rev = p.rev AND k.name = 'verde'), ''),
		       coalesce(ch.handle, ''),
		       coalesce(EXISTS (SELECT 1 FROM proposal_revisions r WHERE r.proposal_id = p.id AND r.rev > ch.rev AND r.by_name = ANY($6)), false),
		       EXISTS (SELECT 1 FROM proposal_verdicts v WHERE v.proposal_id = p.id AND v.verdict = 'approve' AND v.rev = p.rev AND `+standingVerdict+`),
		       coalesce(re.name, ''), re.at
		FROM proposals p
		LEFT JOIN LATERAL (SELECT u.handle, v.rev FROM proposal_verdicts v JOIN users u ON u.id = v.reviewer_id
		     WHERE p.state = 'open' AND v.proposal_id = p.id AND v.verdict = 'request_changes' AND `+standingVerdict+`
		     ORDER BY v.rev DESC, v.created_at DESC LIMIT 1) ch ON true
		LEFT JOIN LATERAL `+sentReplied("p.project_id", "proposal", "p.number",
		`coalesce((SELECT max(r.created_at) FROM proposal_revisions r WHERE r.proposal_id = p.id AND r.by_name = ANY($6)), p.created_at)`)+` re ON p.state = 'open'
		WHERE p.project_id = ANY($1) AND p.author_id = ANY($2) AND (p.state = 'open' OR p.updated_at > $4)
		ORDER BY (p.state = 'open') DESC, p.updated_at DESC, p.id LIMIT $5`, projects, f.ids, f.root, since, sentPerKind, f.handles)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SentItem
	for rows.Next() {
		it := SentItem{Kind: SentProposal, Turn: SentTheirs}
		var state, green, changesBy, replyBy string
		var draft, clash, answered, approved bool
		var replyAt *time.Time
		if err := rows.Scan(&it.Project, &it.Number, &it.Title, &it.By, &state, &draft, &it.At, &clash, &green, &changesBy, &answered, &approved, &replyBy, &replyAt); err != nil {
			return nil, err
		}
		it.Path = "/propuestas/" + strconv.Itoa(it.Number)
		if replyAt != nil && replyAt.After(it.At) {
			it.At = *replyAt
		}
		switch {
		case state == "merged":
			it.Turn = SentDone
			it.say(textos.ComunidadDominioEnviadoUnida.T)
		case state != "open":
			it.Turn = SentDone
			it.say(textos.ComunidadDominioEnviadoSinUnir.T)
		case draft:
			it.Turn = SentYours
			it.say(textos.ComunidadDominioEnviadoBorrador.T)
		case clash:
			it.Turn = SentYours
			it.say(textos.ComunidadDominioEnviadoChoca.T)
		case green == "fail":
			it.Turn = SentYours
			it.say(textos.ComunidadDominioEnviadoPruebasFallan.T)
		case changesBy != "" && !answered:
			it.Turn = SentYours
			it.say(func(ctx context.Context) string { return textos.ComunidadDominioEnviadoPidioCambios.T(ctx, changesBy) })
		case replyBy != "":
			it.Turn = SentYours
			it.say(func(ctx context.Context) string { return textos.ComunidadDominioEnviadoComento.T(ctx, replyBy) })
		case changesBy != "":
			it.say(func(ctx context.Context) string { return textos.ComunidadDominioEnviadoVersionNueva.T(ctx, changesBy) })
		case green == "pending":
			it.say(textos.ComunidadDominioEnviadoProbando.T)
		case approved:
			it.say(textos.ComunidadDominioEnviadoAprobada.T)
		default:
			it.say(textos.ComunidadDominioEnviadoEsperaRevision.T)
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func (s *Service) sentIssues(ctx context.Context, f sentFamily, projects []uuid.UUID, since time.Time) ([]SentItem, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT i.project_id, i.number, i.title, i.author_name, i.state, coalesce(i.close_reason, ''), coalesce(i.duplicate_of, 0),
		       i.accepted, i.updated_at, coalesce(re.name, ''), re.at
		FROM issues i
		LEFT JOIN LATERAL `+sentReplied("i.project_id", "issue", "i.number", "i.created_at")+` re ON i.state = 'open'
		WHERE i.project_id = ANY($1) AND i.author_id = ANY($2) AND jighub_asunto_abierto(i.project_id, 'issue')
		  AND (i.state = 'open' OR coalesce(i.closed_at, i.updated_at) > $4)
		ORDER BY (i.state = 'open') DESC, i.updated_at DESC, i.id LIMIT $5`, projects, f.ids, f.root, since, sentPerKind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SentItem
	for rows.Next() {
		it := SentItem{Kind: SentIssue, Turn: SentTheirs}
		var state, reason, replyBy string
		var duplicate int
		var accepted bool
		var replyAt *time.Time
		if err := rows.Scan(&it.Project, &it.Number, &it.Title, &it.By, &state, &reason, &duplicate, &accepted, &it.At, &replyBy, &replyAt); err != nil {
			return nil, err
		}
		it.Path = "/issues/" + strconv.Itoa(it.Number)
		if replyAt != nil && replyAt.After(it.At) {
			it.At = *replyAt
		}
		switch {
		case state != "open":
			it.Turn = SentDone
			switch {
			case reason == "duplicate" && duplicate > 0:
				it.say(func(ctx context.Context) string { return textos.ComunidadDominioEnviadoDuplicado.T(ctx, duplicate) })
			case reason == "not_planned":
				it.say(textos.ComunidadDominioEnviadoNoSeHara.T)
			default:
				it.say(textos.ComunidadDominioEnviadoResuelto.T)
			}
		case replyBy != "":
			it.Turn = SentYours
			it.say(func(ctx context.Context) string { return textos.ComunidadDominioEnviadoComento.T(ctx, replyBy) })
		case accepted:
			it.say(textos.ComunidadDominioEnviadoAceptado.T)
		default:
			it.say(textos.ComunidadDominioEnviadoEsperaRespuesta.T)
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func (s *Service) sentDiscussions(ctx context.Context, f sentFamily, projects []uuid.UUID, since time.Time) ([]SentItem, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT d.project_id, d.number, d.title, d.author_name, d.state, d.answer_comment_id IS NOT NULL, d.last_activity_at,
		       coalesce(re.name, ''), re.at
		FROM discussions d
		LEFT JOIN LATERAL `+sentReplied("d.project_id", "discussion", "d.number", "d.created_at")+` re ON d.state = 'abierta'
		WHERE d.project_id = ANY($1) AND d.author_id = ANY($2) AND NOT d.hidden AND jighub_asunto_abierto(d.project_id, 'discussion')
		  AND ((d.state = 'abierta' AND d.answer_comment_id IS NULL) OR d.last_activity_at > $4)
		ORDER BY d.last_activity_at DESC, d.id LIMIT $5`, projects, f.ids, f.root, since, sentPerKind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SentItem
	for rows.Next() {
		it := SentItem{Kind: SentDiscussion, Turn: SentTheirs}
		var state, replyBy string
		var answered bool
		var replyAt *time.Time
		if err := rows.Scan(&it.Project, &it.Number, &it.Title, &it.By, &state, &answered, &it.At, &replyBy, &replyAt); err != nil {
			return nil, err
		}
		it.Path = "/discusiones/" + strconv.Itoa(it.Number)
		switch {
		case answered:
			it.Turn = SentDone
			it.say(textos.ComunidadDominioEnviadoConRespuesta.T)
		case state != "abierta":
			it.Turn = SentDone
			it.say(textos.ComunidadDominioEnviadoCerrada.T)
		case replyBy != "":
			it.Turn = SentYours
			it.say(func(ctx context.Context) string { return textos.ComunidadDominioEnviadoContesto.T(ctx, replyBy) })
		default:
			it.say(textos.ComunidadDominioEnviadoEsperaRespuesta.T)
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func (s *Service) sentHeld(ctx context.Context, f sentFamily, projects []uuid.UUID, since time.Time) ([]SentItem, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT h.project_id, h.kind, h.subject_kind, h.subject_key, h.title, h.state, h.note, u.handle, coalesce(h.decided_at, h.created_at)
		FROM held_contributions h JOIN users u ON u.id = h.author_id
		WHERE h.project_id = ANY($1) AND h.author_id = ANY($2) AND (h.state = 'pending' OR (h.state = 'rejected' AND h.decided_at > $3))
		ORDER BY h.created_at DESC, h.id LIMIT $4`, projects, f.ids, since, sentPerKind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SentItem
	for rows.Next() {
		it := SentItem{Kind: SentHeld, Turn: SentTheirs, Path: "/en-espera"}
		var kind, subject, key, state, note string
		if err := rows.Scan(&it.Project, &kind, &subject, &key, &it.Title, &state, &note, &it.By, &it.At); err != nil {
			return nil, err
		}
		if kind == "comment" {
			on, ok := map[string]idioma.Con1[string]{"issue": textos.ComunidadDominioEnviadoComentarioIssue,
				"proposal": textos.ComunidadDominioEnviadoComentarioPropuesta, "discussion": textos.ComunidadDominioEnviadoComentarioDiscusion}[subject]
			if !ok {
				it.name(textos.ComunidadDominioEnviadoUnComentario.T)
			} else {
				it.name(func(ctx context.Context) string { return on.T(ctx, key) })
			}
		}
		if state == "pending" {
			it.say(textos.ComunidadDominioEnviadoEnEspera.T)
		} else {
			it.Turn = SentDone
			it.say(func(ctx context.Context) string {
				if note == "" {
					return textos.ComunidadDominioEnviadoNoPublicado.T(ctx)
				}
				return textos.ComunidadDominioEnviadoNoPublicado.T(ctx) + textos.ComunidadDominioEnviadoMotivo.T(ctx, note)
			})
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func (s *Service) sentOffers(ctx context.Context, f sentFamily, projects []uuid.UUID, since time.Time) ([]SentItem, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT o.project_id, o.area, coalesce(o.issue_number, 0), o.status, o.reply <> '', o.hidden_at IS NOT NULL, u.handle,
		       coalesce(o.decided_at, o.replied_at, o.created_at)
		FROM help_offers o JOIN users u ON u.id = o.user_id
		WHERE o.project_id = ANY($1) AND o.root_id = $2 AND o.status <> 'retirada'
		  AND (o.status = 'pendiente' OR coalesce(o.decided_at, o.created_at) > $3)
		ORDER BY o.created_at DESC, o.id LIMIT $4`, projects, f.root, since, sentPerKind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SentItem
	for rows.Next() {
		it := SentItem{Kind: SentOffer, Turn: SentTheirs, Path: "/ofrecimientos"}
		var area, status string
		var issue int
		var replied, hidden bool
		if err := rows.Scan(&it.Project, &area, &issue, &status, &replied, &hidden, &it.By, &it.At); err != nil {
			return nil, err
		}
		it.name(func(ctx context.Context) string {
			title := textos.ComunidadDominioEnviadoTeOfreciste.T(ctx)
			if area != "" {
				title += textos.ComunidadDominioEnviadoOfertaArea.T(ctx, area)
			}
			if issue > 0 {
				title += " (#" + strconv.Itoa(issue) + ")"
			}
			return title
		})
		switch {
		case hidden:
			it.Turn = SentDone
			it.say(textos.ComunidadDominioEnviadoOculto.T)
		case status == HelpAccepted:
			it.Turn = SentDone
			it.say(textos.ComunidadDominioEnviadoAceptaron.T)
		case status == HelpRejected:
			it.Turn = SentDone
			it.say(textos.ComunidadDominioEnviadoNoAceptaron.T)
		case replied:
			it.Turn = SentYours
			it.say(textos.ComunidadDominioEnviadoTeContestaron.T)
		default:
			it.say(textos.ComunidadDominioEnviadoEsperaRespuesta.T)
		}
		out = append(out, it)
	}
	return out, rows.Err()
}
