package web

// El anuncio de un proyecto (community/anuncio_de_proyecto.go): se escribe en Ajustes → Presentación y sale arriba de las
// páginas del proyecto a quien puede leerlo. Se cierra por navegador igual que el de una organización (aviso_org.go): misma
// ruta y misma cookie, que solo guarda el identificador.

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	vbase.AuditLabels[audit.ProjectAnnouncementSet] = textos.ComunidadPortalAuditAnuncioPuesto.En(idioma.ES)
	vbase.AuditLabels[audit.ProjectAnnouncementRemoved] = textos.ComunidadPortalAuditAnuncioQuitado.En(idioma.ES)
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		p.HandleFunc("POST /{org}/{proj}/ajustes/presentacion/aviso", s.project(s.projectNoticeSave))
		p.HandleFunc("POST /{org}/{proj}/ajustes/presentacion/aviso/quitar", s.project(s.projectNoticeRemove))
	})
}

func (s *Server) projectNoticeForm(ctx context.Context, ref vbase.ProjectRef) vbase.ProjectNoticeVM {
	n, ok, err := s.com.ProjectNotice(ctx, ref.Project.ID)
	if err != nil {
		slog.WarnContext(ctx, "no se pudo leer el anuncio del proyecto", "error", err)
	}
	if !ok {
		return vbase.ProjectNoticeVM{}
	}
	return vbase.ProjectNoticeVM{Text: n.Text, Until: n.Ends}
}

// withProjectNotice deja en el contexto el anuncio del proyecto. Solo lo llama project(), después de comprobar que quien
// mira puede verlo.
func (s *Server) withProjectNotice(r *http.Request, ref vbase.ProjectRef) *http.Request {
	if r.Method != http.MethodGet {
		return r
	}
	ctx := r.Context()
	n, ok, err := s.com.ProjectNotice(ctx, ref.Project.ID)
	if err != nil {
		slog.WarnContext(ctx, "no se pudo leer el anuncio del proyecto", "error", err)
	}
	if !ok {
		return r
	}
	if c, err := r.Cookie(orgNoticeCookie + n.ID.String()); err == nil && c.Value != "" {
		return r
	}
	return r.WithContext(ui.WithProjectAnnouncement(ctx, ui.Announcement{ID: n.ID.String(), Text: ref.Project.Name + ": " + n.Text, Action: orgNoticeDismissPath, Report: vbase.ReportHref(ref.Base())}))
}

// projectNoticeGate es quien puede cambiar el anuncio; si no puede, ya respondió.
func (s *Server) projectNoticeGate(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) (authz.Actor, bool) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return c.Actor, false
	}
	if !s.authz.Can(r.Context(), c.Actor, authz.ProjectSettings, authz.ProjectRes(ref.Project)) {
		s.fail(w, r, http.StatusForbidden, textos.ComunidadPortalAnuncioSoloMantenedor.T(r.Context()), textos.ComunidadPortalAnuncioPideRol.T(r.Context()))
		return c.Actor, false
	}
	return c.Actor, true
}

func (s *Server) projectNoticeSave(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	actor, ok := s.projectNoticeGate(w, r, ref, u)
	if !ok {
		return
	}
	to := ref.Base() + "/ajustes/presentacion"
	days := 0
	if v := formVal(r, "dias"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			n = -1 // lo rechaza SetProjectNotice, con su motivo
		}
		days = n
	}
	n, err := s.com.SetProjectNotice(r.Context(), ref.Project.ID, r.PostFormValue("texto"), days)
	if err != nil {
		s.finish(w, r, to, comErr(err), "")
		return
	}
	s.audit.Log(context.WithoutCancel(r.Context()), audit.Event{OrgID: &ref.Org.ID, Action: audit.ProjectAnnouncementSet, ResourceKind: "project", ResourceID: ref.Project.ID.String(),
		IP: clientIP(r), Detail: map[string]any{"anuncio": n.Text, "hasta": n.Ends.UTC().Format(time.RFC3339)}}.By(actor))
	s.finish(w, r, to, nil, textos.ComunidadPortalAnuncioPublicado.T(r.Context()))
}

func (s *Server) projectNoticeRemove(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	actor, ok := s.projectNoticeGate(w, r, ref, u)
	if !ok {
		return
	}
	to := ref.Base() + "/ajustes/presentacion"
	removed, err := s.com.ClearProjectNotice(r.Context(), ref.Project.ID)
	if err != nil {
		s.finish(w, r, to, comErr(err), "")
		return
	}
	if removed {
		s.audit.Log(context.WithoutCancel(r.Context()), audit.Event{OrgID: &ref.Org.ID, Action: audit.ProjectAnnouncementRemoved, ResourceKind: "project", ResourceID: ref.Project.ID.String(),
			IP: clientIP(r)}.By(actor))
	}
	s.finish(w, r, to, nil, textos.ComunidadPortalAnuncioQuitado.T(r.Context()))
}
