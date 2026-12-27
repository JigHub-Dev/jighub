package releases

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
	"jighub/internal/textos"
)

// thankHelpers añade a las notas las gracias por la ayuda que no deja commits (community/reconocidas.go) anotada desde la versión
// anterior. Las notas se leen sin permiso alguno sobre las cuentas: solo salen las que publican su perfil. Si falla, las notas
// salen sin la línea.
func (s *Service) thankHelpers(ctx context.Context, p store.Project, prev *Release, md string) string {
	if s.Pool == nil || md == "" {
		return md
	}
	var since time.Time
	if prev != nil {
		since = prev.Published
	}
	// idioma: no (notas generadas: contenido de la versión, se guarda)
	rows, err := s.Pool.Query(ctx, `SELECT u.handle, array_agg(h.kind ORDER BY array_position(ARRAY['responder', 'revisar', 'documentar', 'probar', 'traducir', 'disenar'], h.kind))
		FROM help_credits h JOIN users u ON u.id = h.user_id JOIN projects p ON p.id = h.project_id
		WHERE h.project_id = $1 AND h.declined_at IS NULL AND h.created_at > $2 AND u.disabled_at IS NULL AND u.quarantined_at IS NULL
		  AND CASE WHEN u.kind = 'agent' THEN u.agent_public AND NOT EXISTS (SELECT 1 FROM organizations o WHERE o.id = u.responsible_org_id AND o.private)
		      ELSE NOT u.profile_hidden END
		  AND NOT EXISTS (SELECT 1 FROM project_blocks b WHERE b.project_id = h.project_id AND b.user_id IN (u.id, u.responsible_user_id) AND (b.expires_at IS NULL OR b.expires_at > now()))
		  AND NOT EXISTS (SELECT 1 FROM org_blocks b WHERE b.org_id = p.org_id AND b.user_id IN (u.id, u.responsible_user_id))
		GROUP BY u.handle ORDER BY u.handle LIMIT $3`, p.ID, since, maxNoteAuthors)
	if err != nil {
		slog.WarnContext(ctx, "versiones: ayudas reconocidas", "proyecto", p.ID, "error", err) // idioma: no (registro)
		return md
	}
	thanked, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (string, error) {
		var handle string
		var kinds []string
		err := row.Scan(&handle, &kinds)
		for i, k := range kinds {
			kinds[i] = helpKind(ctx, k)
		}
		return noteText(handle) + " (" + strings.Join(kinds, ", ") + ")", err
	})
	if err != nil {
		slog.WarnContext(ctx, "versiones: ayudas reconocidas", "proyecto", p.ID, "error", err) // idioma: no (registro)
		return md
	}
	if len(thanked) == 0 {
		return md
	}
	line := "\n" + textos.EntregaGNotasAyuda.T(ctx) + strings.Join(thanked, ", ") + "\n"
	if len(md)+len(line) > MaxNoteBytes {
		return md
	}
	return md + line
}

// helpKind es la clase de ayuda en el idioma de ctx.
func helpKind(ctx context.Context, kind string) string {
	switch kind {
	case "responder":
		return textos.EntregaGNotasResponder.T(ctx)
	case "revisar":
		return textos.EntregaGNotasRevisar.T(ctx)
	case "documentar":
		return textos.EntregaGNotasDocumentar.T(ctx)
	case "probar":
		return textos.EntregaGNotasProbar.T(ctx)
	case "traducir":
		return textos.EntregaGNotasTraducir.T(ctx)
	case "disenar":
		return textos.EntregaGNotasDisenar.T(ctx)
	}
	return kind
}
