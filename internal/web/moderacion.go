package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/accounts"
	"jighub/internal/antes"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vadmin"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	vbase.AuditText("moderation.comment.hide", textos.OrgDAuditCommentHide)
	vbase.AuditText("moderation.comment.show", textos.OrgDAuditCommentShow)
	vbase.AuditText("moderation.comment.images", textos.OrgDAuditCommentImages)
	vbase.AuditText("moderation.comment.delete", textos.OrgDAuditCommentDelete)
	vbase.AuditText("moderation.discussion.hide", textos.OrgDAuditDiscHide)
	vbase.AuditText("moderation.discussion.show", textos.OrgDAuditDiscShow)
	vbase.AuditText("moderation.thread.lock", textos.OrgDAuditThreadLock)
	vbase.AuditText("moderation.thread.unlock", textos.OrgDAuditThreadUnlock)
	vbase.AuditText("moderation.takedown.appeal", textos.OrgDAuditAppeal)
	vbase.AuditText("moderation.takedown.keep", textos.OrgDAuditAppealKeep)
	vbase.AuditText("moderation.takedown.restore", textos.OrgDAuditAppealRestore)
	vbase.AuditText("discussion.answer", textos.OrgDAuditDiscAnswer)
	vbase.AuditText("discussion.pin", textos.OrgDAuditDiscPin)
	vbase.AuditText("discussion.unpin", textos.OrgDAuditDiscUnpin)
	vbase.AuditText("moderation.thread.close", textos.OrgDAuditThreadClose)
	vbase.AuditText("moderation.thread.reopen", textos.OrgDAuditThreadReopen)
	vbase.AuditText("moderation.unblock", textos.OrgDAuditUnblock)
}

func (s *Server) registerModeracion(g, p *http.ServeMux) {
	g.HandleFunc("GET /u/{handle}/reportar", s.needUser(s.reportUserForm))
	g.HandleFunc("POST /u/{handle}/reportar", s.needUser(s.reportUserPost))
	g.HandleFunc("GET /moderacion", s.needUser(s.instanceModeration))
	g.HandleFunc("POST /moderacion/{id}/resolver", s.needUser(s.instanceResolve))
	p.HandleFunc("GET /{org}/{proj}/reportar", s.project(s.reportProjectForm))
	p.HandleFunc("POST /{org}/{proj}/reportar", s.project(s.reportProjectPost))
	p.HandleFunc("GET /{org}/{proj}/comentarios/{id}/reportar", s.project(s.reportCommentForm))
	p.HandleFunc("POST /{org}/{proj}/comentarios/{id}/reportar", s.project(s.reportCommentPost))
	p.HandleFunc("GET /{org}/{proj}/moderacion", s.project(s.projectModeration))
	p.HandleFunc("POST /{org}/{proj}/moderacion/{id}/resolver", s.project(s.projectResolve))
	p.HandleFunc("POST /{org}/{proj}/moderacion/bloqueos", s.project(s.projectBlockPost))
	p.HandleFunc("POST /{org}/{proj}/moderacion/bloqueos/{uid}/quitar", s.project(s.projectUnblockPost))
	s.registerModeracionAvanzada(p)
	s.registerRetiradas(g)
}

// ---------- reportar ----------

func (s *Server) reportForm(w http.ResponseWriter, r *http.Request, pg vbase.Page, what, action, back, notice string) {
	vm := vadmin.ReportFormVM{Page: pg, What: what, Action: action, Reasons: community.ReportReasons, Back: back, Reason: "spam", Notice: notice}
	s.render(w, r, http.StatusOK, vadmin.ReportPage(vm))
}

func (s *Server) reportDone(w http.ResponseWriter, r *http.Request, back string, err error) {
	s.finish(w, r, back, comErr(err), textos.OrgDReportThanks.T(r.Context()))
}

func (s *Server) readReport(w http.ResponseWriter, r *http.Request) (reason, detail string, ok bool) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		return "", "", false
	}
	return r.PostFormValue("motivo"), formText(r, "detalle"), true
}

// formText lee un campo de varias líneas. El navegador manda CR LF y para su maxlength cada salto cuenta uno: se deja en LF
// antes de contar, para no rechazar ni cortar un texto que el campo dejó escribir.
func formText(r *http.Request, k string) string {
	return strings.ReplaceAll(r.PostFormValue(k), "\r\n", "\n")
}

func (s *Server) reportUserForm(w http.ResponseWriter, r *http.Request, u store.User) {
	who, err := s.userByHandle(r.Context(), r.PathValue("handle"))
	if err != nil || !s.canSeeProfile(r.Context(), &u, who) {
		s.notFound(w, r)
		return
	}
	ctx := r.Context()
	report := textos.OrgDReport.T(ctx)
	pg := s.liteUser(w, r, &u, "", report, vbase.Crumb{Label: who.Handle, Href: "/u/" + who.Handle}, vbase.Crumb{Label: report})
	s.reportForm(w, r, pg, textos.OrgDTheAccount.T(ctx, who.Handle), "/u/"+who.Handle+"/reportar", "/u/"+who.Handle, textos.OrgDToInstance.T(ctx))
}

func (s *Server) reportUserPost(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	who, err := s.userByHandle(ctx, r.PathValue("handle"))
	if err != nil || !s.canSeeProfile(ctx, &u, who) {
		s.notFound(w, r)
		return
	}
	reason, detail, ok := s.readReport(w, r)
	if !ok {
		s.fail(w, r, http.StatusBadRequest, textos.OrgDBadForm.T(r.Context()), textos.OrgDReloadRetry.T(r.Context()))
		return
	}
	_, err = s.com.Report(ctx, community.ReportInput{Reporter: u, Kind: "user", TargetID: who.ID.String(), Label: "@" + who.Handle, Href: "/u/" + who.Handle, TargetUser: &who.ID, Reason: reason, Detail: detail})
	s.reportDone(w, r, "/u/"+who.Handle, err)
}

func (s *Server) reportProjectForm(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	ctx := r.Context()
	report := textos.OrgDReport.T(ctx)
	pg := s.lite(w, r, ref, u, "comunidad", report, vbase.Crumb{Label: textos.OrgDCommunity.T(ctx), Href: ref.Base() + "/comunidad"}, vbase.Crumb{Label: report})
	s.reportForm(w, r, pg, textos.OrgDTheProject.T(ctx, ref.Project.Name), ref.Base()+"/reportar", ref.Base()+"/comunidad", textos.OrgDToInstance.T(ctx))
}

func (s *Server) reportProjectPost(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	reason, detail, ok := s.readReport(w, r)
	if !ok {
		s.fail(w, r, http.StatusBadRequest, textos.OrgDBadForm.T(r.Context()), textos.OrgDReloadRetry.T(r.Context()))
		return
	}
	_, err := s.com.Report(r.Context(), community.ReportInput{Reporter: *u, Kind: "project", TargetID: ref.Project.ID.String(), Label: ui.FullName(ref.Org.Slug, ref.Project.Slug), Href: ref.Base(), TargetUser: ref.Project.CreatedBy, Reason: reason, Detail: detail})
	s.reportDone(w, r, ref.Base()+"/comunidad", err)
}

// commentTarget lee un comentario del proyecto y dice dónde está y quién lo escribió.
func (s *Server) commentTarget(r *http.Request, ref vbase.ProjectRef) (c store.ConvComment, href, label string, ok bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		return c, "", "", false
	}
	c, err = s.conv.Comment(r.Context(), id)
	if err != nil || c.ProjectID != ref.Project.ID || subjectOff(ref, c.SubjectKind) {
		return c, "", "", false
	}
	if k, found := s.conv.KindOf(c.SubjectKind); found {
		href = ref.Base() + k.Path(c.SubjectKey) + "#c-" + c.ID.String()
		es := textos.EntregaAES() // la etiqueta se guarda con el reporte
		label = textos.OrgDCommentOn.T(es, k.Ref(c.SubjectKey))
		if c.Role == "description" {
			label = textos.OrgDDescriptionOf.T(es, k.Ref(c.SubjectKey))
		}
		if c.SubjectKind == conv.WikiKind {
			label = k.Ref(c.SubjectKey)
		}
	}
	return c, href, label, true
}

// commentWhat es la etiqueta de commentTarget en el idioma de quien reporta.
func (s *Server) commentWhat(ctx context.Context, c store.ConvComment, label string) string {
	k, found := s.conv.KindOf(c.SubjectKind)
	switch {
	case !found || c.SubjectKind == conv.WikiKind:
		return label
	case c.Role == "description":
		return textos.OrgDDescriptionOf.T(ctx, k.Ref(c.SubjectKey))
	}
	return textos.OrgDCommentOn.T(ctx, k.Ref(c.SubjectKey))
}

func (s *Server) reportCommentForm(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	c, href, label, ok := s.commentTarget(r, ref)
	if !ok {
		s.notFound(w, r)
		return
	}
	report := textos.OrgDReport.T(r.Context())
	pg := s.lite(w, r, ref, u, "comunidad", report, vbase.Crumb{Label: report})
	s.reportForm(w, r, pg, s.commentWhat(r.Context(), c, label), ref.Base()+"/comentarios/"+r.PathValue("id")+"/reportar", href, s.reportGoesTo(r.Context(), ref, s.commentAuthor(r.Context(), c)))
}

func (s *Server) reportCommentPost(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	c, href, label, ok := s.commentTarget(r, ref)
	if !ok {
		s.notFound(w, r)
		return
	}
	reason, detail, ok := s.readReport(w, r)
	if !ok {
		s.fail(w, r, http.StatusBadRequest, textos.OrgDBadForm.T(r.Context()), textos.OrgDReloadRetry.T(r.Context()))
		return
	}
	author := s.commentAuthor(r.Context(), c)
	// Quien escribió el texto reporta lo que otra persona hizo con él: el reporte no va contra su propia cuenta.
	mine, err := s.reportOwnHref(r.Context(), ref, c, u.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.OrgDReportNotSaved.T(r.Context()), textos.OrgDOurFaultRetry.T(r.Context()))
		return
	}
	if mine != "" {
		author = nil
	}
	_, err = s.com.Report(r.Context(), community.ReportInput{Reporter: *u, Kind: "comment", TargetID: c.ID.String(), Label: label, Href: href, TargetUser: author, Project: &ref.Project.ID, Reason: reason, Detail: detail})
	s.reportDone(w, r, href, err)
}

// commentAuthor es la cuenta de quien escribió un comentario; nil si no consta.
func (s *Server) commentAuthor(ctx context.Context, c store.ConvComment) *uuid.UUID {
	if c.AuthorID == nil && c.AuthorKind == "agent" { // un agente comenta por su nombre de jig: se busca su cuenta
		if a, err := antes.User(ctx, s.q, c.AuthorName); err == nil {
			return &a.ID
		}
	}
	return c.AuthorID
}

// reportGoesTo dice a quién llega el reporte de algo de target en este proyecto.
func (s *Server) reportGoesTo(ctx context.Context, ref vbase.ProjectRef, target *uuid.UUID) string {
	if up, err := s.com.Escalates(ctx, ref.Project.ID, target); err == nil && up {
		return textos.OrgDToInstance.T(ctx)
	}
	return textos.OrgDToMaintainers.T(ctx)
}

// ---------- colas ----------

func resolveOptions(ctx context.Context, kind string, instance bool) []vbase.ResolveOpt {
	var o []vbase.ResolveOpt
	if kind == "discussion" || kind == "comment" || kind == "wiki-image" || kind == "help-offer" {
		o = append(o, vbase.ResolveOpt{Key: community.ResHidden, Label: textos.OrgDResHide.T(ctx)})
	}
	if instance {
		o = append(o, vbase.ResolveOpt{Key: community.ResWarned, Label: textos.OrgDResWarn.T(ctx)}, vbase.ResolveOpt{Key: community.ResBlock, Label: textos.OrgDResSanction.T(ctx)})
	} else {
		o = append(o, vbase.ResolveOpt{Key: community.ResWarned, Label: textos.OrgDResNotice.T(ctx)}, vbase.ResolveOpt{Key: community.ResLimit, Label: textos.OrgDResLimit.T(ctx)}, vbase.ResolveOpt{Key: community.ResBlock, Label: textos.OrgDResBlock.T(ctx)})
	}
	return append(o, vbase.ResolveOpt{Key: community.ResNone, Label: textos.OrgDResDismiss.T(ctx)})
}

func (s *Server) reportRows(ctx context.Context, rows []moderationRow, instance bool) (open, closed []vbase.ReportRow) {
	for _, r := range rows {
		rr := vbase.ReportRow{
			ID: r.ID.String(), Reason: community.ReasonLabelIn(ctx, r.Reason), ReasonKey: r.Reason, Kind: r.TargetKind, Label: reportLabel(ctx, r.TargetKind, r.TargetLabel), Href: r.TargetHref,
			Detail: r.Detail, Reporter: r.Reporter, Target: r.Target, Project: r.Project, State: r.State, Resolution: r.Resolution, Note: r.Note, At: r.At,
			Open: r.State == "abierto", Options: resolveOptions(ctx, r.TargetKind, instance),
		}
		if rr.Open {
			open = append(open, rr)
		} else {
			closed = append(closed, rr)
		}
	}
	return
}

// reportLabel pone en el idioma de quien modera la etiqueta de un comentario reportado, que se guarda en español (commentTarget).
func reportLabel(ctx context.Context, kind, label string) string {
	if kind != "comment" {
		return label
	}
	es := textos.EntregaAES()
	if on, ok := strings.CutPrefix(label, textos.OrgDCommentOn.T(es, "")); ok {
		return textos.OrgDCommentOn.T(ctx, on)
	}
	if of, ok := strings.CutPrefix(label, textos.OrgDDescriptionOf.T(es, "")); ok {
		return textos.OrgDDescriptionOf.T(ctx, of)
	}
	return label
}

// moderationRow unifica las filas de las dos consultas de cola.
type moderationRow struct {
	ID                                                         uuid.UUID
	Reason, TargetKind, TargetLabel, TargetHref                string
	Detail, Reporter, Target, Project, State, Resolution, Note string
	At                                                         time.Time
}

func (s *Server) projectModeration(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	if !s.canModerate(ctx, u, ref) {
		s.fail(w, r, http.StatusForbidden, textos.OrgDModIsMaint.T(ctx), textos.OrgDAskMaint.T(ctx))
		return
	}
	vm := vbase.ModerationVM{Scope: "proyecto", Ref: &ref, Action: ref.Base() + "/moderacion", CanBlock: true}
	vm.Page = s.lite(w, r, ref, u, "comunidad", textos.OrgDModeration.T(ctx), vbase.Crumb{Label: textos.OrgDCommunity.T(ctx), Href: ref.Base() + "/comunidad"}, vbase.Crumb{Label: textos.OrgDModeration.T(ctx)})
	rows, err := s.q.ListReportsOfProject(ctx, store.ListReportsOfProjectParams{ProjectID: &ref.Project.ID, OnlyOpen: false, Limit: 100})
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.OrgDQueueNoRead.T(ctx), err.Error())
		return
	}
	mrows := make([]moderationRow, 0, len(rows))
	for _, x := range rows {
		if x.TargetUserID != nil && *x.TargetUserID == u.ID { // quien pasó a moderar después no ve los reportes contra sí
			continue
		}
		mrows = append(mrows, moderationRow{ID: x.ID, Reason: x.Reason, TargetKind: x.TargetKind, TargetLabel: x.TargetLabel, TargetHref: x.TargetHref, Detail: x.Detail,
			Reporter: x.ReporterHandle, Target: x.TargetHandle, State: x.State, Resolution: x.Resolution, Note: x.ResolutionNote, At: x.CreatedAt.Time})
	}
	vm.Open, vm.Closed = s.reportRows(ctx, mrows, false)
	vm.Appeals, vm.AppealsUnread = s.appealRows(ctx, *u, &ref.Project.ID)
	if vm.Adv, err = s.loadAdv(ctx, ref, u); err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.OrgDModNoRead.T(ctx), err.Error())
		return
	}
	blocks, err := s.q.ListProjectBlocks(ctx, ref.Project.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.ErroresHBloqueos.T(ctx), err.Error())
		return
	}
	for _, b := range blocks {
		row := vbase.BlockRow{ID: b.ID.String(), Handle: b.Handle, Name: b.DisplayName, Kind: b.Kind, Reason: b.Reason, At: b.CreatedAt.Time}
		if b.ExpiresAt.Valid {
			t := b.ExpiresAt.Time
			row.Until = &t
		}
		vm.Blocks = append(vm.Blocks, row)
	}
	s.render(w, r, http.StatusOK, vadmin.ModerationPage(vm))
}

func (s *Server) canModerate(ctx context.Context, u *store.User, ref vbase.ProjectRef) bool {
	return u != nil && u.Kind != "agent" && s.can(ctx, u, authz.ProjectSettings, ref)
}

func (s *Server) instanceModeration(w http.ResponseWriter, r *http.Request, u store.User) {
	if !u.IsInstanceAdmin {
		s.fail(w, r, http.StatusForbidden, textos.OrgDInstQueue.T(r.Context()), textos.OrgDInstQueueWho.T(r.Context()))
		return
	}
	ctx := r.Context()
	vm := vbase.ModerationVM{Scope: "instalacion", Action: "/moderacion"}
	vm.Page = s.liteUser(w, r, &u, "", textos.OrgDModeration.T(ctx), vbase.Crumb{Label: textos.OrgDModeration.T(ctx)})
	var since pgtype.Timestamptz
	if vm.Recent = r.URL.Query().Get("desde") == "24h"; vm.Recent {
		since = pgtype.Timestamptz{Time: time.Now().Add(-24 * time.Hour), Valid: true}
	}
	rows, err := s.q.ListReportsOfInstance(ctx, store.ListReportsOfInstanceParams{OnlyOpen: false, Limit: 100, Since: since})
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.OrgDQueueNoRead.T(ctx), err.Error())
		return
	}
	mrows := make([]moderationRow, len(rows))
	for i, x := range rows {
		project := ""
		if x.ProjectSlug != "" {
			project = ui.FullName(x.OrgSlug, x.ProjectSlug)
		}
		mrows[i] = moderationRow{ID: x.ID, Reason: x.Reason, TargetKind: x.TargetKind, TargetLabel: x.TargetLabel, TargetHref: x.TargetHref, Detail: x.Detail,
			Reporter: x.ReporterHandle, Target: x.TargetHandle, Project: project, State: x.State, Resolution: x.Resolution, Note: x.ResolutionNote, At: x.CreatedAt.Time}
		if x.TargetHandle == u.Handle { // quien administra es la denunciada: no se le dice quién la denunció
			mrows[i].Reporter = ""
		}
	}
	vm.Open, vm.Closed = s.reportRows(ctx, mrows, true)
	vm.Appeals, vm.AppealsUnread = s.appealRows(ctx, u, nil)
	vm.Suspend = r.URL.Query().Get("suspender")
	vm.OcultarProyecto, vm.VaciarPerfil = r.URL.Query().Get("ocultar"), r.URL.Query().Get("vaciar")
	vm.VaciarDisenoOrg = r.URL.Query().Get("vaciarorg")
	vm.VaciarPaginaOrg = r.URL.Query().Get("vaciarpagina")
	vm.RetirarTextos = r.URL.Query().Get("textos")
	vm.RetirarLista = r.URL.Query().Get("lista")
	if vm.Acciones, err = s.accounts.ModerationActions(ctx, accounts.Caller{Actor: authz.ActorOf(u), IP: clientIP(r)}); err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.OrgDActionsNo.T(ctx), err.Error())
		return
	}
	if vm.Suspensions, err = s.suspensionRows(ctx); err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.OrgDSuspensionNo.T(ctx), err.Error())
		return
	}
	if n, err := s.q.CountOpenAppealsOfInstance(ctx); err == nil {
		vm.OpenAppeals = int(n)
	}
	s.render(w, r, http.StatusOK, vadmin.ModerationPage(vm))
}

// ---------- resolver ----------

func (s *Server) projectResolve(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	to := ref.Base() + "/moderacion"
	if !s.canModerate(ctx, u, ref) {
		s.fail(w, r, http.StatusForbidden, textos.OrgDModIsMaint.T(ctx), "")
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	rep, rerr := s.q.GetReport(ctx, id)
	if err != nil || rerr != nil || rep.ProjectID == nil || *rep.ProjectID != ref.Project.ID || rep.Escalated {
		s.notFound(w, r)
		return
	}
	s.resolve(w, r, rep, *u, &ref, to)
}

func (s *Server) instanceResolve(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	if !u.IsInstanceAdmin {
		s.fail(w, r, http.StatusForbidden, textos.OrgDInstQueue.T(ctx), "")
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	rep, rerr := s.q.GetReport(ctx, id)
	if err != nil || rerr != nil {
		s.notFound(w, r)
		return
	}
	s.resolve(w, r, rep, u, nil, "/moderacion")
}

// resolve ejecuta la resolución elegida: oculta el contenido si hace falta y cierra el reporte con sus consecuencias.
func (s *Server) resolve(w http.ResponseWriter, r *http.Request, rep store.Report, by store.User, ref *vbase.ProjectRef, to string) {
	ctx := r.Context()
	if rep.TargetUserID != nil && *rep.TargetUserID == by.ID { // nadie decide un reporte contra sí, en ninguna de las dos colas
		s.notFound(w, r)
		return
	}
	if !s.formOrFail(w, r) {
		return
	}
	resolution, note := r.PostFormValue("resolucion"), formVal(r, "nota")
	var org *uuid.UUID
	if ref != nil {
		org = &ref.Org.ID
	} else if rep.ProjectID != nil { // resuelve la instalación: la línea es también de la organización del proyecto
		p, err := s.q.ProjectByID(ctx, *rep.ProjectID)
		if err != nil {
			s.finish(w, r, to, err, "")
			return
		}
		org = &p.OrgID
	}
	// Cada ocultamiento se anota en cuanto se hace: el reporte puede seguir abierto después de haber ocultado algo.
	record := s.hideRecorder(r, org, by, &rep.ID)
	left := "" // lo que sigue a la vista después de ocultar
	if resolution == community.ResHidden {
		var err error
		if left, err = s.hideContent(ctx, rep, by, record); err != nil {
			s.finish(w, r, to, comErr(err), "")
			return
		}
	}
	// A nivel de instalación un reporte de proyecto no bloquea a nadie: solo sanciona.
	if _, err := s.com.Resolve(ctx, rep.ID, by, resolution, note, r.PostFormValue("plazo")); err != nil {
		s.finish(w, r, to, comErr(err), "")
		return
	}
	s.audit.Log(ctx, audit.Event{OrgID: org, Action: "moderation.resolve", ResourceKind: rep.TargetKind, ResourceID: rep.TargetID, Detail: map[string]any{"report": rep.ID.String(), "resolution": resolution}, IP: clientIP(r)}.By(authz.ActorOf(by)))
	s.finish(w, r, to, nil, textos.OrgDReportClosed.T(ctx)+left)
}

// hideContent oculta lo reportado donde se lea o falla, y con un fallo el reporte sigue abierto. left dice a quien modera
// qué sigue a la vista. No se borra nada: quien modera lo ve y puede restaurarlo. record recibe lo que cambió, sin su texto.
func (s *Server) hideContent(ctx context.Context, rep store.Report, by store.User, record hideRecord) (left string, err error) {
	reason := "fuera-de-tema"
	if rep.Reason == "spam" || rep.Reason == "abuso" {
		reason = rep.Reason
	}
	switch rep.TargetKind {
	case "wiki-image":
		return s.hideReportedImage(ctx, rep, by, record)
	case "help-offer":
		return s.hideReportedHelpOffer(ctx, rep, by, record)
	case "discussion":
		if rep.ProjectID == nil {
			return "", errString(textos.OrgDDiscNoProject.T(ctx))
		}
		n, err := strconv.Atoi(rep.TargetID[strings.LastIndexByte(rep.TargetID, ':')+1:])
		if err != nil {
			return "", errString(textos.OrgDDiscNotFound.T(ctx))
		}
		d, err := s.q.GetDiscussion(ctx, store.GetDiscussionParams{ProjectID: *rep.ProjectID, Number: int32(n)})
		if err != nil {
			return "", errString(textos.OrgDDiscGone.T(ctx))
		}
		issue, titleStays, err := s.hideDiscussion(ctx, d, by, reason, record)
		if err != nil {
			return "", err
		}
		if issue == "" {
			return textos.OrgDSentStays.T(ctx), nil
		}
		if titleStays != "" {
			return "", errString(textos.OrgDDiscTitleStays.T(ctx, issue, titleStays))
		}
		return textos.OrgDAlsoHidIssue.T(ctx, issue) + textos.OrgDSentStays.T(ctx), nil
	case "comment":
		id, err := uuid.Parse(rep.TargetID)
		if err != nil {
			return "", errString(textos.OrgDCommentNotFound.T(ctx))
		}
		// La reputación ya la mueve la resolución del reporte.
		c, changed, err := s.conv.HideComment(ctx, id, conv.User(by.ID, by.Handle), reason)
		if errors.Is(err, conv.ErrNotFound) {
			return "", errString(textos.OrgDTextGone.T(ctx))
		}
		if err != nil {
			return "", err
		}
		if changed {
			record("moderation.comment.hide", "comment", c.ID.String(), map[string]any{"motivo": reason, "sujeto": c.SubjectKind + ":" + c.SubjectKey})
		}
		if c.Role != "description" {
			return textos.OrgDSentStays.T(ctx), nil
		}
		// La descripción de una discusión pudo copiarse al issue nacido de ella.
		if c.SubjectKind == "discussion" {
			n, err := strconv.ParseInt(c.SubjectKey, 10, 32)
			if err != nil {
				return "", err
			}
			d, err := s.q.GetDiscussion(ctx, store.GetDiscussionParams{ProjectID: c.ProjectID, Number: int32(n)})
			if err != nil {
				return "", err
			}
			if d.ConvertedIssue != nil {
				if err := s.hideIssueCopy(ctx, d, by, reason, record); err != nil {
					return "", err
				}
				return textos.OrgDDescAndIssue.T(ctx, strconv.Itoa(int(*d.ConvertedIssue))) + textos.OrgDSentStays.T(ctx), nil
			}
		}
		if c.SubjectKind == "issue" { // la de un issue convertido pudo copiarse a su discusión
			n, err := s.hideDiscussionCopy(ctx, c, by, reason, record)
			if err != nil {
				return "", err
			}
			if n != 0 {
				return textos.OrgDDescAndDisc.T(ctx, strconv.Itoa(int(n))) + textos.OrgDSentStays.T(ctx), nil
			}
		}
		if c.SubjectKind == "land" {
			return textos.OrgDDescLand.T(ctx) + textos.OrgDSentStays.T(ctx), nil
		}
		if c.SubjectKind == conv.WikiKind {
			return textos.OrgDWikiHidden.T(ctx) + textos.OrgDSentStays.T(ctx), nil
		}
		return textos.OrgDDescHidden.T(ctx) + textos.OrgDSentStays.T(ctx), nil
	}
	return "", errString(textos.OrgDOnlyHideThese.T(ctx))
}

// hideDiscussion oculta una discusión y la copia de su texto, la descripción del issue en que se convirtió. Es el único
// camino para ocultarla: el botón de la discusión y la resolución de un reporte. record anota lo que de verdad se ocultó.
// issue es «#N» si se había convertido, también cuando falla lo que viene después de ocultarla; titleStays, si no está
// vacío, dice dónde sigue a la vista el título copiado, que no se puede ocultar.
func (s *Server) hideDiscussion(ctx context.Context, d store.Discussion, by store.User, reason string, record hideRecord) (issue, titleStays string, err error) {
	wasHidden := d.Hidden // d se relee abajo, ya oculta
	// Primero quién la oculta: solo se anota mientras sigue a la vista.
	if err := s.q.SetDiscussionHiddenBy(ctx, store.SetDiscussionHiddenByParams{ProjectID: d.ProjectID, Number: d.Number, HiddenBy: &by.ID}); err != nil {
		return "", "", err
	}
	if err := s.q.HideDiscussion(ctx, store.HideDiscussionParams{ProjectID: d.ProjectID, Number: d.Number}); err != nil {
		return "", "", err
	}
	if !wasHidden {
		record("moderation.discussion.hide", "discussion", d.ProjectID.String()+":"+strconv.Itoa(int(d.Number)), map[string]any{"motivo": reason})
	}
	// Se vuelve a leer: una conversión en curso tenía la fila bloqueada y pudo confirmarse mientras se esperaba.
	if d, err = s.q.GetDiscussion(ctx, store.GetDiscussionParams{ProjectID: d.ProjectID, Number: d.Number}); err != nil {
		return "", "", err
	}
	if d.ConvertedIssue == nil {
		return "", "", nil
	}
	issue = "#" + strconv.Itoa(int(*d.ConvertedIssue))
	if err := s.hideIssueCopy(ctx, d, by, reason, record); err != nil {
		return issue, "", err
	}
	stays, moved, err := s.copiedTitleStays(ctx, d)
	if err != nil || !stays {
		return issue, "", err
	}
	if moved { // no se nombra el proyecto de destino: quien modera aquí puede no leerlo
		return issue, textos.OrgDIssueMovedTitle.T(ctx), nil
	}
	return issue, textos.OrgDIssueSameTitle.T(ctx), nil
}

// sentStays es lo que ningún ocultamiento alcanza.
const sentStays = " Los correos y webhooks que ya salieron no se pueden retirar." // idioma: no

// hideRecord anota en la auditoría un ocultamiento.
type hideRecord func(action, kind, id string, detail map[string]any)

// hideRecorder anota lo que by oculta en org; report, si se oculta al resolver un reporte.
func (s *Server) hideRecorder(r *http.Request, org *uuid.UUID, by store.User, report *uuid.UUID) hideRecord {
	return func(action, kind, id string, detail map[string]any) {
		if report != nil {
			detail["report"] = report.String()
		}
		s.audit.Log(r.Context(), audit.Event{OrgID: org, Action: action, ResourceKind: kind, ResourceID: id, Detail: detail, IP: clientIP(r)}.By(authz.ActorOf(by)))
	}
}

// copiedTitleStays dice si el título de la discusión sigue en el issue en que se convirtió. Si se trasladó, el original queda
// con un título neutro: se sigue el traslado por su número hasta donde está ahora (moved) y se mira allí también.
func (s *Server) copiedTitleStays(ctx context.Context, d store.Discussion) (stays, moved bool, err error) {
	title, err := s.q.IssueTitle(ctx, store.IssueTitleParams{ProjectID: d.ProjectID, Number: *d.ConvertedIssue})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false, false, err
	}
	if community.SameTitle(title, d.Title) {
		return true, false, nil
	}
	to, found, err := s.issues.MovedTo(ctx, d.ProjectID, int(*d.ConvertedIssue))
	if err != nil || !found {
		return false, false, err
	}
	title, err = s.q.IssueTitle(ctx, store.IssueTitleParams{ProjectID: to.ToProjectID, Number: int32(to.ToNumber)})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false, true, err
	}
	return community.SameTitle(title, d.Title), true, nil
}

// auditDiscussionState anota lo que quien modera hizo con una discusión, si cambió algo. d es como estaba antes. Nunca su
// título ni su texto.
func (s *Server) auditDiscussionState(r *http.Request, ref vbase.ProjectRef, u store.User, d store.Discussion, act string) {
	own := d.AuthorID != nil && *d.AuthorID == u.ID
	action := ""
	switch {
	case act == "mostrar" && d.Hidden:
		action = "moderation.discussion.show"
	case act == "bloquear" && !d.Locked:
		action = "moderation.thread.lock"
	case act == "desbloquear" && d.Locked:
		action = "moderation.thread.unlock"
	case act == "cerrar" && !own && d.State != "cerrada": // quien no la abrió solo llega aquí moderando
		action = "moderation.thread.close"
	case act == "reabrir" && !own && d.State == "cerrada":
		action = "moderation.thread.reopen"
	default:
		return
	}
	s.audit.Log(r.Context(), audit.Event{OrgID: &ref.Org.ID, Action: action, ResourceKind: "discussion", ResourceID: discussionReportID(ref, d.Number), IP: clientIP(r)}.By(authz.ActorOf(u)))
}

// hideIssueCopy oculta la descripción del issue en que se convirtió una discusión, que lleva copiado su texto.
func (s *Server) hideIssueCopy(ctx context.Context, d store.Discussion, by store.User, reason string, record hideRecord) error {
	sub := conv.Subject{Project: conv.Project{ID: d.ProjectID}, Kind: "issue", Key: strconv.Itoa(int(*d.ConvertedIssue))}
	id, err := s.conv.EnsureDescriptionID(ctx, sub)
	if err != nil {
		return err
	}
	_, changed, err := s.conv.HideComment(ctx, id, conv.User(by.ID, by.Handle), reason)
	if err == nil && changed {
		record("moderation.comment.hide", "comment", id.String(), map[string]any{"motivo": reason, "sujeto": sub.Kind + ":" + sub.Key})
	}
	return err
}

// ---------- bloqueos de proyecto ----------

func (s *Server) projectBlockPost(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	to := ref.Base() + "/moderacion"
	if !s.modOnly(w, r, ref, u) || !s.formOrFail(w, r) {
		return
	}
	target, err := s.userByHandle(ctx, strings.TrimPrefix(formVal(r, "cuenta"), "@"))
	if err != nil {
		s.finish(w, r, to, errString(textos.OrgDNoSuchAccount.T(ctx)), "")
		return
	}
	level := formVal(r, "nivel")
	if level == "" {
		level = community.StepBlock
	}
	sn, err := s.com.Sanction(ctx, community.SanctionInput{ProjectID: ref.Project.ID, By: *u, Target: target, Level: level, Duration: formVal(r, "plazo"), Note: vbase.FirstNonEmpty(strings.TrimSpace(formText(r, "nota")), formVal(r, "motivo"))})
	if err != nil {
		s.finish(w, r, to, comErr(err), "")
		return
	}
	s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: "moderation.sanction", ResourceKind: "user", ResourceID: target.ID.String(), Detail: map[string]any{"nivel": sn.Level, "sancion": sn.ID.String()}, IP: clientIP(r)}.By(authz.ActorOf(*u)))
	s.finish(w, r, to, nil, textos.OrgDSanctionApplied.T(ctx, stepName(ctx, sn.Level), target.Handle))
}

// stepName es community.StepLabel en minúsculas y en el idioma de ctx.
func stepName(ctx context.Context, level string) string {
	switch level {
	case community.StepWarn:
		return textos.OrgDStepWarn.T(ctx)
	case community.StepLimit:
		return textos.OrgDStepLimit.T(ctx)
	case community.StepBlock:
		return textos.OrgDStepBlock.T(ctx)
	}
	return level
}

func (s *Server) projectUnblockPost(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	if !s.modOnly(w, r, ref, u) || !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("uid"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	changed, err := s.com.UnblockInProject(ctx, *u, ref.Project.ID, id, formVal(r, "nota"))
	if changed {
		s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: "moderation.unblock", ResourceKind: "user", ResourceID: id.String(), IP: clientIP(r)}.By(authz.ActorOf(*u)))
	}
	msg := textos.OrgDUnblocked.T(ctx)
	if !changed {
		msg = textos.OrgDNothingToUnblock.T(ctx)
	}
	s.finish(w, r, ref.Base()+"/moderacion", err, msg)
}
