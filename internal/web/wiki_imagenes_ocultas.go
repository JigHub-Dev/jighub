package web

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/wiki"
)

// Ocultar y restaurar imágenes de la wiki, desde su página o al resolver un reporte. Son acciones de personas que mantienen
// el proyecto y quedan en la auditoría.

func init() {
	issuesImportarAudit("moderation.wiki_image.hide", textos.IssuesDWikiAudOculta)
	issuesImportarAudit("moderation.wiki_image.show", textos.IssuesDWikiAudMostrada)
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		p.HandleFunc("POST /{org}/{proj}/wiki/-/imagen/{id}/ocultar", s.project(s.writer(authz.ProjectSettings, s.wikiImageHide)))
		p.HandleFunc("POST /{org}/{proj}/wiki/-/imagen/{id}/mostrar", s.project(s.writer(authz.ProjectSettings, s.wikiImageShow)))
	})
}

func (s *Server) wikiImageHide(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	s.wikiImageModerate(w, r, ref, u, true)
}

func (s *Server) wikiImageShow(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	s.wikiImageModerate(w, r, ref, u, false)
}

func (s *Server) wikiImageModerate(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User, hide bool) {
	ctx := r.Context()
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	if !s.canModerate(ctx, &u, ref) {
		s.deny(w, r, ref)
		return
	}
	if !s.formOrFail(w, r) {
		return
	}
	action, done := "moderation.wiki_image.show", textos.IssuesDWikiImagenRestaurada.T(ctx)
	changed := true
	if hide {
		action, done = "moderation.wiki_image.hide", textos.IssuesDWikiImagenOculta.T(ctx)
		changed, err = s.wiki.HideImage(ctx, ref.Project, wikiWho(&u), id)
	} else {
		err = s.wiki.ShowImage(ctx, ref.Project, wikiWho(&u), id)
	}
	to := wikiBase(ref) + "/-/imagenes"
	var we *wiki.Error
	if errors.As(err, &we) {
		s.finish(w, r, to, errString(we.Mensaje(ctx)), "")
		return
	}
	if err != nil {
		s.finish(w, r, to, err, "")
		return
	}
	if changed {
		s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: action, ResourceKind: "wiki-image", ResourceID: id.String(), IP: clientIP(r)}.By(authz.ActorOf(u)))
	}
	s.finish(w, r, to, nil, done)
}

// hideReportedImage oculta la imagen de un reporte.
func (s *Server) hideReportedImage(ctx context.Context, rep store.Report, by store.User, record hideRecord) (string, error) {
	id, err := uuid.Parse(rep.TargetID)
	if err != nil || rep.ProjectID == nil {
		return "", errString(textos.IssuesDWikiImagenNoHay.T(ctx))
	}
	p, err := s.q.GetProjectByID(ctx, *rep.ProjectID)
	if err != nil {
		return "", err
	}
	changed, err := s.wiki.HideImage(ctx, p, wikiWho(&by), id)
	var we *wiki.Error
	if errors.As(err, &we) {
		return "", errString(textos.IssuesDWikiImagenNoPuedes.T(ctx))
	}
	if err != nil {
		return "", err
	}
	if changed {
		record("moderation.wiki_image.hide", "wiki-image", id.String(), map[string]any{"motivo": rep.Reason})
	}
	return textos.IssuesDWikiImagenQuedo.T(ctx) + sentStays, nil
}
