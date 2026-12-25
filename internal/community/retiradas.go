package community

// Lo que se oculta o se retira de una cuenta (tabla takedowns, que llenan y cierran los disparadores de la migración
// 20261236700000): su autora lo ve con el motivo, puede apelar una vez y sabe en qué quedó. Quien reportó ve en qué quedó lo
// suyo, sin datos de la otra parte.

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
)

// MaxTakedownAppeal es el largo de una apelación y de la respuesta.
const MaxTakedownAppeal = 1000

// Takedown es algo oculto o retirado. ByID es quién lo hizo: solo sirve para decidir quién revisa y no se enseña.
type Takedown struct {
	ID          uuid.UUID
	UserID      *uuid.UUID
	OrgID       *uuid.UUID
	AuthorID    *uuid.UUID
	ProjectID   *uuid.UUID
	ByID        *uuid.UUID
	Kind        string
	Ref         string
	Reason      string
	CreatedAt   time.Time
	RestoredAt  *time.Time
	Appeal      string
	AppealedAt  *time.Time
	AppealedBy  *uuid.UUID
	Outcome     string // '' | mantenida | restaurada
	OutcomeNote string
}

const takedownCols = `id, user_id, organization_id, author_id, project_id, by_id, kind, ref, reason, created_at, restored_at,
	appeal, appealed_at, appealed_by, outcome, outcome_note`

func (t *Takedown) dest() []any {
	return []any{&t.ID, &t.UserID, &t.OrgID, &t.AuthorID, &t.ProjectID, &t.ByID, &t.Kind, &t.Ref, &t.Reason, &t.CreatedAt, &t.RestoredAt,
		&t.Appeal, &t.AppealedAt, &t.AppealedBy, &t.Outcome, &t.OutcomeNote}
}

func (s *Service) takedownRows(ctx context.Context, sql string, args ...any) ([]Takedown, error) {
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Takedown, error) {
		var t Takedown
		err := row.Scan(t.dest()...)
		return t, err
	})
}

func (s *Service) takedownRow(ctx context.Context, sql string, args ...any) (Takedown, error) {
	var t Takedown
	err := s.pool.QueryRow(ctx, sql, args...).Scan(t.dest()...)
	return t, err
}

// Takedown es una retirada por su id. Quien llama comprueba que quien mira puede verla.
func (s *Service) Takedown(ctx context.Context, id uuid.UUID) (Takedown, error) {
	t, err := s.takedownRow(ctx, `SELECT `+takedownCols+` FROM takedowns WHERE id = $1`, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, ErrNotFound
	}
	return t, err
}

// ownedOrgs son las organizaciones de las que la cuenta es dueña: lo retirado de ellas es también suyo.
const ownedOrgs = `(SELECT m.org_id FROM org_members m WHERE m.user_id = $1 AND m.role = 'owner' AND NOT m.unaccepted)`

// HasLiveTakedown dice si algo tiene su propia retirada sin levantar.
func (s *Service) HasLiveTakedown(ctx context.Context, kind, ref string) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM takedowns WHERE kind = $1 AND ref = $2 AND restored_at IS NULL)`, kind, ref).Scan(&ok)
	return ok, err
}

// TakedownsOf es lo oculto o retirado de una cuenta: lo suyo, lo que escribió y lo de las organizaciones de las que es dueña.
func (s *Service) TakedownsOf(ctx context.Context, u store.User) ([]Takedown, error) {
	return s.takedownRows(ctx, `SELECT `+takedownCols+` FROM takedowns
		WHERE user_id = $1 OR author_id = $1 OR organization_id IN `+ownedOrgs+`
		ORDER BY created_at DESC, id LIMIT 200`, u.ID)
}

// AppealTakedown apela una retirada: una vez, con texto corto, y solo una persona a quien le toca.
func (s *Service) AppealTakedown(ctx context.Context, id uuid.UUID, by store.User, text string) (Takedown, error) {
	if by.Kind == "agent" {
		return Takedown{}, userError("las apelaciones las hace una persona: pídeselo a quien responde por tu cuenta")
	}
	text = strings.TrimSpace(text)
	if text == "" || utf8.RuneCountInString(text) > MaxTakedownAppeal {
		return Takedown{}, userError("escribe por qué no estás de acuerdo, hasta 1000 caracteres")
	}
	t, err := s.takedownRow(ctx, `UPDATE takedowns SET appeal = $3, appealed_at = now(), appealed_by = $1
		WHERE id = $2 AND appealed_at IS NULL AND restored_at IS NULL AND (user_id = $1 OR organization_id IN `+ownedOrgs+`)
		RETURNING `+takedownCols, by.ID, id, text)
	if !errors.Is(err, pgx.ErrNoRows) {
		return t, err
	}
	var appealed, restored bool
	err = s.pool.QueryRow(ctx, `SELECT appealed_at IS NOT NULL, restored_at IS NOT NULL FROM takedowns
		WHERE id = $2 AND (user_id = $1 OR organization_id IN `+ownedOrgs+`)`, by.ID, id).Scan(&appealed, &restored)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Takedown{}, ErrNotFound
	case err != nil:
		return Takedown{}, err
	case appealed:
		return Takedown{}, userError("ya apelaste esta retirada: solo se puede una vez")
	}
	return Takedown{}, userError("eso ya volvió a verse: no hay nada que apelar")
}

// ProjectLevel dice si es algo que quien mantiene el proyecto puede ocultar y, por tanto, revisar.
func (t Takedown) ProjectLevel() bool {
	return t.ProjectID != nil && (t.Kind == "comment" || t.Kind == "discussion" || t.Kind == "wiki-image" || t.Kind == "help-offer")
}

// TakedownReviewers son las personas que pueden decidir sobre una apelación: quien administra la instalación y, si lo ocultó
// quien mantiene el proyecto, quienes lo mantienen. Nunca quien apela; quien lo ocultó, solo si no hay nadie más.
func (s *Service) TakedownReviewers(ctx context.Context, t Takedown) ([]uuid.UUID, error) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM users WHERE is_instance_admin AND kind <> 'agent' AND disabled_at IS NULL AND deleted_at IS NULL`)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return nil, err
	}
	if t.ProjectLevel() {
		p, err := s.q.GetProjectByID(ctx, *t.ProjectID)
		if err != nil {
			return nil, err
		}
		own, err := s.q.ListProjectOwnModerators(ctx, store.ListProjectOwnModeratorsParams{OrgID: p.OrgID, Visibility: p.Visibility, ProjectID: p.ID})
		if err != nil {
			return nil, err
		}
		// Lo que ocultó quien administra sin mantener el proyecto no lo deshace quien lo mantiene.
		instance := t.ByID != nil && slices.Contains(ids, *t.ByID) && !slices.Contains(own, *t.ByID)
		if !instance {
			if ids, err = s.q.ListProjectModerators(ctx, store.ListProjectModeratorsParams{OrgID: p.OrgID, Visibility: p.Visibility, ProjectID: p.ID}); err != nil {
				return nil, err
			}
		}
	}
	ids = slices.DeleteFunc(ids, func(id uuid.UUID) bool {
		return t.UserID != nil && id == *t.UserID || t.AppealedBy != nil && id == *t.AppealedBy
	})
	if t.ByID != nil && len(ids) > 1 {
		ids = slices.DeleteFunc(ids, func(id uuid.UUID) bool { return id == *t.ByID })
	}
	return ids, nil
}

// pendingAppeal es la retirada con una apelación sin decidir que by puede decidir.
func (s *Service) pendingAppeal(ctx context.Context, id uuid.UUID, by store.User, note string) (Takedown, string, error) {
	if by.Kind == "agent" {
		return Takedown{}, "", userError("las apelaciones las resuelven personas")
	}
	note = strings.TrimSpace(note)
	if note == "" || utf8.RuneCountInString(note) > MaxTakedownAppeal {
		return Takedown{}, "", userError("escribe el motivo de tu decisión, hasta 1000 caracteres: lo lee quien apeló")
	}
	t, err := s.Takedown(ctx, id)
	if err != nil {
		return t, "", err
	}
	if t.AppealedAt == nil || t.Outcome != "" || t.RestoredAt != nil {
		return t, "", userError("esa apelación ya no está pendiente")
	}
	ids, err := s.TakedownReviewers(ctx, t)
	if err != nil {
		return t, "", err
	}
	if !slices.Contains(ids, by.ID) {
		return t, "", userError("esta apelación la resuelve otra persona")
	}
	return t, note, nil
}

// KeepTakedown rechaza la apelación: lo retirado sigue así, con el motivo que lee quien apeló.
func (s *Service) KeepTakedown(ctx context.Context, id uuid.UUID, by store.User, note string) (Takedown, error) {
	t, note, err := s.pendingAppeal(ctx, id, by, note)
	if err != nil {
		return t, err
	}
	out, err := s.takedownRow(ctx, `UPDATE takedowns SET outcome = 'mantenida', outcome_note = $2, resolved_by = $3, resolved_at = now()
		WHERE id = $1 AND outcome = '' AND restored_at IS NULL RETURNING `+takedownCols, id, note, by.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, userError("esa apelación ya no está pendiente")
	}
	return out, err
}

// PrepareRestore comprueba que by puede aceptar la apelación y deja apuntado el motivo. Después quien llama vuelve a enseñar lo
// retirado y cierra con FinishRestore.
func (s *Service) PrepareRestore(ctx context.Context, id uuid.UUID, by store.User, note string) (Takedown, error) {
	t, note, err := s.pendingAppeal(ctx, id, by, note)
	if err != nil {
		return t, err
	}
	_, err = s.pool.Exec(ctx, `UPDATE takedowns SET outcome_note = $2, resolved_by = $3 WHERE id = $1 AND outcome = ''`, id, note, by.ID)
	return t, err
}

// FinishRestore da por restaurada la retirada, si la vuelta a la vista no la cerró ya.
func (s *Service) FinishRestore(ctx context.Context, id uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `UPDATE takedowns SET restored_at = coalesce(restored_at, now()), outcome = 'restaurada', resolved_at = now()
		WHERE id = $1 AND outcome = ''`, id)
	return err
}

// PendingAppeals son las apelaciones sin decidir que by puede decidir, las 100 más antiguas; con projectID, solo las de ese
// proyecto.
func (s *Service) PendingAppeals(ctx context.Context, by store.User, projectID *uuid.UUID) ([]Takedown, error) {
	const most = 100
	var out []Takedown
	var after *uuid.UUID // la última mirada: el tope cuenta las de by, no las leídas
	for {
		page, err := s.takedownRows(ctx, `SELECT `+takedownCols+` FROM takedowns
			WHERE appealed_at IS NOT NULL AND outcome = '' AND restored_at IS NULL AND ($1::uuid IS NULL OR project_id = $1)
			  AND ($2::uuid IS NULL OR (appealed_at, id) > (SELECT a.appealed_at, a.id FROM takedowns a WHERE a.id = $2))
			ORDER BY appealed_at, id LIMIT $3`, projectID, after, most)
		if err != nil {
			return nil, err
		}
		for _, t := range page {
			ids, err := s.TakedownReviewers(ctx, t)
			if err != nil {
				return nil, err
			}
			if slices.Contains(ids, by.ID) {
				if out = append(out, t); len(out) == most {
					return out, nil
				}
			}
		}
		if len(page) < most {
			return out, nil
		}
		after = &page[len(page)-1].ID
	}
}

// TakedownPlace es dónde estaba lo retirado, para nombrarlo y enlazarlo. No lleva el texto oculto.
type TakedownPlace struct {
	ID          uuid.UUID
	Org         string
	Project     string
	SubjectKind string // de un comentario
	SubjectKey  string
	Role        string // description | comment
	Discussion  int32
	Snippet     string // la clave del fragmento
	Owner       string // el usuario que responde, si es una persona
	Appellant   string // quien apeló
}

// TakedownPlaces dice dónde está cada retirada de ids.
func (s *Service) TakedownPlaces(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]TakedownPlace, error) {
	out := map[uuid.UUID]TakedownPlace{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT t.id, coalesce(o.slug, ''), coalesce(p.slug, ''), coalesce(c.subject_kind, ''), coalesce(c.subject_key, ''),
			coalesce(c.role, ''), coalesce(d.number, 0), coalesce(sn.key, ''), coalesce(u.handle, ''), coalesce(a.handle, '')
		FROM takedowns t
		LEFT JOIN projects p ON p.id = t.project_id
		LEFT JOIN organizations o ON o.id = coalesce(p.org_id, t.organization_id)
		LEFT JOIN conv_comments c ON t.kind = 'comment' AND c.id::text = t.ref
		LEFT JOIN discussions d ON t.kind = 'discussion' AND d.id::text = t.ref
		LEFT JOIN snippet_comments sc ON t.kind = 'snippet-comment' AND sc.id::text = t.ref
		LEFT JOIN snippets sn ON sn.id = sc.snippet_id OR t.kind = 'snippet' AND sn.id::text = t.ref
		LEFT JOIN users u ON u.id = t.user_id
		LEFT JOIN users a ON a.id = t.appealed_by
		WHERE t.id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[TakedownPlace])
	if err != nil {
		return nil, err
	}
	for _, p := range list {
		out[p.ID] = p
	}
	return out, nil
}

// NotifyAppeal avisa dentro de jighub, sin correo, a quienes tienen que revisar la apelación. No lleva su texto.
func (s *Service) NotifyAppeal(ctx context.Context, t Takedown, reviewers []uuid.UUID, href string) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO notifications (user_id, project_id, kind, urgency, group_key, subject, title, body, href, emailed_at)
		SELECT u.id, $2, 'apelacion', 'inmediata', 'apelacion-retirada:' || $3::text, 'retirada ' || $3::text,
			'Apelación de algo oculto o retirado', 'Espera que alguien la revise.', $4, now()
		FROM users u WHERE u.id = ANY($1)
		ON CONFLICT (user_id, group_key) WHERE group_key <> '' AND state <> 'hecha' DO NOTHING`, reviewers, t.ProjectID, t.ID.String(), href)
	return err
}

// OwnReport es un reporte visto por quien lo puso: nada de la otra parte ni de quien lo resolvió.
type OwnReport struct {
	Kind      string
	Href      string
	Reason    string
	State     string // abierto | resuelto | descartado
	CreatedAt time.Time
}

// ReportsOf son los reportes que puso una cuenta, el más reciente primero.
func (s *Service) ReportsOf(ctx context.Context, userID uuid.UUID) ([]OwnReport, error) {
	rows, err := s.pool.Query(ctx, `SELECT target_kind, target_href, reason, state, created_at FROM reports
		WHERE reporter_id = $1 ORDER BY created_at DESC, id LIMIT 100`, userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[OwnReport])
}
