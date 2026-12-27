package conv

// Seguir las discusiones nuevas de una categoría (también los anuncios) o las que llevan una etiqueta. El aviso llega a «Para
// mirar» de quien la sigue, sea persona o agente, una vez por discusión y sin correo ni teléfono. No llega de lo oculto, de un proyecto que no puede leer o
// puso en «silencio», de una discusión que silenció, ni si la discusión ya le avisó de otra forma (mención, anuncio).

import (
	"context"
	"errors"
	"log/slog"
	"strconv"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// ErrNoTopic es una categoría que el proyecto no tiene.
var ErrNoTopic = errors.New("conv: el proyecto no tiene esa categoría")

// FollowedTopic es algo de las discusiones de un proyecto que una cuenta sigue: Key es como se escribe para dejarlo.
type FollowedTopic struct {
	Kind string `json:"kind"`
	Key  string `json:"key"`
	Name string `json:"name"`
}

// FollowCategory sigue (on) o deja la categoría slug del proyecto y devuelve su nombre. Es idempotente. No comprueba permisos:
// quien llama ya comprobó que la cuenta lee el proyecto.
func (s *Service) FollowCategory(ctx context.Context, project uuid.UUID, slug string, userID uuid.UUID, on bool) (string, error) {
	var id uuid.UUID
	var name string
	err := s.pool.QueryRow(ctx, `SELECT id, name FROM discussion_categories WHERE project_id = $1 AND slug = $2`, project, slug).Scan(&id, &name)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNoTopic
	}
	if err != nil {
		return "", err
	}
	if !on {
		_, err = s.pool.Exec(ctx, `DELETE FROM discussion_follows WHERE category_id = $1 AND user_id = $2`, id, userID)
		return name, err
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO discussion_follows (project_id, user_id, category_id) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`,
		project, userID, id)
	return name, err
}

// FollowsCategory dice si la cuenta sigue esa categoría.
func (s *Service) FollowsCategory(ctx context.Context, category, userID uuid.UUID) (bool, error) {
	var on bool
	err := db.Joined{Pool: s.pool}.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM discussion_follows WHERE category_id = $1 AND user_id = $2)`,
		category, userID).Scan(&on)
	return on, err
}

// FollowLabel sigue la etiqueta label en las discusiones del proyecto. Es idempotente. Quien llama ya resolvió que es una
// etiqueta del proyecto y que la cuenta lo lee.
func (s *Service) FollowLabel(ctx context.Context, project, label, userID uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO discussion_follows (project_id, user_id, label_id) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`,
		project, userID, label)
	return err
}

// UnfollowLabel deja la etiqueta por su nombre, también si el proyecto ya no la ofrece. Es idempotente.
func (s *Service) UnfollowLabel(ctx context.Context, project, userID uuid.UUID, name string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM discussion_follows WHERE project_id = $1 AND user_id = $2
		AND label_id IN (SELECT id FROM labels WHERE lower(name) = lower($3))`, project, userID, name)
	return err
}

// FollowedLabels son las etiquetas que la cuenta sigue en las discusiones del proyecto.
func (s *Service) FollowedLabels(ctx context.Context, project, userID uuid.UUID) (map[uuid.UUID]bool, error) {
	rows, err := db.Joined{Pool: s.pool}.Query(ctx, `SELECT label_id FROM discussion_follows WHERE project_id = $1 AND user_id = $2 AND label_id IS NOT NULL`,
		project, userID)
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

// DiscussionFollows es lo que la cuenta sigue en las discusiones del proyecto.
func (s *Service) DiscussionFollows(ctx context.Context, project, userID uuid.UUID) ([]FollowedTopic, error) {
	rows, err := s.pool.Query(ctx, `SELECT 'category', c.slug, c.name FROM discussion_follows f
		JOIN discussion_categories c ON c.id = f.category_id
		WHERE f.project_id = $1 AND f.user_id = $2
		UNION ALL SELECT 'label', l.name, l.name FROM discussion_follows f JOIN labels l ON l.id = f.label_id
		WHERE f.project_id = $1 AND f.user_id = $2 ORDER BY 1, 3`, project, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FollowedTopic{}
	for rows.Next() {
		var t FollowedTopic
		if err := rows.Scan(&t.Kind, &t.Key, &t.Name); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// MyTopicFollow es una categoría o una etiqueta de discusiones que la cuenta sigue en algún proyecto. ID es el de la categoría
// o el de la etiqueta.
type MyTopicFollow struct {
	Project, ID     uuid.UUID
	Kind, Key, Name string
}

// MyTopicFollows son todas las de la cuenta. Qué proyectos puede leer lo decide quien llama con authz; en modo cloud el
// contexto tiene que ver las organizaciones de todos (rls).
func (s *Service) MyTopicFollows(ctx context.Context, userID uuid.UUID) ([]MyTopicFollow, error) {
	rows, err := s.pool.Query(ctx, `SELECT f.project_id, c.id, 'category', c.slug, c.name FROM discussion_follows f
		JOIN discussion_categories c ON c.id = f.category_id WHERE f.user_id = $1
		UNION ALL SELECT f.project_id, l.id, 'label', l.name, l.name FROM discussion_follows f
		JOIN labels l ON l.id = f.label_id WHERE f.user_id = $1 ORDER BY 1, 3, 5`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MyTopicFollow
	for rows.Next() {
		var t MyTopicFollow
		if err := rows.Scan(&t.Project, &t.ID, &t.Kind, &t.Key, &t.Name); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// RemoveMyTopicFollows deja esas categorías y etiquetas (Key es el ID de cada una) y dice cuántas había.
func (s *Service) RemoveMyTopicFollows(ctx context.Context, userID uuid.UUID, refs []SubRef) (int, error) {
	var projects, ids []uuid.UUID
	for _, r := range refs {
		id, err := uuid.Parse(r.Key)
		if err != nil {
			continue
		}
		projects, ids = append(projects, r.Project), append(ids, id)
	}
	if len(ids) == 0 {
		return 0, nil
	}
	tag, err := s.pool.Exec(ctx, `DELETE FROM discussion_follows WHERE user_id = $1
		AND (project_id, coalesce(category_id, label_id)) IN (SELECT * FROM unnest($2::uuid[], $3::uuid[]))`, userID, projects, ids)
	return int(tag.RowsAffected()), err
}

// RemoveMyTopicFollowsIn deja todas las de la cuenta en esos proyectos.
func (s *Service) RemoveMyTopicFollowsIn(ctx context.Context, userID uuid.UUID, projects []uuid.UUID) (int, error) {
	if len(projects) == 0 {
		return 0, nil
	}
	tag, err := s.pool.Exec(ctx, `DELETE FROM discussion_follows WHERE user_id = $1 AND project_id = ANY($2)`, userID, projects)
	return int(tag.RowsAffected()), err
}

// whyTopics son las frases de lo seguido que alcanza a la discusión n.
func (s *Service) whyTopics(ctx context.Context, project uuid.UUID, n int32, userID uuid.UUID, l idioma.Lengua) ([]string, error) {
	rows, err := db.Joined{Pool: s.pool}.Query(ctx, `SELECT false, c.name
		FROM discussions d JOIN discussion_categories c ON c.id = d.category_id
		JOIN discussion_follows f ON f.category_id = c.id AND f.user_id = $3
		WHERE d.project_id = $1 AND d.number = $2 AND `+followerProjectAudible+`
		UNION ALL SELECT true, l.name
		FROM discussions d JOIN label_applications a ON a.project_id = d.project_id AND a.subject_kind = 'discussion' AND a.subject_key = d.number::text
		JOIN discussion_follows f ON f.project_id = d.project_id AND f.label_id = a.label_id AND f.user_id = $3
		JOIN labels l ON l.id = a.label_id
		WHERE d.project_id = $1 AND d.number = $2 AND `+followerProjectAudible, project, n, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	lc := idioma.Con(ctx, string(l))
	var out []string
	for rows.Next() {
		var label bool
		var name string
		if err := rows.Scan(&label, &name); err != nil {
			return nil, err
		}
		say := textos.IssuesDConvSiguesCategoria
		if label {
			say = textos.IssuesDConvSiguesEtiqueta
		}
		out = append(out, say.T(lc, name))
	}
	return out, rows.Err()
}

// followerProjectAudible: quien sigue (f) no tiene en silencio el proyecto de la discusión (d). Lo comparten el reparto de
// avisos y la explicación de «por qué me avisan», para que no prometa lo que no llega.
const followerProjectAudible = `NOT EXISTS (SELECT 1 FROM project_subscriptions m WHERE m.project_id = d.project_id AND m.user_id = f.user_id AND m.level = 'silencio')`

// Quienes siguen algo que alcanza a la discusión y todavía no saben de ella. $4 vacío: se acaba de abrir (su categoría y sus
// etiquetas); si no, es el nombre de la etiqueta que se le acaba de poner y solo cuenta quien la sigue.
const topicRecipientsSQL = `
SELECT DISTINCT f.user_id
FROM discussions d
JOIN discussion_follows f ON f.project_id = d.project_id
    AND (($4::text = '' AND f.category_id = d.category_id)
      OR f.label_id IN (SELECT a.label_id FROM label_applications a JOIN labels l ON l.id = a.label_id
          WHERE a.project_id = d.project_id AND a.subject_kind = 'discussion' AND a.subject_key = d.number::text
            AND ($4::text = '' OR l.name = $4::text)))
JOIN users u ON u.id = f.user_id AND u.disabled_at IS NULL AND u.quarantined_at IS NULL
WHERE d.project_id = $1 AND d.number = $2 AND NOT d.hidden
  AND ` + followerProjectAudible + `
  AND NOT EXISTS (SELECT 1 FROM conv_subscriptions c WHERE c.project_id = d.project_id AND c.subject_kind = 'discussion'
      AND c.subject_key = d.number::text AND c.user_id = f.user_id AND c.state <> 'subscribed')
  AND NOT EXISTS (SELECT 1 FROM conv_notices x WHERE x.project_id = d.project_id AND x.subject_kind = 'discussion'
      AND x.subject_key = d.number::text AND x.recipient_user_id = f.user_id)
ORDER BY f.user_id LIMIT $3`

// NoticeDiscussionTopics avisa a quienes siguen algo que alcanza a la discusión sub; by es quien la abrió o la trajo ahí. Un
// fallo se anota y no deshace nada.
func (s *Service) NoticeDiscussionTopics(ctx context.Context, sub Subject, by Actor) {
	s.noticeTopics(ctx, sub, by, "")
}

func (s *Service) noticeTopics(ctx context.Context, sub Subject, by Actor, label string) {
	if sub.Kind != "discussion" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), announceTimeout)
	defer cancel()
	if err := s.notifyDiscussionTopics(ctx, sub, by, label); err != nil {
		slog.WarnContext(ctx, "no se pudo avisar de la discusión a quienes siguen su categoría o sus etiquetas", "proyecto", sub.Project.ID, "discusión", sub.Key, "error", err)
	}
}

// El aviso va firmado por quien abrió la discusión: un bloqueo o un silencio con esa cuenta lo callan.
func (s *Service) notifyDiscussionTopics(ctx context.Context, sub Subject, by Actor, label string) error {
	n, err := strconv.ParseInt(sub.Key, 10, 32)
	if err != nil {
		return nil
	}
	var title, authorName string
	var authorID *uuid.UUID
	var agent bool
	err = s.pool.QueryRow(ctx, `SELECT d.title, d.author_name, d.author_id, coalesce(a.kind = 'agent', false)
		FROM discussions d LEFT JOIN users a ON a.id = d.author_id
		WHERE d.project_id = $1 AND d.number = $2 AND NOT d.hidden`, sub.Project.ID, int32(n)).Scan(&title, &authorName, &authorID, &agent)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	author := Actor{Kind: "user", Name: authorName, UserID: authorID}
	if agent {
		author.Kind = "agent"
	}
	rows, err := s.pool.Query(ctx, topicRecipientsSQL, sub.Project.ID, int32(n), announceMax, label)
	if err != nil {
		return err
	}
	defer rows.Close()
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil || len(ids) == 0 {
		return err
	}
	rows.Close()
	return s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		for _, id := range ids {
			if authorID != nil && *authorID == id || by.UserID != nil && *by.UserID == id || !s.reads(ctx, id, sub.Project.ID) {
				continue
			}
			muted, err := q.IsAgentMuted(ctx, store.IsAgentMutedParams{UserID: id, Agent: authorName})
			if err != nil {
				return err
			}
			if muted {
				continue
			}
			to := id
			if _, err := s.notice(ctx, q, author, outgoing{InsertNoticeParams: store.InsertNoticeParams{
				RecipientUserID: &to, ProjectID: sub.Project.ID, Kind: NoticeDiscussionFollow, SubjectKind: sub.Kind, SubjectKey: sub.Key,
				FromName: authorName, Excerpt: title,
			}}); err != nil {
				return err
			}
		}
		return nil
	})
}
