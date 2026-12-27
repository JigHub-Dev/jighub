package aparatos

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/rls"
	"jighub/internal/terminalid"
)

// ClosedDays es cuánto se sigue enseñando lo cerrado, y ClosedMax cuántas cosas como mucho.
const (
	ClosedDays = 30
	ClosedMax  = 30
)

// Past es lo que ya no está en la lista: los tokens y autorizaciones cerrados hace poco, con su último uso, de la cuenta y de
// los agentes a su cargo. Con only, solo esa credencial, esté cerrada o no. Lo de los agentes de una organización no sale.
func (s *Service) Past(ctx context.Context, v Viewer, only *uuid.UUID) ([]Item, error) {
	if !Allowed(ctx, s.az, v.Actor) {
		return nil, ErrForbidden
	}
	accs, err := s.accounts(ctx, v)
	if err != nil {
		return nil, err
	}
	var ids []uuid.UUID
	for _, a := range accs {
		if a.id == v.Actor.ID || a.org == nil {
			ids = append(ids, a.id)
		}
	}
	ctx = rls.Maintenance(ctx, "lo cerrado de una cuenta y de sus agentes") // idioma: no
	rows, err := s.pool.Query(ctx, `SELECT x.kind, x.client, x.id, x.user_id, u.handle, u.kind = 'agent', x.name, x.created_at, x.last_used_at, x.last_ip, x.revoked_at
		FROM (
			SELECT 'token' AS kind, '' AS client, t.id, t.user_id, t.name, t.created_at, t.last_used_at, COALESCE(t.last_used_ip, '') AS last_ip, t.revoked_at
			  FROM api_tokens t WHERE t.user_id = ANY($1)
			UNION ALL
			SELECT CASE WHEN g.jkt <> '' THEN 'jig' ELSE 'aplicacion' END, a.client_id, g.id, g.user_id, COALESCE(NULLIF(g.machine, ''), a.name),
			       g.created_at, g.last_used_at, COALESCE(g.last_used_ip, ''), g.revoked_at
			  FROM oauth_grants g JOIN oauth_apps a ON a.id = g.app_id WHERE g.user_id = ANY($1) AND g.runner_id IS NULL
		) x JOIN users u ON u.id = x.user_id
		WHERE CASE WHEN $2::uuid IS NULL THEN x.revoked_at > now() - make_interval(days => $3) ELSE x.id = $2 END
		ORDER BY x.revoked_at DESC NULLS LAST LIMIT $4`, ids, only, ClosedDays, ClosedMax)
	if err != nil {
		return nil, err
	}
	var out []Item
	var (
		it                     Item
		kind, client           string
		created, last, revoked pgtype.Timestamptz
	)
	_, err = pgx.ForEachRow(rows, []any{&kind, &client, &it.ID, &it.Account, &it.Handle, &it.Agent, &it.Name, &created, &last, &it.LastIP, &revoked}, func() error {
		x := it
		x.Kind, x.Created, x.LastUsed, x.Revoked = Kind(kind), created.Time, last.Time, time.Time{}
		if revoked.Valid {
			x.Revoked = revoked.Time
		}
		if client == terminalid.ClientID {
			x.Kind = Terminal
		}
		out = append(out, x)
		return nil
	})
	return out, err
}
