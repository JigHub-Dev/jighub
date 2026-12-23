package web

// Las pantallas de los reportes de seguridad privados (internal/secreports, docs/diseno/REPORTES-DE-SEGURIDAD.md). Quién ve y
// quién cambia cada uno lo decide el servicio. Los avisos van directos a la bandeja de cada persona, sin pasar por el registro
// de eventos: ni webhooks, ni actividad, ni API de eventos, y sin título ni texto del reporte.

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/secreports"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		const base = "/{org}/{proj}/reportes-de-seguridad"
		p.HandleFunc("GET "+base, s.project(s.secReportList))
		p.HandleFunc("GET "+base+"/nuevo", s.project(s.secReportNew))
		p.HandleFunc("POST "+base, s.project(s.writer(authz.ProjectComment, s.secReportCreate)))
		p.HandleFunc("GET "+base+"/{id}", s.project(s.secReportShow))
		p.HandleFunc("POST "+base+"/{id}/mensaje", s.project(s.writer(authz.ProjectComment, s.secReportReply)))
		p.HandleFunc("POST "+base+"/{id}/estado", s.project(s.writer(authz.ProjectSettings, s.secReportState)))
		p.HandleFunc("POST "+base+"/{id}/publicar", s.project(s.writer(authz.ProjectSettings, s.secReportPublish)))
		p.HandleFunc("POST "+base+"/{id}/retirar", s.project(s.writer(authz.ProjectSettings, s.secReportWithdraw)))
		p.HandleFunc("POST "+base+"/{id}/borrar", s.project(s.writer(authz.ProjectSettings, s.secReportDelete)))
	})
	auditLabels[audit.SecurityReportState] = "Cambió el estado de un reporte de seguridad"
	auditLabels[audit.SecurityReportDeleted] = "Borró un reporte de seguridad"
}

// secTxValue es el valor del campo del cambio que arregla el fallo.
func secTxValue(tx int64) string {
	if tx <= 0 {
		return ""
	}
	return "@" + strconv.FormatInt(tx, 10)
}

func (s *Server) secReports() *secreports.Service {
	r := secreports.New(s.pool)
	r.Purged = s.conv.Purged // un reporte borrado no vuelve al restaurar (purgados.go)
	return r
}

func secReportsBase(ref ProjectRef) string { return ref.Base() + "/reportes-de-seguridad" }

func (s *Server) secWho(ctx context.Context, ref ProjectRef, u *store.User) secreports.Who {
	if u == nil {
		return secreports.Who{}
	}
	return secreports.Who{ID: u.ID, Name: u.Handle, Maintainer: s.can(ctx, u, authz.ProjectSettings, ref)}
}

// secState es cómo se enseña cada estado.
func secState(state string) (kind, icon, text string) {
	switch state {
	case secreports.Accepted:
		return "aviso", "triangle-alert", "Aceptado"
	case secreports.Dismissed:
		return "neutro", "x", "Descartado"
	case secreports.Published:
		return "ok", "check", "Publicado"
	}
	return "peligro", "triangle-alert", "Sin revisar"
}

type secListVM struct {
	Page
	Base       string
	Rows       []secreports.Report
	Maintainer bool
	CanReport  bool
}

type secNewVM struct {
	Page
	Base  string
	Error string
	In    secreports.Input
}

type secShowVM struct {
	Page
	Base       string
	Report     secreports.Report
	Messages   []secreports.Message
	Maintainer bool
}

// TxHref es el cambio que arregla el fallo, o vacío.
func (vm secShowVM) TxHref() string {
	if vm.Report.Advisory.FixedTx == 0 {
		return ""
	}
	return vm.Proj.Base() + "/cambio/" + strconv.FormatInt(vm.Report.Advisory.FixedTx, 10)
}

func (s *Server) secReportPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User, title string, crumbs ...Crumb) Page {
	w.Header().Set("Cache-Control", "no-store") // lleva fallos sin arreglar: que no quede guardado
	all := append([]Crumb{{Label: "Reportes de seguridad", Href: secReportsBase(ref)}}, crumbs...)
	return s.lite(w, r, ref, u, "reportes-de-seguridad", title, all...)
}

func (s *Server) secReportFail(w http.ResponseWriter, r *http.Request, err error) {
	var invalid secreports.Invalid
	var limit secreports.Limit
	switch {
	case errors.Is(err, secreports.ErrNotFound):
		s.notFound(w, r)
	case errors.Is(err, secreports.ErrState):
		s.fail(w, r, http.StatusConflict, "No se puede", err.Error())
	case errors.As(err, &invalid):
		s.fail(w, r, http.StatusUnprocessableEntity, "No se puede", invalid.Error())
	case errors.As(err, &limit):
		s.fail(w, r, limitStatus(w, r, err, http.StatusTooManyRequests), "No se puede", limit.Error())
	default:
		s.logErr(r, err)
		s.fail(w, r, http.StatusServiceUnavailable, "No se puede", "Falló la base de datos. Vuelve a intentarlo en unos segundos.")
	}
}

func (s *Server) secReportList(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	who := s.secWho(r.Context(), ref, u)
	rows, err := s.secReports().List(r.Context(), ref.Project.ID, who)
	if err != nil {
		s.secReportFail(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, secListView(secListVM{
		Page: s.secReportPage(w, r, ref, u, "Reportes de seguridad"), Base: secReportsBase(ref),
		Rows: rows, Maintainer: who.Maintainer, CanReport: u == nil || u.Kind != "agent",
	}))
}

func (s *Server) secReportForm(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User, status int, in secreports.Input, problem string) {
	s.render(w, r, status, secNewView(secNewVM{
		Page: s.secReportPage(w, r, ref, u, "Reportar un fallo", Crumb{Label: "Reportar un fallo"}), Base: secReportsBase(ref), In: in, Error: problem,
	}))
}

func (s *Server) secReportNew(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	if u.Kind == "agent" {
		s.fail(w, r, http.StatusForbidden, "Los agentes no reportan fallos", "Pide a la persona que responde por ti que envíe el reporte.")
		return
	}
	s.secReportForm(w, r, ref, u, http.StatusOK, secreports.Input{}, "")
}

func (s *Server) secReportCreate(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	if u.Kind == "agent" {
		s.fail(w, r, http.StatusForbidden, "Los agentes no reportan fallos", "Pide a la persona que responde por ti que envíe el reporte.")
		return
	}
	in := secreports.Input{Title: formVal(r, "titulo"), Body: formVal(r, "texto"), Affected: formVal(r, "afectadas"), Credit: formVal(r, "nombrar") != ""}
	id, err := s.secReports().Create(r.Context(), ref.Project.ID, s.secWho(r.Context(), ref, &u), in)
	var invalid secreports.Invalid
	var limit secreports.Limit
	switch {
	case errors.As(err, &invalid):
		s.secReportForm(w, r, ref, &u, http.StatusUnprocessableEntity, in, invalid.Error())
		return
	case errors.As(err, &limit):
		s.secReportForm(w, r, ref, &u, limitStatus(w, r, err, http.StatusTooManyRequests), in, limit.Error())
		return
	case err != nil:
		s.secReportFail(w, r, err)
		return
	}
	s.secNotify(r, ref, id, u.ID, s.secMaintainers(r, ref), secreports.NoticeNew)
	s.avisoSet(w, "ok", "Reporte enviado. Solo lo ven tú y quien mantiene el proyecto.")
	http.Redirect(w, r, secReportsBase(ref)+"/"+id.String(), http.StatusSeeOther)
}

// secID lee el reporte de la dirección; ok false: ya respondió.
func (s *Server) secID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return id, false
	}
	return id, true
}

func (s *Server) secReportShow(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	id, ok := s.secID(w, r)
	if !ok {
		return
	}
	who := s.secWho(r.Context(), ref, u)
	report, msgs, err := s.secReports().Get(r.Context(), ref.Project.ID, id, who)
	if errors.Is(err, secreports.ErrNotFound) && u == nil {
		s.toLogin(w, r) // quien lo envió llega desde un correo sin sesión; quien no, verá «no existe» al entrar
		return
	}
	if err != nil {
		s.secReportFail(w, r, err)
		return
	}
	title := report.Advisory.Title
	if report.Private {
		title = report.Title
	}
	s.render(w, r, http.StatusOK, secShowView(secShowVM{
		Page: s.secReportPage(w, r, ref, u, title, Crumb{Label: title}), Base: secReportsBase(ref),
		Report: report, Messages: msgs, Maintainer: who.Maintainer,
	}))
}

func (s *Server) secBack(w http.ResponseWriter, r *http.Request, ref ProjectRef, id uuid.UUID, msg string) {
	s.avisoSet(w, "ok", msg)
	http.Redirect(w, r, secReportsBase(ref)+"/"+id.String(), http.StatusSeeOther)
}

func (s *Server) secReportReply(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	id, ok := s.secID(w, r)
	if !ok {
		return
	}
	who := s.secWho(r.Context(), ref, &u)
	report, err := s.secReports().Reply(r.Context(), ref.Project.ID, id, who, r.PostFormValue("texto"))
	if err != nil {
		s.secReportFail(w, r, err)
		return
	}
	if report.ReporterID == u.ID {
		s.secNotify(r, ref, id, u.ID, s.secMaintainers(r, ref), secreports.NoticeMessage)
	} else {
		s.secNotify(r, ref, id, u.ID, secreports.Reporter(report), secreports.NoticeReply)
	}
	s.secBack(w, r, ref, id, "Mensaje enviado.")
}

func (s *Server) secReportState(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	id, ok := s.secID(w, r)
	if !ok {
		return
	}
	report, err := s.secReports().SetState(r.Context(), ref.Project.ID, id, s.secWho(r.Context(), ref, &u), formVal(r, "estado"), r.PostFormValue("motivo"))
	if err != nil {
		s.secReportFail(w, r, err)
		return
	}
	s.secAudit(r, ref, u, audit.SecurityReportState, id, report.State)
	s.secNotify(r, ref, id, u.ID, secreports.Reporter(report), secreports.NoticeState)
	spam := report.State == secreports.Dismissed && r.PostFormValue("spam") != "" && u.Kind != "agent" && report.ReporterID != u.ID
	if spam || report.State == secreports.Open { // reabrirlo quita la marca
		if err := s.com.SetSecurityReportSpam(r.Context(), report.ReporterID, ref.Project.ID, id, spam, &u.ID); err != nil {
			slog.Error("no se pudo anotar el spam de un reporte de seguridad", "reporte", id, "error", err)
		}
	}
	s.secBack(w, r, ref, id, "Estado cambiado.")
}

func (s *Server) secReportPublish(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	id, ok := s.secID(w, r)
	if !ok {
		return
	}
	a := secreports.Advisory{Title: formVal(r, "titulo"), Body: formVal(r, "texto"), Affected: formVal(r, "afectadas")}
	if v := strings.TrimPrefix(formVal(r, "arreglo"), "@"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n <= 0 {
			n = -1 // el servicio lo rechaza con su texto
		}
		a.FixedTx = n
	}
	report, err := s.secReports().Publish(r.Context(), ref.Project.ID, id, s.secWho(r.Context(), ref, &u), a, formVal(r, "nombrar") != "")
	if err != nil {
		s.secReportFail(w, r, err)
		return
	}
	s.secAudit(r, ref, u, audit.SecurityReportState, id, report.State)
	s.secNotify(r, ref, id, u.ID, secreports.Reporter(report), secreports.NoticePublish)
	s.secBack(w, r, ref, id, "Aviso publicado.")
}

func (s *Server) secReportWithdraw(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	id, ok := s.secID(w, r)
	if !ok {
		return
	}
	report, err := s.secReports().Withdraw(r.Context(), ref.Project.ID, id, s.secWho(r.Context(), ref, &u))
	if err != nil {
		s.secReportFail(w, r, err)
		return
	}
	s.secAudit(r, ref, u, audit.SecurityReportState, id, report.State)
	s.secBack(w, r, ref, id, "Aviso retirado.")
}

func (s *Server) secReportDelete(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	id, ok := s.secID(w, r)
	if !ok {
		return
	}
	if formVal(r, "confirmar") == "" {
		s.fail(w, r, http.StatusUnprocessableEntity, "No se borró", "Marca la casilla que confirma el borrado.")
		return
	}
	if err := s.secReports().Delete(r.Context(), ref.Project.ID, id, s.secWho(r.Context(), ref, &u)); err != nil {
		s.secReportFail(w, r, err)
		return
	}
	s.secAudit(r, ref, u, audit.SecurityReportDeleted, id, "")
	s.avisoSet(w, "ok", "Reporte borrado.")
	http.Redirect(w, r, secReportsBase(ref), http.StatusSeeOther)
}

// secAudit anota quién hizo qué, sin nada de lo escrito: la auditoría la lee más gente que el reporte.
func (s *Server) secAudit(r *http.Request, ref ProjectRef, u store.User, action string, id uuid.UUID, state string) {
	detail := map[string]any{"proyecto": ref.Project.Slug}
	if state != "" {
		detail["estado"] = state
	}
	s.audit.Log(r.Context(), audit.Event{OrgID: &ref.Org.ID, Action: action, ResourceKind: "security_report", ResourceID: id.String(),
		IP: clientIP(r), Detail: detail}.By(authz.ActorOf(u)))
}

func (s *Server) secMaintainers(r *http.Request, ref ProjectRef) []uuid.UUID {
	ids, err := secreports.Maintainers(r.Context(), s.q, s.authz, ref.Project)
	if err != nil {
		s.logErr(r, err)
	}
	return ids
}

// secNotify deja el aviso en la bandeja de cada destinatario salvo quien lo causó. Un fallo no deshace lo ya guardado.
func (s *Server) secNotify(r *http.Request, ref ProjectRef, id, except uuid.UUID, targets []uuid.UUID, what string) {
	full := ui.FullName(ref.Org.Slug, ref.Project.Slug)
	if err := secreports.Notify(r.Context(), s.q, ref.Project, full, id, except, targets, what); err != nil {
		s.logErr(r, err)
	}
}
