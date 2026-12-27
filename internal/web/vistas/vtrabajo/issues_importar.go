package vtrabajo

import (
	"context"
	"time"

	"jighub/internal/issueimport"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// IssueImportVM es el dato del formulario de importación.
type IssueImportVM struct {
	vbase.Page
	Base          string
	Kind          string // github | gitlab | gitea
	Repo          string
	Server        string // servidor de GitLab (vacío es gitlab.com) o de Gitea/Forgejo
	IncludeClosed bool
	Last          *issueimport.Run
}

// IssueImportRunVM es el dato de la página de avance.
type IssueImportRunVM struct {
	vbase.Page
	Base string
	Run  issueimport.Run
}

// importAgainHref es el formulario ya relleno con el origen y el repositorio de una importación.
func importAgainHref(base string, r issueimport.Run) string {
	if r.Kind == issueimport.KindCSV {
		return base + "/importar/csv"
	}
	h := base + "/importar?origen=" + r.Kind + "&repo=" + vbase.Qs(r.Repo)
	if r.Server != "" {
		h += "&servidor=" + vbase.Qs(r.Server)
	}
	return h
}

func importAgo(ctx context.Context, t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return textos.IssuesIImpUiHaceNada.T(ctx)
	case d < time.Hour:
		return textos.IssuesIImpUiHaceMin.T(ctx, vbase.Nstr(int(d/time.Minute)))
	}
	return textos.IssuesIImpUiHaceHoras.T(ctx, vbase.Nstr(int(d/time.Hour)))
}
