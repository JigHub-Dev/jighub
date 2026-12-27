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

// AutolinksAmong es Autolinks para una lista que junta varios proyectos: las dos consultas van una vez para todos. Cada id
// de projects sale en el resultado, también sin reglas.
func (s *Service) AutolinksAmong(ctx context.Context, projects []uuid.UUID) map[uuid.UUID][]md.Autolink {
	var rows []store.ListProjectAutolinksAmongRow
	var inherited []store.ListOrgAutolinksAmongRow
	var err, errOrg error
	_ = db.Juntas(ctx,
		func(ctx context.Context) error { rows, err = s.q.ListProjectAutolinksAmong(ctx, projects); return nil },
		func(ctx context.Context) error {
			inherited, errOrg = s.q.ListOrgAutolinksAmong(ctx, projects)
			return nil
		},
	)
	out := make(map[uuid.UUID][]md.Autolink, len(projects))
	for _, id := range projects {
		out[id] = nil
	}
	if err != nil {
		slog.ErrorContext(ctx, "referencias automáticas: no se pudieron leer", "proyectos", len(projects), "error", err)
		return out
	}
	own, org := map[uuid.UUID][]md.Autolink{}, map[uuid.UUID][]md.Autolink{}
	for _, r := range rows {
		own[r.ProjectID] = append(own[r.ProjectID], md.Autolink{Prefix: r.Prefix, URL: r.UrlTemplate})
	}
	if errOrg != nil {
		slog.ErrorContext(ctx, "referencias automáticas: no se pudieron leer las de la organización", "proyectos", len(projects), "error", errOrg)
		inherited = nil
	}
	for _, r := range inherited {
		org[r.ProjectID] = append(org[r.ProjectID], md.Autolink{Prefix: r.Prefix, URL: r.UrlTemplate})
	}
	for _, id := range projects {
		out[id] = own[id]
		if errOrg == nil {
			out[id] = md.MergeAutolinks(own[id], org[id])
		}
	}
	return out
}
