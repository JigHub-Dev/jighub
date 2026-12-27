package web

import (
	"context"
	"errors"
	"html"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"jighub/internal/antes"
	"jighub/internal/api"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/config"
	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// Moderación avanzada de un proyecto (COMUNIDAD §6.8 a §6.10): límites de interacción, interruptor general, ocultar y bloquear
// conversaciones, y sanciones con apelación. Es todo de quien mantiene el proyecto, y nunca de un agente. Diseño y razones:
// docs/COMUNIDAD-WEB.md, sección «Moderación avanzada».

func (s *Server) registerModeracionAvanzada(p *http.ServeMux) {
	s.com.SetAccess(s.comAccess)
	s.api.SetCommunity(api.CommunityTools{Com: s.com, Access: s.comAccess, Pool: s.pool, Jig: s.jd, Cloud: s.cfg.Mode == config.ModeCloud}) // la API pasa por la misma puerta que la web (internal/api/comunidad.go)
	s.registerSanciones(p)
	s.registerPrimeras(p) // primeras.go
	s.registerApartar(p)  // apartar.go
	p.HandleFunc("POST /{org}/{proj}/moderacion/limite", s.project(s.limitSet))
	p.HandleFunc("POST /{org}/{proj}/moderacion/limite/quitar", s.project(s.limitLift))
	p.HandleFunc("POST /{org}/{proj}/moderacion/interruptor", s.project(s.policySet))
	p.HandleFunc("POST /{org}/{proj}/moderacion/en-bloque", s.project(s.moderateBulk)) // moderacion_bloque.go
	p.HandleFunc("POST /{org}/{proj}/moderacion/topes", s.project(s.openCapsSet))      // moderacion_topes.go
	p.HandleFunc("POST /{org}/{proj}/moderacion/fuera", s.project(s.outsideClose))     // moderacion_fuera.go
	// Escribir como moderador: el permiso mínimo es el de ajustes, y el handler exige además que sea una persona.
	p.HandleFunc("POST /{org}/{proj}/comentarios/{id}/ocultar", s.project(s.writer(authz.ProjectSettings, s.commentHide)))
	p.HandleFunc("POST /{org}/{proj}/comentarios/{id}/mostrar", s.project(s.writer(authz.ProjectSettings, s.commentShow)))
	p.HandleFunc("POST /{org}/{proj}/comentarios/{id}/quitar-imagenes", s.project(s.writer(authz.ProjectSettings, s.commentDropImages)))
	p.HandleFunc("POST /{org}/{proj}/conversacion/bloqueo", s.project(s.writer(authz.ProjectSettings, s.convLock)))
}

// comAccess dice qué lugar tiene una cuenta en un proyecto para la capa de comunidad: es del proyecto si tiene un rol en él o en su
// organización, y modera si puede cambiar sus ajustes siendo una persona.
func (s *Server) comAccess(ctx context.Context, u store.User, p store.Project) (member, maintainer bool) {
	act := authz.ActorOf(u)
	res := authz.ProjectRes(p)
	if u.Kind != "agent" && s.authz.Can(ctx, act, authz.ProjectSettings, res) {
		return true, true
	}
	return s.authz.Member(ctx, act, res), false // un agente no es del proyecto más que quien responde por él
}

// gated aplica los límites de interacción y el interruptor del proyecto a una escritura. Si algo la frena, ya respondió y devuelve
// true. Quien modera el proyecto no pasa por los límites y su petición lleva la marca para comentar en hilos bloqueados.
func (s *Server) gated(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User, act community.Action) (*http.Request, bool) {
	member, maintainer := s.comAccess(r.Context(), u, ref.Project)
	if maintainer {
		return r.WithContext(conv.WithModerator(r.Context())), false
	}
	err := s.com.GateAs(r.Context(), ref.Project, u, act, member)
	if err == nil {
		return r, false
	}
	s.refuseGate(w, r, ref, err)
	return r, true
}

// refuseGate responde a una escritura que las reglas de participación frenaron (o que no se pudieron comprobar).
func (s *Server) refuseGate(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, err error) {
	msg := idioma.Mensaje(r.Context(), err)
	code := http.StatusForbidden
	if !community.IsUser(err) {
		slog.Error("no se pudieron comprobar los límites de interacción", "proyecto", ref.Project.ID, "error", err)
		msg, code = textos.OrgDRulesUnchecked.T(r.Context()), http.StatusInternalServerError
	}
	if wantsJSON(r) {
		s.writeJSON(w, code, map[string]string{"error": msg})
		return
	}
	s.avisoSet(w, "peligro", msg)
	http.Redirect(w, r, backTo(r, ref), http.StatusSeeOther)
}

// gateNote es por qué los límites de interacción, el interruptor o el bloqueo de la organización frenarían hoy un comentario de u;
// "" si no. Sirve para no ofrecer un formulario que se rechazaría. Si no se pudo comprobar, se ofrece: al escribir decide mayWrite.
func (s *Server) gateNote(ctx context.Context, ref vbase.ProjectRef, u store.User) string {
	member, maintainer := s.comAccess(ctx, u, ref.Project)
	if maintainer {
		return ""
	}
	if err := s.com.GateAs(ctx, ref.Project, u, community.ActComment, member); err != nil && community.IsUser(err) {
		return idioma.Mensaje(ctx, err)
	}
	return ""
}

// ---------- datos de la pestaña ----------

func limitRow(ctx context.Context, l community.Limit) vbase.LimitRow {
	r := vbase.LimitRow{Kind: l.Kind, Label: community.LimitKindLabelIn(ctx, l.Kind), NewDays: l.NewDays, Reason: l.Reason, By: l.By, At: l.CreatedAt, Until: l.ExpiresAt}
	if l.LiftedAt != nil {
		r.Lifted = liftedBy(textos.EntregaAES(), l.LiftedBy)
	} else if !l.Active(time.Now()) {
		r.Expired = true
	}
	return r
}

// liftedBy dice que un límite se quitó, y quién si consta.
func liftedBy(ctx context.Context, who string) string {
	if who != "" {
		return textos.OrgDLiftedBy.T(ctx, who)
	}
	return textos.OrgDLifted.T(ctx)
}

func (s *Server) loadAdv(ctx context.Context, ref vbase.ProjectRef, u *store.User) (*vbase.AdvVM, error) {
	vm := &vbase.AdvVM{Action: ref.Base() + "/moderacion", LimitKinds: community.LimitKinds, LimitDurations: community.LimitDurations, DefaultNewDays: community.DefaultNewDays, WhoOptions: community.WhoOptions}
	var err error
	if vm.Policy, err = s.com.PolicyOf(ctx, ref.Project.ID); err != nil {
		return nil, err
	}
	if vm.Caps, err = s.com.OpenCapsOf(ctx, ref.Project.ID); err != nil {
		return nil, err
	}
	vm.ProjectBase = ref.Base()
	if vm.Claims, err = s.com.ClaimSettingsOf(ctx, ref.Project.ID); err != nil {
		return nil, err
	}
	if vm.ClaimList, err = s.com.ProjectClaims(ctx, ref.Project); err != nil {
		return nil, err
	}
	if u != nil {
		if err := s.com.VeilClaims(ctx, actorOf(u), u, vm.ClaimList); err != nil {
			return nil, err
		}
	}
	if vm.Outside, err = s.com.Outside(ctx, ref.Project); err != nil {
		return nil, err
	}
	hist, err := s.com.LimitHistory(ctx, ref.Project.ID, 8)
	if err != nil {
		return nil, err
	}
	for _, l := range hist {
		row := limitRow(ctx, l)
		if l.Active(time.Now()) && vm.Limit == nil {
			vm.Limit = &row
			continue
		}
		vm.LimitHistory = append(vm.LimitHistory, row)
	}
	vm.HeldHref = ref.Base() + "/en-espera"
	if vm.HoldOn, vm.HoldOrg, err = s.conv.HoldEnabled(ctx, ref.Project.ID); err != nil {
		return nil, err
	}
	if vm.HeldWaiting, err = s.conv.HeldCount(ctx, ref.Project.ID); err != nil {
		return nil, err
	}
	if err := s.loadSanctions(ctx, ref, u, vm); err != nil {
		return nil, err
	}
	return vm, nil
}

// ---------- límites de interacción ----------

func (s *Server) limitSet(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	to := ref.Base() + "/moderacion"
	if !s.modOnly(w, r, ref, u) || !s.formOrFail(w, r) {
		return
	}
	days, _ := strconv.Atoi(formVal(r, "dias"))
	kind, duration := formVal(r, "tipo"), formVal(r, "plazo")
	l, err := s.com.SetLimit(ctx, ref.Project, *u, kind, duration, days, formVal(r, "motivo"))
	if err == nil {
		s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: "moderation.limit.set", ResourceKind: "project", ResourceID: ref.Project.ID.String(),
			Detail: map[string]any{"tipo": l.Kind, "hasta": l.ExpiresAt.UTC().Format(time.RFC3339), "dias_cuenta_nueva": l.NewDays, "motivo": l.Reason}, IP: clientIP(r)}.By(authz.ActorOf(*u)))
	}
	until := community.UntilText(l.ExpiresAt)
	if idioma.Actual(ctx) != idioma.ES {
		until = textos.EntregaACuando(ctx, l.ExpiresAt)
	}
	s.finish(w, r, to, comErr(err), textos.OrgDLimitSet.T(ctx, community.LimitKindLabelIn(ctx, l.Kind), until))
}

func (s *Server) limitLift(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	to := ref.Base() + "/moderacion"
	if !s.modOnly(w, r, ref, u) || !s.formOrFail(w, r) {
		return
	}
	had, err := s.com.LiftLimit(ctx, ref.Project, *u)
	if err == nil && !had {
		err = errString(textos.OrgDNoActiveLimit.T(ctx))
	}
	if err == nil {
		s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: "moderation.limit.lift", ResourceKind: "project", ResourceID: ref.Project.ID.String(), IP: clientIP(r)}.By(authz.ActorOf(*u)))
	}
	s.finish(w, r, to, comErr(err), textos.OrgDLimitLifted.T(ctx))
}

// ---------- interruptor general ----------

// policySet mueve el interruptor: apagar lo de fuera de un clic, restaurar lo normal, o guardar el ajuste fino.
func (s *Server) policySet(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	to := ref.Base() + "/moderacion"
	if !s.modOnly(w, r, ref, u) || !s.formOrFail(w, r) {
		return
	}
	var in community.Policy
	var done string
	switch formVal(r, "accion") {
	case "apagar":
		in, done = community.OffPolicy(), textos.OrgDOutsideOff.T(ctx)
	case "restaurar":
		in, done = community.DefaultPolicy(), textos.OrgDPolicyDefault.T(ctx)
	case "guardar":
		in = community.Policy{ProposalsWho: formVal(r, "quien"), RequiresAcceptedIssue: r.PostFormValue("exige_issue") != "", DiscussionsNonMembers: r.PostFormValue("discusiones") != "", CommentsNonMembers: r.PostFormValue("comentarios") != ""}
		done = textos.OrgDSwitchSaved.T(ctx)
	default:
		s.finish(w, r, to, errString(textos.OrgDUnknownAction.T(ctx)), "")
		return
	}
	got, err := s.com.SetPolicy(ctx, ref.Project, *u, in)
	if err == nil {
		s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: "moderation.switch", ResourceKind: "project", ResourceID: ref.Project.ID.String(),
			Detail: map[string]any{"accion": formVal(r, "accion"), "propuestas": got.ProposalsWho, "exige_issue_aceptada": got.RequiresAcceptedIssue, "discusiones_de_fuera": got.DiscussionsNonMembers, "comentarios_de_fuera": got.CommentsNonMembers}, IP: clientIP(r)}.By(authz.ActorOf(*u)))
	}
	s.finish(w, r, to, comErr(err), done)
}

// ---------- ocultar comentarios y bloquear hilos ----------

// hiddenNoticeHTML es hiddenNoticeHTMLIn en español.
func hiddenNoticeHTML(c conv.Comment, base string) string {
	return hiddenNoticeHTMLIn(textos.EntregaAES(), c, base)
}

// hiddenNoticeHTMLIn es el aviso de un comentario oculto para la isla del diff, que pinta HTML. Lleva el motivo solo si quien mira
// modera. base es la del proyecto: quien lo escribió puede reportarlo.
func hiddenNoticeHTMLIn(ctx context.Context, c conv.Comment, base string) string {
	if c.Hidden == nil {
		return ""
	}
	report := ""
	if c.Mine {
		report = `<p><a href="` + takedownsPath + `">` + html.EscapeString(textos.OrgDSeeReasonAppeal.T(ctx)) + `</a> · <a href="` + html.EscapeString(base+"/comentarios/"+c.ID.String()+"/reportar") + `">` + html.EscapeString(textos.OrgDReport.T(ctx)) + `</a></p>`
	}
	if c.Hidden.Reason == "" {
		return `<p class="mut">` + html.EscapeString(textos.OrgDCommentHiddenMod.T(ctx)) + `</p>` + report
	}
	return `<p class="mut">` + html.EscapeString(textos.OrgDHiddenBecause.T(ctx, hideReasonName(ctx, c.Hidden.Reason))) + `</p>` + report
}

// hideReasonName es conv.ReasonLabel en minúsculas y en el idioma de ctx.
func hideReasonName(ctx context.Context, key string) string {
	if idioma.Actual(ctx) != idioma.ES {
		switch key {
		case "spam":
			return "spam"
		case "abuso":
			return strings.ToLower(textos.OrgDBulkAbuse.T(ctx))
		case "fuera-de-tema":
			return strings.ToLower(textos.OrgDBulkOffTopic.T(ctx))
		case "resuelto":
			return textos.OrgDWhyResolved.T(ctx)
		}
	}
	return strings.ToLower(conv.ReasonLabel(key))
}

// commentHide oculta un comentario con su motivo. Con el motivo «spam» cuenta contra la reputación de quien lo escribió.
func (s *Server) commentHide(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	ctx := r.Context()
	c, ok := s.commentOf(r, ref)
	if !ok || c.Role != "comment" {
		s.notFound(w, r)
		return
	}
	if !s.canModerate(ctx, &u, ref) {
		s.deny(w, r, ref)
		return
	}
	reason := formVal(r, "motivo")
	_, changed, err := s.conv.HideComment(ctx, c.ID, convActor(u), reason)
	switch {
	case errors.Is(err, conv.ErrBadReason):
		s.avisoSet(w, "peligro", textos.OrgDChooseHideReason.T(ctx))
	case err != nil:
		s.commentFail(w, r, ref, err)
		return
	case changed:
		if reason == "spam" {
			s.markSpam(ctx, ref, c, u)
		}
		s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: "moderation.comment.hide", ResourceKind: "comment", ResourceID: c.ID.String(),
			Detail: map[string]any{"motivo": reason, "sujeto": c.SubjectKind + ":" + c.SubjectKey}, IP: clientIP(r)}.By(authz.ActorOf(u)))
		s.avisoSet(w, "ok", textos.OrgDCommentHidden.T(ctx))
	default:
		s.avisoSet(w, "aviso", textos.OrgDAlreadyHiddenCmt.T(ctx))
	}
	s.done(w, r, ref, "", "c-"+c.ID.String())
}

// markSpam anota en la reputación de quien responde del comentario que lo marcaron como spam.
func (s *Server) markSpam(ctx context.Context, ref vbase.ProjectRef, c store.ConvComment, by store.User) {
	author := c.AuthorID
	if author == nil && c.AuthorKind == "agent" { // un agente comenta por su nombre de jig: se busca su cuenta
		if a, err := antes.User(ctx, s.q, c.AuthorName); err == nil {
			author = &a.ID
		}
	}
	if author == nil {
		return
	}
	target, err := s.q.GetUser(ctx, *author)
	if err != nil {
		return
	}
	if err := s.com.AddMark(ctx, community.Root(target), "spam", -10, &ref.Project.ID, c.ID.String(), textos.OrgDMarkSpam.En(idioma.ES), &by.ID); err != nil {
		slog.Error("no se pudo anotar la marca de spam", "comentario", c.ID, "error", err)
	}
}

// commentShow restaura un comentario oculto. Si estaba marcado como spam, devuelve los puntos.
func (s *Server) commentShow(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	ctx := r.Context()
	c, ok := s.commentOf(r, ref)
	if !ok {
		s.notFound(w, r)
		return
	}
	if !s.canModerate(ctx, &u, ref) {
		s.deny(w, r, ref)
		return
	}
	prev, err := s.conv.ShowComment(ctx, c.ID, u.ID)
	if errors.Is(err, conv.ErrOwnRestore) && !wantsJSON(r) {
		s.fail(w, r, http.StatusForbidden, textos.OrgDCantRestore.T(ctx), firstUpper(idioma.Mensaje(ctx, err))+".")
		return
	}
	if err != nil {
		s.commentFail(w, r, ref, err)
		return
	}
	if prev != nil {
		if prev.Reason == "spam" {
			s.unmarkSpam(ctx, ref, c, u)
		}
		s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: "moderation.comment.show", ResourceKind: "comment", ResourceID: c.ID.String(), IP: clientIP(r)}.By(authz.ActorOf(u)))
		msg := textos.OrgDCommentRestored.T(ctx)
		if c.Role == "description" {
			msg = textos.OrgDDescRestored.T(ctx)
		}
		if c.SubjectKind == conv.WikiKind {
			msg = textos.OrgDPageRestored.T(ctx)
		}
		s.avisoSet(w, "ok", msg)
	}
	s.done(w, r, ref, "", "c-"+c.ID.String())
}

func (s *Server) unmarkSpam(ctx context.Context, ref vbase.ProjectRef, c store.ConvComment, by store.User) {
	author := c.AuthorID
	if author == nil && c.AuthorKind == "agent" {
		if a, err := antes.User(ctx, s.q, c.AuthorName); err == nil {
			author = &a.ID
		}
	}
	if author == nil {
		return
	}
	if target, err := s.q.GetUser(ctx, *author); err == nil {
		_ = s.com.AddMark(ctx, community.Root(target), "ajuste", 10, &ref.Project.ID, c.ID.String(), textos.OrgDSpamRestored.En(idioma.ES), &by.ID)
	}
}

// convLock bloquea o desbloquea el hilo de un cambio o de una propuesta. Los issues y las discusiones tienen su propio bloqueo.
func (s *Server) convLock(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	ctx := r.Context()
	if !s.canModerate(ctx, &u, ref) {
		s.deny(w, r, ref)
		return
	}
	kind, key := formVal(r, "tipo"), formVal(r, "clave")
	if (kind != "land" && kind != "proposal") || key == "" {
		s.avisoSet(w, "peligro", textos.OrgDOwnLock.T(ctx))
		http.Redirect(w, r, backTo(r, ref), http.StatusSeeOther)
		return
	}
	sub := conv.Subject{Project: convProject(ref), Kind: kind, Key: key}
	if k, ok := s.conv.KindOf(kind); ok && k.Exists != nil {
		if found, err := k.Exists(ctx, s.q, ref.Project.ID, key); err != nil || !found {
			s.notFound(w, r)
			return
		}
	}
	var err error
	if formVal(r, "accion") == "desbloquear" {
		var was bool
		if was, err = s.conv.UnlockSubject(ctx, sub, convActor(u)); err == nil && was {
			s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: "moderation.thread.unlock", ResourceKind: kind, ResourceID: key, IP: clientIP(r)}.By(authz.ActorOf(u)))
			s.avisoSet(w, "ok", textos.OrgDConvUnlocked.T(ctx))
		}
	} else if err = s.conv.LockSubject(ctx, sub, convActor(u), formVal(r, "motivo")); err == nil {
		s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: "moderation.thread.lock", ResourceKind: kind, ResourceID: key, Detail: map[string]any{"motivo": formVal(r, "motivo")}, IP: clientIP(r)}.By(authz.ActorOf(u)))
		s.avisoSet(w, "ok", textos.OrgDConvLocked.T(ctx))
	}
	if errors.Is(err, conv.ErrBadReason) {
		s.avisoSet(w, "peligro", textos.OrgDReasonNotListed.T(ctx))
	} else if err != nil {
		s.commentFail(w, r, ref, err)
		return
	}
	http.Redirect(w, r, backTo(r, ref), http.StatusSeeOther)
}
