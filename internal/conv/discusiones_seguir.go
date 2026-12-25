package conv

// Avisos a quien sigue una discusión (subscriptions.go). En una discusión los comentarios son el hilo: quien la sigue recibe en
// «Para mirar» y en /avisos los comentarios nuevos. No salen por correo ni al teléfono. Quien la silenció no recibe nada de
// esto; las menciones que le nombran siguen llegando, como en los issues.
//
// En un issue el mismo aviso llega solo a quien pidió cada comentario (cada_comentario.go).

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/md"
	"jighub/internal/store"
)

// NoticeDiscussionFollow es el aviso de un comentario nuevo en una discusión que la persona sigue.
const NoticeDiscussionFollow = "follow_discussion"

var discussionFollowTimeout = 30 * time.Second // cambiable en las pruebas

// discussionFollowBatch es cuántos seguidores entran en cada transacción: si el plazo vence, lo ya confirmado se queda.
const discussionFollowBatch = 200

// noticeDiscussionFollowers avisa del comentario c, ya guardado, a quienes siguen la discusión. Un fallo se anota y no deshace
// el comentario.
func (s *Service) noticeDiscussionFollowers(ctx context.Context, sub Subject, actor Actor, c store.ConvComment) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), discussionFollowTimeout)
	defer cancel()
	if err := s.notifyDiscussionFollowers(ctx, sub, actor, c); err != nil {
		slog.WarnContext(ctx, "no se pudo avisar del comentario a quienes siguen", "proyecto", sub.Project.ID, "tipo", sub.Kind, "número", sub.Key, "error", err)
	}
}

// notifyDiscussionFollowers no llega a quien escribe, a quien ya no lee el proyecto, a quien tiene bloqueado a quien escribe o
// silenció a ese agente, ni a quien este comentario ya avisó por mención o respuesta. Sin leer hay como mucho un aviso por
// discusión. Una discusión oculta no avisa.
//
// Va por tandas de seguidores en orden de id. Cada una guarda en su transacción hasta quién llegó (follow_after), así que si
// el plazo vence o el proceso se apaga, ResumeFollowNotices sigue desde ahí sin repetir avisos.
func (s *Service) notifyDiscussionFollowers(ctx context.Context, sub Subject, actor Actor, c store.ConvComment) error {
	ids, err := s.commentFollowers(ctx, sub)
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return s.q.SetFollowAfter(ctx, store.SetFollowAfterParams{ID: c.ID})
	}
	slices.SortFunc(ids, compareIDs)
	waiting, err := s.unreadDiscussionFollow(ctx, sub)
	if err != nil {
		return err
	}
	// Los avisados por este comentario (mención, respuesta) se leen una vez, no por destinatario.
	sent, err := s.q.CommentNoticeRecipients(ctx, c.ID)
	if err != nil {
		return err
	}
	told := map[uuid.UUID]bool{}
	for _, r := range sent {
		if r.RecipientUserID != nil {
			told[*r.RecipientUserID] = true
		}
	}
	count := len(sent)
	excerpt := md.Excerpt(c.Body, 160)
	for more := true; more; {
		more = false
		err := s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
			pending, err := q.LockFollowPending(ctx, c.ID)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil // otra pasada lo terminó
			}
			if err != nil {
				return err
			}
			var batch []uuid.UUID
			if !pending.Gone {
				from, found := slices.BinarySearchFunc(ids, pending.After, compareIDs)
				if found {
					from++
				}
				batch = ids[from:]
			}
			var after *uuid.UUID
			if len(batch) > discussionFollowBatch {
				batch = batch[:discussionFollowBatch]
				after, more = &batch[len(batch)-1], true
			}
			for _, id := range batch {
				if actor.UserID != nil && *actor.UserID == id || waiting[id] || told[id] || !s.reads(ctx, id, sub.Project.ID) {
					continue
				}
				if actor.Kind == "agent" {
					muted, err := q.IsAgentMuted(ctx, store.IsAgentMutedParams{UserID: id, Agent: actor.Name})
					if err != nil {
						return err
					}
					if muted {
						continue
					}
				}
				to := id
				ok, err := s.notice(ctx, q, actor, outgoing{soFar: &count, InsertNoticeParams: store.InsertNoticeParams{
					RecipientUserID: &to, ProjectID: sub.Project.ID, Kind: NoticeDiscussionFollow, SubjectKind: sub.Kind, SubjectKey: sub.Key,
					CommentID: &c.ID, FromName: actor.Name, Excerpt: excerpt,
				}})
				if err != nil {
					return err
				}
				if ok {
					count++
				}
			}
			return q.SetFollowAfter(ctx, store.SetFollowAfterParams{ID: c.ID, After: after})
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func compareIDs(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) }

// tellsFollowers dice si los comentarios nuevos de sub se reparten a quien lo sigue.
func (s *Service) tellsFollowers(sub Subject) bool {
	return sub.Kind == "discussion" || s.offersEveryComment(sub)
}

// ResumeFollowNotices termina los repartos que quedaron a medias y dice cuántos comentarios completó. Uno que falla no frena
// a los demás y se vuelve a intentar en la pasada siguiente.
func (s *Service) ResumeFollowNotices(ctx context.Context) (int, error) {
	pending, err := s.q.ListFollowPending(ctx)
	if err != nil {
		return 0, err
	}
	done := 0
	var failed error
	for _, p := range pending {
		if ctx.Err() != nil {
			break
		}
		c, err := s.q.GetComment(ctx, p.ID)
		if err == nil {
			sub := Subject{Project: Project{ID: p.ProjectID, OrgID: p.OrgID, OrgSlug: p.OrgSlug, Slug: p.ProjectSlug}, Kind: p.SubjectKind, Key: p.SubjectKey}
			err = s.notifyDiscussionFollowers(ctx, sub, Actor{Kind: c.AuthorKind, UserID: c.AuthorID, Name: c.AuthorName}, c)
		}
		if err != nil {
			failed = errors.Join(failed, fmt.Errorf("comentario %s: %w", p.ID, err))
			continue
		}
		done++
	}
	return done, failed
}

// commentFollowers son quienes reciben los comentarios nuevos: en una discusión visible, quien la sigue; en lo demás, quien
// pidió cada comentario.
func (s *Service) commentFollowers(ctx context.Context, sub Subject) ([]uuid.UUID, error) {
	if sub.Kind != "discussion" {
		return s.everyCommentFollowers(ctx, sub)
	}
	n, err := strconv.ParseInt(sub.Key, 10, 32)
	if err != nil {
		return nil, nil
	}
	d, err := s.q.GetDiscussion(ctx, store.GetDiscussionParams{ProjectID: sub.Project.ID, Number: int32(n)})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && d.Hidden {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.Subscribers(ctx, sub)
}

// unreadDiscussionFollow son quienes tienen sin leer un aviso de comentarios de esta discusión.
func (s *Service) unreadDiscussionFollow(ctx context.Context, sub Subject) (map[uuid.UUID]bool, error) {
	rows, err := s.pool.Query(ctx, `SELECT recipient_user_id FROM conv_notices
		WHERE project_id = $1 AND subject_kind = $2 AND subject_key = $3 AND kind = $4 AND read_at IS NULL AND recipient_user_id IS NOT NULL`,
		sub.Project.ID, sub.Kind, sub.Key, NoticeDiscussionFollow)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]bool{}
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}
