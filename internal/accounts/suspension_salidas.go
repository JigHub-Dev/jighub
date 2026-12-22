package accounts

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/store"
)

// Lo que una cuenta suspendida deja fuera de sus proyectos: sus webhooks y espejos se pausan siempre, y lo que escribió en
// proyectos ajenos se oculta si quien suspende lo pide. Todo queda apuntado en la suspensión, y levantarla lo devuelve.

// hiddenDiscussion nombra una discusión que ocultó la suspensión.
type hiddenDiscussion struct {
	Project uuid.UUID `json:"p"`
	Number  int32     `json:"n"`
	By      uuid.UUID `json:"by"` // si después la oculta otra persona, levantar no la devuelve
}

// inSuspension corre fn sobre lo apuntado en la suspensión de user, con su fila bloqueada, y guarda lo que fn añada.
func (s *Service) inSuspension(ctx context.Context, user uuid.UUID, fn func(ctx context.Context, tx pgx.Tx, h *suspensionHidden) error) error {
	all := cutEverywhere(ctx)
	tx, err := s.pool.Begin(all)
	if err != nil {
		return err
	}
	defer tx.Rollback(all)
	var raw []byte
	if err := tx.QueryRow(all, `SELECT hidden FROM account_suspensions WHERE user_id = $1 FOR UPDATE`, user).Scan(&raw); err != nil {
		return err
	}
	var h suspensionHidden
	if err := json.Unmarshal(raw, &h); err != nil {
		return err
	}
	if err := fn(all, tx, &h); err != nil {
		return err
	}
	if raw, err = json.Marshal(h); err != nil {
		return err
	}
	if _, err := tx.Exec(all, `UPDATE account_suspensions SET hidden = $2 WHERE user_id = $1`, user, raw); err != nil {
		return err
	}
	return tx.Commit(all)
}

func ids(ctx context.Context, tx pgx.Tx, sql string, args ...any) ([]uuid.UUID, error) {
	rows, err := tx.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// pauseOutgoing pausa los webhooks y espejos que creó la persona o sus agentes, y los de las organizaciones que solo ella dirige.
func (s *Service) pauseOutgoing(ctx context.Context, user uuid.UUID, agents []string, orgs []uuid.UUID) error {
	return s.inSuspension(ctx, user, func(ctx context.Context, tx pgx.Tx, h *suspensionHidden) error {
		who, err := ids(ctx, tx, `SELECT id FROM users WHERE id = $1 OR handle = ANY($2)`, user, agents)
		if err != nil {
			return err
		}
		hooks, err := ids(ctx, tx, `UPDATE webhooks SET paused_at = now(), paused_reason = 'Cuenta suspendida.', updated_at = now()
			WHERE paused_at IS NULL AND (created_by = ANY($1) OR org_id = ANY($2)) RETURNING id`, who, orgs)
		if err != nil {
			return err
		}
		mirrors, err := ids(ctx, tx, `UPDATE project_mirrors SET status = 'pausado', pause_reason = 'suspension', updated_at = now()
			WHERE status = 'activo' AND (created_by = ANY($1) OR org_id = ANY($2)) RETURNING id`, who, orgs)
		if err != nil {
			return err
		}
		pushes, err := ids(ctx, tx, `UPDATE project_push_mirrors SET status = 'pausado', pause_reason = 'suspension', updated_at = now()
			WHERE status = 'activo' AND (created_by = ANY($1) OR org_id = ANY($2)) RETURNING id`, who, orgs)
		if err != nil {
			return err
		}
		h.Webhooks, h.Mirrors = append(h.Webhooks, hooks...), append(h.Mirrors, mirrors...)
		h.PushMirrors = append(h.PushMirrors, pushes...)
		return nil
	})
}

// HideWritings oculta, de una persona suspendida, los comentarios, descripciones y discusiones suyos y de sus agentes en los
// proyectos de otros. Ocultar no es eliminar: quien modera los sigue viendo. Los títulos de issues no se pueden ocultar.
func (s *Service) HideWritings(ctx context.Context, c Caller, handle string) (int, error) {
	if err := s.mustAdmin(ctx, c, "cuentas"); err != nil {
		return 0, err
	}
	u, err := s.userByHandle(ctx, strings.TrimPrefix(strings.TrimSpace(handle), "@"))
	if err != nil {
		return 0, err
	}
	n := 0
	err = s.inSuspension(ctx, u.ID, func(ctx context.Context, tx pgx.Tx, h *suspensionHidden) error {
		who, err := ids(ctx, tx, `SELECT id FROM users WHERE id = $1 OR handle = ANY($2) OR responsible_user_id = $1`, u.ID, h.Agents)
		if err != nil {
			return err
		}
		own := make([]uuid.UUID, 0, len(h.Projects))
		for id := range h.Projects {
			own = append(own, id)
		}
		closed := append([]uuid.UUID{}, h.Closed...) // nunca nil: «<> ALL(NULL)» no deja pasar nada
		// Ajeno es todo lo que no está en una organización que se cerró con la suspensión (esas quedan en privado).
		const theirs = ` AND p.org_id <> ALL($2) AND p.id <> ALL($3)`
		comments, err := ids(ctx, tx, `
			INSERT INTO conv_moderation (project_id, subject_kind, subject_key, kind, comment_id, reason, by_id, by_name)
			SELECT c.project_id, c.subject_kind, c.subject_key, 'hidden', c.id, 'spam', $4, $5
			FROM conv_comments c JOIN projects p ON p.id = c.project_id
			WHERE (c.author_id = ANY($1) OR c.author_kind = 'agent' AND c.author_id IS NULL AND c.author_name IN (SELECT handle FROM users WHERE id = ANY($1)))
				AND c.deleted_at IS NULL AND c.pending_by IS NULL`+theirs+`
			ON CONFLICT DO NOTHING RETURNING id`, who, closed, own, c.Actor.ID, c.Actor.Handle)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `UPDATE discussions d SET hidden = true, pinned = false, hidden_by = $4 FROM projects p
			WHERE p.id = d.project_id AND d.author_id = ANY($1) AND NOT d.hidden`+theirs+`
			RETURNING d.project_id, d.number, d.hidden_by`, who, closed, own, c.Actor.ID)
		if err != nil {
			return err
		}
		discussions, err := pgx.CollectRows(rows, pgx.RowToStructByPos[hiddenDiscussion])
		if err != nil {
			return err
		}
		n = len(comments) + len(discussions)
		h.Comments, h.Discussions = append(h.Comments, comments...), append(h.Discussions, discussions...)
		return audit.Write(ctx, store.New(tx), audit.Event{Action: "moderation.writings.hide", ResourceKind: "user", ResourceID: u.Handle, IP: c.IP,
			Detail: map[string]any{"comentarios": len(comments), "discusiones": len(discussions)}}.By(c.Actor))
	})
	return n, err
}

// restoreOutgoing devuelve lo que pausó y ocultó la suspensión. Lo que alguien haya cambiado después se respeta.
func (s *Service) restoreOutgoing(ctx context.Context, h suspensionHidden) error {
	all := cutEverywhere(ctx)
	projects, numbers := make([]uuid.UUID, len(h.Discussions)), make([]int32, len(h.Discussions))
	by := make([]uuid.UUID, len(h.Discussions))
	for i, d := range h.Discussions {
		projects[i], numbers[i], by[i] = d.Project, d.Number, d.By
	}
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`UPDATE webhooks SET paused_at = NULL, paused_reason = '', failures = 0, updated_at = now() WHERE id = ANY($1) AND paused_reason = 'Cuenta suspendida.'`, []any{h.Webhooks}},
		{`UPDATE project_mirrors SET status = 'activo', pause_reason = '', next_run_at = now(), updated_at = now() WHERE id = ANY($1) AND pause_reason = 'suspension'`, []any{h.Mirrors}},
		{`UPDATE project_push_mirrors SET status = 'activo', pause_reason = '', next_run_at = now(), updated_at = now() WHERE id = ANY($1) AND pause_reason = 'suspension'`, []any{h.PushMirrors}},
		{`DELETE FROM conv_moderation WHERE id = ANY($1) AND kind = 'hidden'`, []any{h.Comments}},
		{`UPDATE discussions d SET hidden = false, hidden_by = NULL FROM unnest($1::uuid[], $2::int[], $3::uuid[]) AS x(p, n, b) WHERE d.project_id = x.p AND d.number = x.n AND d.hidden_by = x.b`, []any{projects, numbers, by}},
	} {
		if _, err := s.pool.Exec(all, q.sql, q.args...); err != nil {
			return err
		}
	}
	return nil
}
