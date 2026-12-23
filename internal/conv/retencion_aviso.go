package conv

// El aviso de que hay textos en espera (retencion.go). Es uno por persona y proyecto mientras siga abierto, no uno por envío:
// así la cola no sirve para llenar de avisos a quien mantiene. Solo lo recibe quien puede aprobar y lleva cuántos esperan y en
// qué proyecto, nada de lo escrito ni de quién. No es un evento: no sale en webhooks ni en la actividad. El correo sale como el
// de cualquier excepción de operación (solo a quien encendió los inmediatos) y una vez por aviso abierto.

import (
	"context"
	"log/slog"
	"slices"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/notify"
)

// heldApprovers son a quienes se avisa: quienes pueden aprobar por el proyecto o su organización y, si no hay nadie así, quien
// pueda (quien administra la instalación).
func (s *Service) heldApprovers(ctx context.Context, project uuid.UUID) ([]uuid.UUID, error) {
	// Se pregunta por otras personas: la sesión y el origen de la petición no son suyos.
	ctx = authz.WithoutOrigin(authz.WithSession(ctx, nil))
	all, err := s.Moderators(ctx, project)
	if err != nil {
		return nil, err
	}
	if all == nil {
		all = []uuid.UUID{}
	}
	if s.LocalModerators == nil {
		return all, nil
	}
	local, err := s.LocalModerators(ctx, project)
	if err != nil {
		return nil, err
	}
	near := slices.DeleteFunc(slices.Clone(all), func(id uuid.UUID) bool { return !slices.Contains(local, id) })
	if len(near) == 0 {
		return all, nil
	}
	return near, nil
}

// HeldNotice pone al día el aviso de lo que espera en el proyecto. arrived dice que acaba de entrar un texto: quien puede
// aprobar y no tiene el aviso abierto lo recibe. Sin ello (alguien decidió) solo se corrige el número de los que hay abiertos,
// y sin nada en espera se cierran. Un fallo se anota y no deshace lo ya guardado.
func (s *Service) HeldNotice(ctx context.Context, project uuid.UUID, arrived bool) {
	if s.pool == nil || s.Moderators == nil {
		return
	}
	if err := s.heldNotice(ctx, project, arrived); err != nil {
		slog.WarnContext(ctx, "conv: no se pudo avisar de lo que espera", "proyecto", project, "error", err)
	}
}

func (s *Service) heldNotice(ctx context.Context, project uuid.UUID, arrived bool) error {
	db, kind := s.heldDB(), string(notify.KindHeld)
	n, err := s.HeldCount(ctx, project)
	if err != nil {
		return err
	}
	if n == 0 {
		_, err := db.Exec(ctx, `UPDATE notifications SET state = 'hecha', done_at = now() WHERE project_id = $1 AND kind = $2 AND state <> 'hecha'`, project, kind)
		return err
	}
	to, err := s.heldApprovers(ctx, project)
	if err != nil {
		return err
	}
	// Quien ya no puede aprobar no se queda con la cuenta de lo que espera.
	if _, err := db.Exec(ctx, `DELETE FROM notifications WHERE project_id = $1 AND kind = $2 AND NOT (user_id = ANY($3::uuid[]))`, project, kind, to); err != nil {
		return err
	}
	what := " textos esperan tu aprobación en "
	if n == 1 {
		what = " texto espera tu aprobación en "
	}
	if !arrived {
		_, err := db.Exec(ctx, `UPDATE notifications m SET count = $3::int, title = $3::int::text || $4::text || o.slug || '/' || p.slug
			FROM projects p JOIN organizations o ON o.id = p.org_id
			WHERE p.id = $1 AND m.project_id = p.id AND m.kind = $2 AND m.state <> 'hecha'`, project, kind, n, what)
		return err
	}
	// Uno ya visto vuelve a marcarse como nuevo una vez al día como mucho, y el correo no se repite.
	_, err = db.Exec(ctx, `INSERT INTO notifications AS m (user_id, project_id, kind, urgency, group_key, subject, title, href, count)
		SELECT u.id, p.id, $2, $5, 'primeras:' || p.id::text, 'en-espera', $3::int::text || $4::text || o.slug || '/' || p.slug,
			'/' || o.slug || '/' || p.slug || '/en-espera', $3::int
		FROM projects p JOIN organizations o ON o.id = p.org_id CROSS JOIN unnest($6::uuid[]) AS u(id)
		WHERE p.id = $1
		ON CONFLICT (user_id, group_key) WHERE group_key <> '' AND state <> 'hecha' DO UPDATE SET
			count = EXCLUDED.count, title = EXCLUDED.title, href = EXCLUDED.href,
			state = CASE WHEN m.state = 'vista' AND m.updated_at < now() - interval '1 day' THEN 'nueva' ELSE m.state END,
			updated_at = CASE WHEN m.updated_at < now() - interval '1 day' THEN now() ELSE m.updated_at END`,
		project, kind, n, what, string(notify.Immediate), to)
	return err
}
