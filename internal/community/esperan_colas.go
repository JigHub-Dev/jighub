package community

// Las colas que esperan a quien mantiene un proyecto, para «Esperan respuesta» (esperan.go): ofrecimientos de ayuda,
// sugerencias a la wiki, reportes, apelaciones y primeras contribuciones retenidas. Cada una sale solo a quien puede resolverla
// (AwaitingMay), sin lo oculto ni lo borrado, con tope y sin guardar nada. Los avisos de cada cola ya los manda ella.

import (
	"context"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/db"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// La sugerencia abierta de una página viva y visible, o de una página que aún no existe.
const awaitingSuggestions = `
	SELECT s.number, s.title, s.author_name, s.created_at FROM wiki_suggestions s LEFT JOIN wiki_pages w ON w.id = s.page_id
	 WHERE s.project_id = $1 AND s.state = 'abierta' AND s.created_at < $2 AND w.deleted_at IS NULL
	   AND NOT EXISTS (SELECT 1 FROM conv_moderation m WHERE m.comment_id = w.comment_id AND m.kind = 'hidden')
	   AND NOT EXISTS (SELECT 1 FROM users u WHERE u.id = s.author_id AND u.quarantined_at IS NOT NULL)
	 ORDER BY s.created_at, s.number LIMIT $3`

// Los reportes de la cola del proyecto, como en su página de moderación: sin los que van contra quien mira ($3).
const awaitingReports = `
	SELECT id::text, reason, created_at FROM reports
	 WHERE project_id = $1 AND state = 'abierto' AND NOT escalated AND created_at < $2 AND target_user_id IS DISTINCT FROM $3::uuid
	 ORDER BY created_at, id LIMIT $4`

const awaitingSanctionAppeals = `
	SELECT a.id::text, s.created_by, u.handle::text, a.created_at FROM appeals a JOIN sanctions s ON s.id = a.sanction_id JOIN users u ON u.id = a.user_id
	 WHERE a.project_id = $1 AND a.state = 'abierta' AND a.created_at < $2
	 ORDER BY a.created_at, a.id LIMIT $3`

const awaitingHeldPosts = `
	SELECT h.title, u.handle::text, h.created_at FROM held_contributions h JOIN users u ON u.id = h.author_id
	 WHERE h.project_id = $1 AND h.state = 'pending' AND h.created_at < $2 AND u.quarantined_at IS NULL
	 ORDER BY h.created_at, h.id LIMIT $3`

// Los proyectos de $1 con algo sin decidir en alguna cola, lo que más lleva primero.
const projectsWithQueues = `
	SELECT q.project_id FROM (
		SELECT project_id, created_at AS at FROM help_offers WHERE project_id = ANY($1) AND status = 'pendiente' AND hidden_at IS NULL
		UNION ALL SELECT project_id, created_at FROM wiki_suggestions WHERE project_id = ANY($1) AND state = 'abierta'
		UNION ALL SELECT project_id, created_at FROM reports WHERE project_id = ANY($1) AND state = 'abierto' AND NOT escalated
		UNION ALL SELECT project_id, created_at FROM appeals WHERE project_id = ANY($1) AND state = 'abierta'
		UNION ALL SELECT project_id, appealed_at FROM takedowns
		 WHERE project_id = ANY($1) AND appealed_at IS NOT NULL AND outcome = '' AND restored_at IS NULL
	) q GROUP BY q.project_id ORDER BY min(q.at), q.project_id LIMIT $2`

// ProjectsWithQueues son, de ids, hasta most proyectos con algo en sus colas. No mira quién pregunta: en cada uno lo decide Queues.
func (s *Service) ProjectsWithQueues(ctx context.Context, ids []uuid.UUID, most int) ([]uuid.UUID, error) {
	rows, err := db.Joined{Pool: s.pool}.Query(ctx, projectsWithQueues, ids, most) // se junta con las demás de «lo que espera»
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// Queues es todo lo de las colas de p que may puede resolver ahora, sin lo retenido: «Todo lo que espera de mí» ya lo junta por
// su lado. Quien llama comprueba que quien mira mantiene el proyecto.
func (s *Service) Queues(ctx context.Context, p store.Project, may AwaitingMay) ([]Awaiting, error) {
	// Un minuto por delante: la fecha la pone la base y su reloj puede ir algo adelantado.
	all, err := s.awaitingQueues(ctx, p, time.Now().Add(time.Minute), may)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, func(a Awaiting) bool { return a.Reason == AwaitingHeld }), nil
}

// awaitingQueues es lo de las colas de p que lleva desde antes de before y que may puede resolver. En un proyecto archivado
// solo se resuelven las apelaciones de algo oculto o retirado.
func (s *Service) awaitingQueues(ctx context.Context, p store.Project, before time.Time, may AwaitingMay) ([]Awaiting, error) {
	var out []Awaiting
	add := func(kind, key, title, author, path string, number int32, since time.Time) {
		out = append(out, Awaiting{Reason: kind, Kind: kind, Key: key, Number: number, Title: title, Author: author, Since: since, Path: path})
	}
	// ours es add para los títulos que arma jighub.
	ours := func(kind, key string, title func(context.Context) string, author, path string, number int32, since time.Time) {
		add(kind, key, title(enEspanol), author, path, number, since)
		out[len(out)-1].title = title
	}
	// Una de más que las que se enseñan: así quien junta sabe que hay más.
	const most = awaitingShown + 1
	archived := p.ArchivedAt.Valid

	if may.Account != nil && !archived && !may.Empty.Offers {
		offers, err := s.HelpOffers(ctx, p, *may.Account)
		if err != nil {
			return nil, err
		}
		for _, o := range offers {
			// Ya contestado y sin decidir: solo lo decide una persona.
			if !o.Open() || o.Hidden || o.RepliedAt != nil && !may.Person {
				continue
			}
			since := o.CreatedAt
			if o.RepliedAt != nil {
				since = *o.RepliedAt
			}
			if !since.Before(before) {
				continue
			}
			area := o.Area
			ours(AwaitingHelpOffer, o.ID.String(), func(ctx context.Context) string {
				title := textos.ComunidadDominioEsperaOfrece.T(ctx)
				if area != "" {
					title += textos.ComunidadDominioEnviadoOfertaArea.T(ctx, area)
				}
				return title
			}, o.Handle, "/ofrecimientos", 0, since)
		}
	}

	if may.Wiki && !archived && !may.Empty.Suggestions {
		rows, err := s.pool.Query(ctx, awaitingSuggestions, p.ID, before, most)
		if err != nil {
			return nil, err
		}
		var number int32
		var title, author string
		var at time.Time
		if _, err := pgx.ForEachRow(rows, []any{&number, &title, &author, &at}, func() error {
			add(AwaitingSuggestion, strconv.Itoa(int(number)), title, author, "/wiki/-/sugerencias/"+strconv.Itoa(int(number)), number, at)
			return nil
		}); err != nil {
			return nil, err
		}
	}

	if may.Account == nil || !may.Person {
		return out, nil
	}
	me := may.Account.ID

	if !may.Empty.Takedowns {
		appeals, err := s.PendingAppeals(ctx, *may.Account, &p.ID)
		if err != nil {
			return nil, err
		}
		for _, t := range appeals {
			if t.AppealedAt != nil && t.AppealedAt.Before(before) {
				ours(AwaitingAppeal, t.ID.String(), textos.ComunidadDominioEsperaApelaOculto.T, "", "/moderacion", 0, *t.AppealedAt)
			}
		}
	}
	if archived {
		return out, nil
	}

	var id, reason, handle string
	var at time.Time
	if !may.Empty.Reports {
		rows, err := s.pool.Query(ctx, awaitingReports, p.ID, before, me, most)
		if err != nil {
			return nil, err
		}
		if _, err := pgx.ForEachRow(rows, []any{&id, &reason, &at}, func() error {
			why := reason // la clausura se guarda: no puede leer la variable que la fila siguiente pisa
			ours(AwaitingReport, id, func(ctx context.Context) string {
				return textos.ComunidadDominioEsperaReporte.T(ctx, ReasonLabelIn(ctx, why))
			}, "", "/moderacion", 0, at)
			return nil
		}); err != nil {
			return nil, err
		}
	}

	if !may.Empty.Appeals {
		// La apelación de una sanción la resuelve quien modera y no la puso; si no queda nadie más, quien la puso (AppealReviewers).
		moderators, _, err := s.AppealReviewers(ctx, p, store.Sanction{})
		if err != nil {
			return nil, err
		}
		rows, err := s.pool.Query(ctx, awaitingSanctionAppeals, p.ID, before, most)
		if err != nil {
			return nil, err
		}
		var by *uuid.UUID
		if _, err := pgx.ForEachRow(rows, []any{&id, &by, &handle, &at}, func() error {
			mine := slices.Contains(moderators, me)
			if by != nil && *by == me {
				mine = !slices.ContainsFunc(moderators, func(id uuid.UUID) bool { return id != me })
			}
			if mine {
				ours(AwaitingAppeal, id, textos.ComunidadDominioEsperaApelaSancion.T, handle, "/moderacion", 0, at)
			}
			return nil
		}); err != nil {
			return nil, err
		}
	}

	if may.Empty.Held {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, awaitingHeldPosts, p.ID, before, most)
	if err != nil {
		return nil, err
	}
	var title string
	if _, err := pgx.ForEachRow(rows, []any{&title, &handle, &at}, func() error {
		if title == "" {
			ours(AwaitingHeld, "", textos.ComunidadDominioEsperaPrimerComentario.T, handle, "/en-espera", 0, at)
		} else {
			add(AwaitingHeld, "", title, handle, "/en-espera", 0, at)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return out, nil
}
