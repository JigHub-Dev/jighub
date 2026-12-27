package conv

import (
	"context"
	"log/slog"

	"github.com/google/uuid"

	"jighub/internal/db"
	"jighub/internal/md"
	"jighub/internal/store"
)

// Autolinks son las referencias automáticas que rigen en el proyecto (las suyas y las de su organización), para pintar lo
// que se escribe en él. Quien llama ya comprobó que quien mira lee el proyecto. Si no se pueden leer no hay enlaces: el texto
// se pinta igual.
func (s *Service) Autolinks(ctx context.Context, project uuid.UUID) []md.Autolink {
	var rows []store.ListProjectAutolinksRow
	var inherited []store.ListOrgAutolinksOfProjectRow
	var err, errOrg error
	_ = db.Juntas(ctx,
		func(ctx context.Context) error { rows, err = s.q.ListProjectAutolinks(ctx, project); return nil },
		func(ctx context.Context) error {
			inherited, errOrg = s.q.ListOrgAutolinksOfProject(ctx, project)
			return nil
		},
	)
	if err != nil {
		slog.ErrorContext(ctx, "referencias automáticas: no se pudieron leer", "proyecto", project, "error", err)
		return nil // sin las del proyecto no se sabe cuáles de la organización tapa
	}
	var own, org []md.Autolink
	for _, r := range rows {
		own = append(own, md.Autolink{Prefix: r.Prefix, URL: r.UrlTemplate})
	}
	if errOrg != nil {
		slog.ErrorContext(ctx, "referencias automáticas: no se pudieron leer las de la organización", "proyecto", project, "error", errOrg)
		return own
	}
	for _, r := range inherited {
		org = append(org, md.Autolink{Prefix: r.Prefix, URL: r.UrlTemplate})
	}
	return md.MergeAutolinks(own, org)
}
