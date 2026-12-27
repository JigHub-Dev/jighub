package web

import (
	"context"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vadmin"
	"jighub/internal/web/vistas/vbase"
)

// Sanciones, apelaciones y avisos de moderación (COMUNIDAD §6.10 y §8). Lo de aplicar y apelar vive en internal/community/sanctions.go;
// aquí están las pantallas, los permisos y las notificaciones.

func (s *Server) registerSanciones(p *http.ServeMux) {
	p.HandleFunc("GET /{org}/{proj}/sancion", s.project(s.sanctionPage))
	p.HandleFunc("POST /{org}/{proj}/sancion/{id}/apelar", s.project(s.appealPost))
	p.HandleFunc("POST /{org}/{proj}/moderacion/conducta", s.project(s.conductSet))
	p.HandleFunc("POST /{org}/{proj}/moderacion/sanciones/{id}/levantar", s.project(s.sanctionLift))
	p.HandleFunc("POST /{org}/{proj}/moderacion/apelaciones/{id}/resolver", s.project(s.appealResolve))
	s.com.SetEvents(community.Events{
		Report: s.evReport,
		ReportClosed: func(ctx context.Context, r store.Report) {
			s.closeModNotice(ctx, r.ProjectID, notify.KindReport, "reporte "+short(r.ID))
		},
		Sanction:       s.evSanction,
		Appeal:         s.evAppeal,
		AppealResolved: s.evAppealResolved,
	})
}

func short(id uuid.UUID) string { return id.String()[:8] }

// ---------- avisos ----------

// publishMod publica un aviso de moderación de un proyecto, con el enlace ya absoluto.
func (s *Server) publishMod(ctx context.Context, projectID uuid.UUID, ev notify.Event, hrefTail string) {
	if s.vivo.hub == nil {
		return
	}
	p, err := s.q.GetProjectByID(ctx, projectID)
	if err != nil {
		return
	}
	org, err := s.q.GetOrg(ctx, p.OrgID)
	if err != nil {
		return
	}
	ev.Project = p
	ev.Href = "/" + org.Slug + "/" + p.Slug + hrefTail
	_, _ = s.vivo.hub.Publish(ctx, ev)
}

func (s *Server) moderatorsOf(ctx context.Context, projectID uuid.UUID, except ...uuid.UUID) []uuid.UUID {
	p, err := s.q.GetProjectByID(ctx, projectID)
	if err != nil {
		return nil
	}
	ids, err := s.q.ListProjectModerators(ctx, store.ListProjectModeratorsParams{OrgID: p.OrgID, Visibility: p.Visibility, ProjectID: p.ID})
	if err != nil {
		return nil
	}
	var out []uuid.UUID
next:
	for _, id := range ids {
		for _, x := range except {
			if id == x {
				continue next
			}
		}
		out = append(out, id)
	}
	return out
}

// evReport avisa a quien modera el proyecto de un reporte nuevo: una vez por reporte, inmediato.
func (s *Server) evReport(ctx context.Context, r store.Report) {
	if r.ProjectID == nil {
		return
	}
	targets := s.moderatorsOf(ctx, *r.ProjectID)
	if r.ReporterID != nil { // quien reporta no se avisa a sí mismo
		targets = without(targets, *r.ReporterID)
	}
	// El título va al asunto del correo: nada de lo reportado, que lo escribió un tercero.
	lc := s.taskLang(ctx, targets)
	title := textos.OrgEAvisoReporte.T(lc, community.ReasonLabelIn(lc, r.Reason))
	s.publishMod(ctx, *r.ProjectID, notify.Event{Kind: notify.KindReport, Targets: targets, Subject: "reporte " + short(r.ID), Title: title, Body: vadmin.ClipStr(r.TargetLabel+"\n"+r.Detail, 300), Key: "reporte:" + r.ID.String()}, "/moderacion#r-"+r.ID.String())
}

func (s *Server) evSanction(ctx context.Context, sn store.Sanction) {
	p, err := s.q.GetProjectByID(ctx, sn.ProjectID)
	if err != nil {
		return
	}
	org, err := s.q.GetOrg(ctx, p.OrgID)
	if err != nil {
		return
	}
	lc := s.taskLang(ctx, []uuid.UUID{sn.UserID})
	s.publishMod(ctx, sn.ProjectID, notify.Event{Kind: notify.KindSanction, Targets: []uuid.UUID{sn.UserID}, Subject: "sanción " + short(sn.ID), // idioma: no (identificador)
		Title: textos.OrgEAvisoSancion.T(lc, ui.FullName(org.Slug, p.Slug), strings.ToLower(community.StepLabelIn(lc, sn.Level))), Body: vadmin.ClipStr(sn.Note, 200), Key: "sancion:" + sn.ID.String()}, "/sancion")
}

func (s *Server) evAppeal(ctx context.Context, a store.Appeal, sn store.Sanction) {
	targets := s.reviewersOf(ctx, sn)
	lc := s.taskLang(ctx, targets)
	who := textos.OrgEUnaPersona.T(lc)
	if u, err := s.q.GetUser(ctx, a.UserID); err == nil {
		who = "@" + u.Handle
	}
	s.publishMod(ctx, a.ProjectID, notify.Event{Kind: notify.KindAppeal, Targets: targets, Subject: "apelación " + short(a.ID), Title: textos.OrgEAvisoApela.T(lc, who, strings.ToLower(community.StepLabelIn(lc, sn.Level))), // idioma: no (el asunto es un identificador)
		Body: vadmin.ClipStr(a.Body, 200), Key: "apelacion:" + a.ID.String()}, "/moderacion#a-"+a.ID.String())
}

func (s *Server) evAppealResolved(ctx context.Context, a store.Appeal, sn store.Sanction) {
	s.closeModNotice(ctx, &a.ProjectID, notify.KindAppeal, "apelación "+short(a.ID)) // idioma: no (identificador)
	lc := s.taskLang(ctx, []uuid.UUID{a.UserID})
	title := textos.OrgEAvisoApelacionRechazada.T(lc)
	if a.State == "aceptada" {
		title = textos.OrgEAvisoApelacionAceptada.T(lc)
	}
	s.publishMod(ctx, a.ProjectID, notify.Event{Kind: notify.KindAppealResult, Targets: []uuid.UUID{a.UserID}, Subject: "apelación " + short(a.ID), Title: title, Body: vadmin.ClipStr(a.ResolutionNote, 200), Key: "apelacion-resuelta:" + a.ID.String()}, "/sancion") // idioma: no (el asunto es un identificador)
}

// reviewersOf son quienes pueden resolver la apelación de una sanción (nunca quien la puso, salvo que no haya nadie más).
func (s *Server) reviewersOf(ctx context.Context, sn store.Sanction) []uuid.UUID {
	p, err := s.q.GetProjectByID(ctx, sn.ProjectID)
	if err != nil {
		return nil
	}
	ids, _, err := s.com.AppealReviewers(ctx, p, sn)
	if err != nil {
		return nil
	}
	return ids
}

func (s *Server) closeModNotice(ctx context.Context, projectID *uuid.UUID, kind notify.Kind, subject string) {
	if s.vivo.hub == nil || projectID == nil {
		return
	}
	if p, err := s.q.GetProjectByID(ctx, *projectID); err == nil {
		s.vivo.hub.Resolve(ctx, p, kind, subject)
	}
}

func without(ids []uuid.UUID, x uuid.UUID) []uuid.UUID {
	out := ids[:0:0]
	for _, id := range ids {
		if id != x {
			out = append(out, id)
		}
	}
	return out
}

// ---------- contador en el menú del proyecto ----------

// withProjectModBadge pone en el contexto cuántos reportes y apelaciones esperan a quien modera este proyecto, para el contador de
// «Comunidad» en su menú. Solo lo calcula para una persona que puede moderar.
func (s *Server) withProjectModBadge(r *http.Request, p store.Project, u *store.User) *http.Request {
	if u == nil || u.Kind == "agent" {
		return r
	}
	ctx := r.Context()
	if !s.can(ctx, u, authz.ProjectSettings, vbase.ProjectRef{Project: p}) {
		return r
	}
	n, err := s.q.CountOpenModerationOfProject(ctx, &p.ID)
	if err != nil || n == 0 {
		return r
	}
	return r.WithContext(context.WithValue(ctx, vbase.CtxProjMod{}, int(n)))
}

// ---------- lo que ve la persona sancionada ----------

func sanctionView(ctx context.Context, r community.SanctionRow, canAppeal bool) vbase.SanctionView {
	v := vbase.SanctionView{ID: r.ID.String(), Level: r.Level, Label: community.StepLabelIn(ctx, r.Level), Note: r.Note, By: r.By, At: r.At, Until: r.Expires, Why: r.LiftReason}
	switch {
	case r.Lifted:
		v.State = "levantada"
	case r.Level == community.StepWarn:
		v.State = "aviso"
	case r.Active:
		v.State = "vigente"
	default:
		v.State = "vencida"
	}
	if r.Appeal != nil {
		v.Appeal = &vbase.AppealView{State: r.Appeal.State, Body: r.Appeal.Body, Note: r.Appeal.Note, ResolvedBy: r.Appeal.ResolvedBy}
	}
	v.CanAppeal = canAppeal && !r.Lifted && r.Appeal == nil
	return v
}

func (s *Server) sanctionPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	ctx := r.Context()
	vm := vadmin.SanctionVM{Ref: ref, Steps: community.Steps, IsAgent: u.Kind == "agent"}
	vm.Page = s.lite(w, r, ref, u, "comunidad", textos.OrgETuSituacion.T(r.Context()), vbase.Crumb{Label: textos.OrgECrumbComunidad.T(r.Context()), Href: ref.Base() + "/comunidad"}, vbase.Crumb{Label: textos.OrgETuSituacion.T(r.Context())})
	var err error
	if vm.Conduct, err = s.com.ConductOf(ctx, ref.Project.ID); err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.OrgESinCodigoConducta.T(r.Context()), err.Error())
		return
	}
	rows, err := s.com.SanctionsOf(ctx, ref.Project.ID, *u)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.OrgESinSanciones.T(r.Context()), err.Error())
		return
	}
	if vm.IsAgent {
		if root, err := s.q.GetUser(ctx, community.Root(*u)); err == nil {
			vm.Root = "@" + root.Handle
		}
	}
	for _, row := range rows {
		vm.Rows = append(vm.Rows, sanctionView(ctx, row, !vm.IsAgent))
	}
	if b, blocked, err := s.com.OrgBlockOf(ctx, ref.Org.ID, *u); err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.OrgESinBloqueoOrg.T(r.Context()), err.Error())
		return
	} else if blocked {
		vm.OrgBlock = &vadmin.OrgBlockView{Org: ref.Org.Name, Reason: b.Reason, By: b.By, At: b.At}
	}
	s.render(w, r, http.StatusOK, vadmin.SanctionPageView(vm))
}

func (s *Server) appealPost(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	ctx := r.Context()
	to := ref.Base() + "/sancion"
	if !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	sn, serr := s.q.GetSanction(ctx, id)
	if serr != nil || sn.ProjectID != ref.Project.ID {
		s.notFound(w, r)
		return
	}
	ap, err := s.com.Appeal(ctx, id, *u, formText(r, "texto"))
	if err == nil {
		s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: "moderation.appeal", ResourceKind: "sanction", ResourceID: id.String(), Detail: map[string]any{"apelacion": ap.ID.String()}, IP: clientIP(r)}.By(authz.ActorOf(*u)))
	}
	s.finish(w, r, to, comErr(err), textos.OrgEApelacionEnviada.T(r.Context()))
}

// ---------- lo que hace quien modera ----------

func (s *Server) conductSet(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	to := ref.Base() + "/moderacion"
	if !s.modOnly(w, r, ref, u) || !s.formOrFail(w, r) {
		return
	}
	c, err := s.com.SetConduct(ctx, ref.Project, *u, r.PostForm["paso"], r.PostFormValue("nota"))
	if err == nil {
		s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: "moderation.conduct.set", ResourceKind: "project", ResourceID: ref.Project.ID.String(), Detail: map[string]any{"pasos": c.Steps}, IP: clientIP(r)}.By(authz.ActorOf(*u)))
	}
	s.finish(w, r, to, comErr(err), textos.OrgEEscalaGuardada.T(r.Context()))
}

func (s *Server) sanctionLift(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	to := ref.Base() + "/moderacion"
	if !s.modOnly(w, r, ref, u) || !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	sn, serr := s.q.GetSanction(ctx, id)
	if err != nil || serr != nil || sn.ProjectID != ref.Project.ID {
		s.notFound(w, r)
		return
	}
	_, err = s.com.LiftSanction(ctx, id, *u, formVal(r, "nota"), false)
	if err == nil {
		s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: "moderation.sanction.lift", ResourceKind: "sanction", ResourceID: id.String(), IP: clientIP(r)}.By(authz.ActorOf(*u)))
	}
	s.finish(w, r, to, comErr(err), textos.OrgESancionLevantada.T(r.Context()))
}

func (s *Server) appealResolve(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	to := ref.Base() + "/moderacion"
	if !s.modOnly(w, r, ref, u) || !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	ap, aerr := s.q.GetAppeal(ctx, id)
	if err != nil || aerr != nil || ap.ProjectID != ref.Project.ID {
		s.notFound(w, r)
		return
	}
	accept := r.PostFormValue("decision") == "aceptar"
	got, _, err := s.com.ResolveAppeal(ctx, id, *u, accept, r.PostFormValue("nota"))
	if err == nil {
		s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: "moderation.appeal.resolve", ResourceKind: "appeal", ResourceID: id.String(), Detail: map[string]any{"estado": got.State}, IP: clientIP(r)}.By(authz.ActorOf(*u)))
	}
	msg := textos.OrgEApelacionRechazada.T(r.Context())
	if accept {
		msg = textos.OrgEApelacionAceptada.T(r.Context())
	}
	s.finish(w, r, to, comErr(err), msg)
}

// ---------- datos para la cola ----------

func (s *Server) loadSanctions(ctx context.Context, ref vbase.ProjectRef, u *store.User, adv *vbase.AdvVM) error {
	var err error
	if adv.Conduct, err = s.com.ConductOf(ctx, ref.Project.ID); err != nil {
		return err
	}
	adv.Steps = community.Steps
	rows, err := s.com.SanctionsOfProject(ctx, ref.Project.ID, 15)
	if err != nil {
		return err
	}
	for _, r := range rows {
		v := vbase.SanctionRowVM{SanctionView: sanctionView(ctx, r, false), Target: r.Target, TargetName: r.TargetName, Active: r.Active}
		if r.Appeal != nil {
			v.AppealState = r.Appeal.State
		}
		adv.Sanctions = append(adv.Sanctions, v)
	}
	aps, err := s.q.ListAppealsOfProject(ctx, store.ListAppealsOfProjectParams{ProjectID: ref.Project.ID, Limit: 30})
	if err != nil {
		return err
	}
	for _, a := range aps {
		row := vbase.AppealRowVM{ID: a.ID.String(), Handle: a.UserHandle, Name: a.UserName, Body: a.Body, State: a.State, Note: a.ResolutionNote, ResolvedBy: a.ResolvedByHandle, At: a.CreatedAt.Time,
			Level: a.SanctionLevel, LevelLabel: community.StepLabelIn(ctx, a.SanctionLevel), SanctionNote: a.SanctionNote, SanctionBy: a.SanctionByHandle, SanctionAt: a.SanctionAt.Time}
		if a.State == "abierta" && u != nil {
			sn := store.Sanction{ID: a.SanctionID, ProjectID: a.ProjectID, CreatedBy: a.SanctionBy}
			ids, alone, err := s.com.AppealReviewers(ctx, ref.Project, sn)
			if err != nil {
				return err
			}
			for _, id := range ids {
				row.CanResolve = row.CanResolve || id == u.ID
			}
			row.Alone = alone
			row.OwnSanction = a.SanctionBy != nil && *a.SanctionBy == u.ID
		}
		adv.Appeals = append(adv.Appeals, row)
		if a.State == "abierta" {
			adv.OpenAppeals++
		}
	}
	return nil
}

// modOnly responde 403 si quien pide no es una persona que modera el proyecto.
func (s *Server) modOnly(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) bool {
	if s.canModerate(r.Context(), u, ref) {
		return true
	}
	s.fail(w, r, http.StatusForbidden, textos.OrgEModeraQuienMantiene.T(r.Context()), textos.OrgESoloMantenedores.T(r.Context()))
	return false
}
