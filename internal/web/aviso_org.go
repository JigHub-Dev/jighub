package web

// El aviso de una organización para sus miembros: lo escribe un dueño en la presentación de la organización y sale arriba de
// sus páginas. Cada navegador puede cerrarlo; la cookie guarda solo el identificador del aviso.

import (
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
)

const (
	orgNoticeDismissPath = "/aviso-organizacion/cerrar"
	orgNoticeCookie      = "jighub_aviso_org_" // + el identificador del aviso
)

func init() {
	vbase.AuditLabels[audit.OrgAnnouncementSet] = "Publicó el aviso de la organización"   // idioma: no (AuditLabels es de otra zona; traducción en textos)
	vbase.AuditLabels[audit.OrgAnnouncementRemoved] = "Quitó el aviso de la organización" // idioma: no (AuditLabels es de otra zona; traducción en textos)
	reserved["aviso-organizacion"] = true
	rlsNone["aviso-organizacion"] = true // cerrar el aviso no lee ni escribe en la base
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("POST "+orgNoticeDismissPath, s.dismissOrgNotice)
		g.HandleFunc("POST /orgs/{org}/presentacion/aviso", s.acct(s.orgNoticeSave))
		g.HandleFunc("POST /orgs/{org}/presentacion/aviso/quitar", s.acct(s.orgNoticeRemove))
	})
}

// orgSlugOfPath es la organización de la página que se pinta; vacío si no es de ninguna.
func orgSlugOfPath(path string) string {
	first, rest, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	if first == "orgs" {
		slug, _, _ := strings.Cut(rest, "/")
		return slug
	}
	if reserved[first] {
		return ""
	}
	return first
}

// withOrgNotice deja en el contexto el aviso de la organización de la página, solo para sus miembros que la pueden ver.
func (s *Server) withOrgNotice(r *http.Request) *http.Request {
	slug := orgSlugOfPath(r.URL.Path)
	if slug == "" {
		return r
	}
	u, logged := s.currentUser(r)
	if !logged {
		return r
	}
	ctx := r.Context()
	a, err := s.q.GetOrgAnnouncementForMember(ctx, store.GetOrgAnnouncementForMemberParams{UserID: u.ID, Slug: slug})
	if err != nil {
		return r // no hay aviso o no es miembro
	}
	if c, err := r.Cookie(orgNoticeCookie + a.ID.String()); err == nil && c.Value != "" {
		return r
	}
	org, err := s.q.GetOrgBySlug(ctx, slug)
	if err != nil {
		slog.ErrorContext(ctx, "aviso de la organización", "error", err) // idioma: no
		return r
	}
	actor := authz.ActorOf(u)
	if !s.authz.Can(ctx, actor, authz.OrgRead, authz.OrgRes(org.ID)) || s.orgWalled(ctx, org, actor) {
		return r
	}
	return r.WithContext(ui.WithOrgAnnouncement(ctx, ui.Announcement{ID: a.ID.String(), Text: a.Name + ": " + a.Body, Action: orgNoticeDismissPath, Report: vbase.ReportHref("/" + slug)}))
}

// dismissOrgNotice cierra el aviso para este navegador.
func (s *Server) dismissOrgNotice(w http.ResponseWriter, r *http.Request) {
	if !s.formOrFail(w, r) {
		return
	}
	// Solo un identificador bien formado llega a la cookie. Dura lo más que puede durar un aviso.
	if id, err := uuid.Parse(r.PostFormValue("id")); err == nil {
		http.SetCookie(w, &http.Cookie{Name: orgNoticeCookie + id.String(), Value: "1", Path: "/", MaxAge: accounts.MaxOrgAnnouncementDays * int(24*time.Hour/time.Second),
			HttpOnly: true, Secure: s.cfg.Secure(), SameSite: http.SameSiteLaxMode})
	}
	if r.Header.Get("HX-Request") != "" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK) // sin cuerpo: htmx quita la franja
		return
	}
	http.Redirect(w, r, s.refererPath(r, "/"), http.StatusSeeOther)
}

// orgNoticeForm arma la sección; nil para quien no es dueño.
func (s *Server) orgNoticeForm(r *http.Request, org store.Organization) *vbase.OrgNoticeVM {
	u, logged := s.currentUser(r)
	if !logged {
		return nil
	}
	ctx := r.Context()
	actor := authz.ActorOf(u)
	if !s.authz.Can(ctx, actor, authz.OrgSettings, authz.OrgRes(org.ID)) || s.orgWalled(ctx, org, actor) {
		return nil
	}
	vm := &vbase.OrgNoticeVM{Action: "/orgs/" + org.Slug + "/presentacion/aviso"}
	if row, err := s.q.GetOrgAnnouncement(ctx, org.ID); err == nil {
		vm.Text, vm.Until = row.Body, row.EndsAt.Time
	}
	return vm
}

func (s *Server) orgNoticeSave(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	org, _, ok := s.loadOrg(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	days := 0
	if v := formVal(r, "dias"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			n = -1 // lo rechaza SetOrgNotice, con su motivo
		}
		days = n
	}
	_, err := s.accounts.SetOrgNotice(r.Context(), c, org, r.PostFormValue("texto"), days)
	s.finish(w, r, "/orgs/"+org.Slug+"/presentacion", err, textos.EnjambreAgentesAvisoOrgPublicado.T(r.Context()))
}

func (s *Server) orgNoticeRemove(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	org, _, ok := s.loadOrg(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/presentacion", s.accounts.ClearOrgNotice(r.Context(), c, org), textos.EnjambreAgentesAvisoOrgQuitado.T(r.Context()))
}
