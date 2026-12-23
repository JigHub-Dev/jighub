package web

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

// Moderación de la instalación (docs/COMUNIDAD-WEB.md): las apelaciones de toda la instalación, para quien la administra, y el bloqueo
// de una cuenta en todos los proyectos de una organización, para quien la dirige. La lógica vive en internal/community
// (sanctions.go, org_blocks.go); aquí están las pantallas, los permisos y la auditoría.

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /moderacion/apelaciones", s.needUser(s.instanceAppeals))
		g.HandleFunc("POST /moderacion/apelaciones/{id}/resolver", s.needUser(s.instanceAppealResolve))
		g.HandleFunc("GET /orgs/{org}/moderacion", s.acct(s.orgModeration))
		g.HandleFunc("POST /orgs/{org}/moderacion/primera-contribucion", s.acct(s.orgHeldSetting))
		g.HandleFunc("POST /orgs/{org}/moderacion/limite", s.acct(s.orgLimitSet))
		g.HandleFunc("POST /orgs/{org}/moderacion/limite/quitar", s.acct(s.orgLimitLift))
		g.HandleFunc("POST /orgs/{org}/moderacion/topes", s.acct(s.orgOpenCapsSet)) // moderacion_topes_org.go
		g.HandleFunc("POST /orgs/{org}/moderacion/bloqueos", s.acct(s.orgBlockPost))
		g.HandleFunc("POST /orgs/{org}/moderacion/bloqueos/{uid}/quitar", s.acct(s.orgUnblockPost))
	})
}

// ---------- apelaciones de la instalación ----------

// InstanceAppealsVM es la lista de apelaciones de toda la instalación.
type InstanceAppealsVM struct {
	Page
	Appeals []AppealRowVM
	Open    int
}

// appealsLinkLabel es el texto del enlace desde la cola de la instalación.
func appealsLinkLabel(open int) string {
	switch open {
	case 0:
		return "Apelaciones"
	case 1:
		return "Apelaciones: 1 abierta"
	}
	return "Apelaciones: " + strconv.Itoa(open) + " abiertas"
}

// openCount es «1 abierta» o «3 abiertas».
func openCount(n int) string {
	if n == 1 {
		return "1 abierta"
	}
	return strconv.Itoa(n) + " abiertas"
}

func (s *Server) instanceAppeals(w http.ResponseWriter, r *http.Request, u store.User) {
	if !u.IsInstanceAdmin {
		s.fail(w, r, http.StatusForbidden, "Las apelaciones de la instalación son de quien la administra", "Las de un proyecto las resuelve quien lo mantiene, en su cola de moderación.")
		return
	}
	ctx := r.Context()
	vm := InstanceAppealsVM{}
	vm.Page = s.liteUser(w, r, &u, "", "Apelaciones", Crumb{Label: "Moderación", Href: "/moderacion"}, Crumb{Label: "Apelaciones"})
	rows, err := s.q.ListAppealsOfInstance(ctx, 100)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las apelaciones", err.Error())
		return
	}
	for _, a := range rows {
		row := AppealRowVM{ID: a.ID.String(), Handle: a.UserHandle, Name: a.UserName, Body: a.Body, State: a.State, Note: a.ResolutionNote, ResolvedBy: a.ResolvedByHandle, At: a.CreatedAt.Time,
			Level: a.SanctionLevel, LevelLabel: community.StepLabel(a.SanctionLevel), SanctionNote: a.SanctionNote, SanctionBy: a.SanctionByHandle, SanctionAt: a.SanctionAt.Time,
			Project: ui.FullName(a.OrgSlug, a.ProjectSlug), ProjectHref: "/" + a.OrgSlug + "/" + a.ProjectSlug + "/moderacion"}
		if a.State == "abierta" {
			vm.Open++
			p, err := s.q.GetProjectByID(ctx, a.ProjectID)
			if err != nil {
				s.fail(w, r, http.StatusInternalServerError, "No pudimos leer un proyecto", err.Error())
				return
			}
			ids, alone, err := s.com.AppealReviewers(ctx, p, store.Sanction{ID: a.SanctionID, ProjectID: a.ProjectID, CreatedBy: a.SanctionBy})
			if err != nil {
				s.fail(w, r, http.StatusInternalServerError, "No pudimos leer quién revisa una apelación", err.Error())
				return
			}
			for _, id := range ids {
				row.CanResolve = row.CanResolve || id == u.ID
			}
			row.Alone = alone
			row.OwnSanction = a.SanctionBy != nil && *a.SanctionBy == u.ID
		}
		vm.Appeals = append(vm.Appeals, row)
	}
	s.render(w, r, http.StatusOK, instanceAppealsPage(vm))
}

func (s *Server) instanceAppealResolve(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	if !u.IsInstanceAdmin {
		s.fail(w, r, http.StatusForbidden, "Las apelaciones de la instalación son de quien la administra", "")
		return
	}
	if !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	ap, aerr := s.q.GetAppeal(ctx, id)
	if err != nil || aerr != nil {
		s.notFound(w, r)
		return
	}
	accept := r.PostFormValue("decision") == "aceptar"
	got, _, err := s.com.ResolveAppeal(ctx, id, u, accept, r.PostFormValue("nota"))
	if err == nil {
		var org *uuid.UUID
		if p, perr := s.q.GetProjectByID(ctx, ap.ProjectID); perr == nil {
			org = &p.OrgID
		}
		s.audit.Log(ctx, audit.Event{OrgID: org, Action: "moderation.appeal.resolve", ResourceKind: "appeal", ResourceID: id.String(), Detail: map[string]any{"estado": got.State, "ambito": "instalacion"}, IP: clientIP(r)}.By(authz.ActorOf(u)))
	}
	msg := "Apelación rechazada: la sanción sigue."
	if accept {
		msg = "Apelación aceptada: se levantó la sanción y se devolvió la reputación."
	}
	s.finish(w, r, "/moderacion/apelaciones", comErr(err), msg)
}

// ---------- bloqueo por organización ----------

// OrgBlockRow es una cuenta bloqueada en una organización.
type OrgBlockRow struct {
	ID, Handle, Name, Kind, Reason, By string
	At                                 time.Time
}

// OrgModerationVM es la pestaña de moderación de una organización.
type OrgModerationVM struct {
	OrgVM
	Blocks         []OrgBlockRow
	Limit          *LimitRow // el vigente de la organización
	LimitHistory   []LimitRow
	LimitKinds     []community.LimitKind
	LimitDurations []community.LimitDuration
	DefaultNewDays int
	HoldOn         bool               // retener primeras contribuciones en todos sus proyectos (primeras.go)
	Caps           community.OpenCaps // topes de abiertos de toda la organización (moderacion_topes_org.go)
}

// orgModerator dice si quien pide dirige la organización: el permiso de ajustes de la organización, solo para personas. Si no, responde 403.
func (s *Server) orgModerator(w http.ResponseWriter, r *http.Request, c accounts.Caller, org store.Organization) bool {
	if s.authz.Can(r.Context(), c.Actor, authz.OrgSettings, authz.OrgRes(org.ID)) {
		return true
	}
	s.fail(w, r, http.StatusForbidden, "La moderación de la organización es de quien la dirige", "Solo lo hacen personas con rol de dueño; un agente no modera. En un proyecto, quien lo mantiene modera su cola.")
	return false
}

func (s *Server) orgModeration(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, role, ok := s.loadOrg(w, r, c)
	if !ok || !s.orgModerator(w, r, c, org) {
		return
	}
	blocks, err := s.com.OrgBlocks(r.Context(), org.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los bloqueos", err.Error())
		return
	}
	vm := OrgModerationVM{OrgVM: s.orgBase(w, r, u, c, org, role, "moderacion", "Moderación")}
	for _, b := range blocks {
		vm.Blocks = append(vm.Blocks, OrgBlockRow{ID: b.UserID.String(), Handle: b.Handle, Name: b.Name, Kind: b.Kind, Reason: b.Reason, By: b.By, At: b.At})
	}
	hist, err := s.com.OrgLimitHistory(r.Context(), org.ID, 8)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los límites", err.Error())
		return
	}
	if vm.HoldOn, err = s.conv.OrgHoldEnabled(r.Context(), org.ID); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la moderación", err.Error())
		return
	}
	if vm.Caps, err = s.com.OrgOpenCapsOf(r.Context(), org.ID); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los topes", err.Error())
		return
	}
	vm.LimitKinds, vm.LimitDurations, vm.DefaultNewDays = community.LimitKinds, community.LimitDurations, community.DefaultNewDays
	for _, l := range hist {
		row := limitRow(l)
		if l.Active(time.Now()) && vm.Limit == nil {
			vm.Limit = &row
			continue
		}
		vm.LimitHistory = append(vm.LimitHistory, row)
	}
	s.render(w, r, http.StatusOK, orgModerationPage(vm))
}

func (s *Server) orgLimitSet(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, _, ok := s.loadOrg(w, r, c)
	if !ok || !s.orgModerator(w, r, c, org) || !s.formOrFail(w, r) {
		return
	}
	ctx := r.Context()
	days, _ := strconv.Atoi(formVal(r, "dias"))
	l, err := s.com.SetOrgLimit(ctx, org.ID, u, formVal(r, "tipo"), formVal(r, "plazo"), days, formVal(r, "motivo"))
	if err == nil {
		s.audit.Log(ctx, audit.Event{OrgID: &org.ID, Action: "moderation.org.limit.set", ResourceKind: "organization", ResourceID: org.ID.String(),
			Detail: map[string]any{"tipo": l.Kind, "hasta": l.ExpiresAt.UTC().Format(time.RFC3339), "dias_cuenta_nueva": l.NewDays, "motivo": l.Reason}, IP: clientIP(r)}.By(authz.ActorOf(u)))
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/moderacion", comErr(err), "Límite puesto en todos los proyectos de "+org.Name+": "+community.LimitKindLabel(l.Kind)+" hasta "+community.UntilText(l.ExpiresAt)+".")
}

func (s *Server) orgLimitLift(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, _, ok := s.loadOrg(w, r, c)
	if !ok || !s.orgModerator(w, r, c, org) || !s.formOrFail(w, r) {
		return
	}
	ctx := r.Context()
	had, err := s.com.LiftOrgLimit(ctx, org.ID, u)
	if err == nil && !had {
		err = errString("no hay un límite vigente")
	}
	if err == nil {
		s.audit.Log(ctx, audit.Event{OrgID: &org.ID, Action: "moderation.org.limit.lift", ResourceKind: "organization", ResourceID: org.ID.String(), IP: clientIP(r)}.By(authz.ActorOf(u)))
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/moderacion", comErr(err), "Límite de la organización quitado.")
}

func (s *Server) orgBlockPost(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, _, ok := s.loadOrg(w, r, c)
	if !ok || !s.orgModerator(w, r, c, org) || !s.formOrFail(w, r) {
		return
	}
	ctx := r.Context()
	to := "/orgs/" + org.Slug + "/moderacion"
	target, err := s.userByHandle(ctx, strings.TrimPrefix(formVal(r, "cuenta"), "@"))
	if err != nil {
		s.finish(w, r, to, errString("No existe una cuenta con ese nombre."), "")
		return
	}
	reason := formVal(r, "motivo")
	err = s.com.BlockInOrg(ctx, u, org, target, reason)
	if err == nil {
		s.evOrgBlock(ctx, org, target)
		s.audit.Log(ctx, audit.Event{OrgID: &org.ID, Action: "moderation.org.block", ResourceKind: "user", ResourceID: target.ID.String(), Detail: map[string]any{"motivo": clipStr(reason, 200)}, IP: clientIP(r)}.By(authz.ActorOf(u)))
	}
	s.finish(w, r, to, comErr(err), "Bloqueaste a @"+target.Handle+" y a todo lo que responde por ella en los proyectos de "+org.Name+". Lee tu motivo cuando lo intente.")
}

func (s *Server) orgUnblockPost(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, _, ok := s.loadOrg(w, r, c)
	if !ok || !s.orgModerator(w, r, c, org) || !s.formOrFail(w, r) {
		return
	}
	uid, err := uuid.Parse(r.PathValue("uid"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	err = s.com.UnblockInOrg(r.Context(), u, org.ID, uid)
	if err == nil {
		s.audit.Log(r.Context(), audit.Event{OrgID: &org.ID, Action: "moderation.org.unblock", ResourceKind: "user", ResourceID: uid.String(), IP: clientIP(r)}.By(authz.ActorOf(u)))
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/moderacion", comErr(err), "Desbloqueada en los proyectos de "+org.Name+".")
}

// orgTeamMemberVeto y orgMemberVeto son lo que se ofrece donde la web no quita a quien puso el directorio: sacarla de la
// organización y vetarla.
func (s *Server) orgTeamMemberVeto(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, _, t, ok := s.loadTeam(w, r, c)
	if !ok {
		return
	}
	s.vetoMember(w, r, u, c, org, "/orgs/"+org.Slug+"/equipos/"+t.Slug)
}

func (s *Server) orgMemberVeto(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, _, ok := s.loadOrg(w, r, c)
	if !ok {
		return
	}
	s.vetoMember(w, r, u, c, org, "/orgs/"+org.Slug+"/miembros")
}

// vetoMember veta a {uid} y vuelve a to.
func (s *Server) vetoMember(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, org store.Organization, to string) {
	if !s.formOrFail(w, r) {
		return
	}
	ctx := r.Context()
	uid, err := uuid.Parse(r.PathValue("uid"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	target, err := s.q.GetUser(ctx, uid)
	if err != nil {
		s.notFound(w, r)
		return
	}
	reason := formVal(r, "motivo")
	err = s.accounts.VetoMember(ctx, c, org, uid, reason)
	if err == nil {
		s.evOrgBlock(ctx, org, target)
		s.audit.Log(ctx, audit.Event{OrgID: &org.ID, Action: "moderation.org.block", ResourceKind: "user", ResourceID: target.ID.String(), Detail: map[string]any{"motivo": clipStr(reason, 200)}, IP: clientIP(r)}.By(authz.ActorOf(u)))
	}
	s.finish(w, r, to, err, "Vetaste a @"+target.Handle+": salió de "+org.Name+" y no vuelve hasta que quites el veto en Moderación.")
}

// evOrgBlock deja en «Para mirar» de la persona responsable el motivo del bloqueo, una vez por bloqueo (bloquear otra vez reemplaza
// el motivo y la fecha, y avisa de nuevo). Lleva a la organización si tiene algo público que ver.
func (s *Server) evOrgBlock(ctx context.Context, org store.Organization, target store.User) {
	if s.vivo.hub == nil {
		return
	}
	b, blocked, err := s.com.OrgBlockOf(ctx, org.ID, target)
	if err != nil || !blocked {
		return
	}
	href := "/para-mirar"
	if fresh, err := s.q.GetOrg(ctx, org.ID); err == nil && !fresh.Private {
		href = "/" + org.Slug
	}
	if _, err := s.vivo.hub.Publish(ctx, notify.Event{Kind: notify.KindOrgBlock, Targets: []uuid.UUID{b.UserID}, Subject: "bloqueo " + org.Slug,
		Title: "Te bloquearon en los proyectos de " + org.Slug, Body: "Motivo: " + b.Reason, Href: href,
		Key: "bloqueo-org:" + org.ID.String() + ":" + b.UserID.String() + ":" + strconv.FormatInt(b.At.UnixNano(), 10)}); err != nil {
		slog.Warn("comunidad: no se pudo avisar el bloqueo de la organización", "org", org.Slug, "error", err)
	}
}
