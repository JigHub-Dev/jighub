package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, _ *http.ServeMux) {
		s.accounts.OnTeamAnswered, s.accounts.OnTeamAsked = s.noticeTeamAnswer, s.noticeTeamMemberAsk
	})
}

// Pedir unirse a un equipo y mantenedores de equipo (docs/diseno/pedir-unirse-a-un-equipo.md). Las reglas están en
// internal/accounts; aquí, lo que se pinta en la ficha, los formularios y los avisos.

// teamJoining completa la ficha con lo que quien mira puede hacer: cambiar miembros y contestar, o pedir entrar.
func (s *Server) teamJoining(ctx context.Context, u store.User, c accounts.Caller, vm *vbase.TeamVM, canTeams bool) error {
	org, team := vm.Team.OrgID, vm.Team.ID
	member, maintains := false, false
	for _, m := range vm.Members {
		if m.ID == u.ID {
			member, maintains = true, m.Maintainer
		}
	}
	var err error
	if vm.SelfFed, err = s.accounts.ProviderFills(ctx, org, team); err != nil {
		return err
	}
	vm.CanMembers = canTeams || maintains && !vm.SelfFed
	vm.CanVeto = vm.SelfFed && c.Actor.IsHuman() && s.authz.Can(ctx, c.Actor, authz.OrgSettings, authz.OrgRes(org)) &&
		s.authz.Can(ctx, c.Actor, authz.OrgMembersManage, authz.OrgRes(org))
	if vm.CanMembers {
		if vm.Requests, err = s.q.ListPendingTeamJoinRequests(ctx, team); err != nil {
			return err
		}
	}
	vm.CanLeave = member && c.Actor.IsHuman() && !vm.SelfFed
	if member || !c.Actor.IsHuman() {
		return nil
	}
	if _, err := s.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org, UserID: u.ID}); errors.Is(err, pgx.ErrNoRows) {
		return nil
	} else if err != nil {
		return err
	}
	if _, err := s.q.GetPendingTeamJoinRequest(ctx, store.GetPendingTeamJoinRequestParams{TeamID: team, UserID: u.ID}); err == nil {
		vm.Asked = true
		return nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	vm.CanAsk = true
	if canTeams && !vm.SelfFed { // quien puede sumarse sin pedirlo usa «Añadir al equipo»
		within, err := s.accounts.TeamWithinReach(ctx, c, team)
		if err != nil {
			return err
		}
		vm.CanAsk = !within
	}
	return nil
}

func teamPath(org store.Organization, t store.Team) string {
	return "/orgs/" + org.Slug + "/equipos/" + t.Slug
}

func (s *Server) orgTeamAsk(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, _, t, ok := s.loadTeam(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	err := s.accounts.RequestTeamJoin(r.Context(), c, org, t.ID)
	if err == nil {
		s.noticeTeamAsk(r.Context(), u, org, t)
	}
	s.finish(w, r, teamPath(org, t), err, textos.OrgCPeticionEnviada.T(r.Context()))
}

func (s *Server) orgTeamAskCancel(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, _, t, ok := s.loadTeam(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	s.finish(w, r, teamPath(org, t), s.accounts.CancelTeamJoin(r.Context(), c, org, t.ID), textos.OrgCPeticionAnulada.T(r.Context()))
}

func (s *Server) orgTeamAskAccept(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	s.orgTeamAskDecide(w, r, u, c, true)
}

func (s *Server) orgTeamAskReject(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	s.orgTeamAskDecide(w, r, u, c, false)
}

func (s *Server) orgTeamAskDecide(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, accept bool) {
	org, _, t, ok := s.loadTeam(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("rid"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	who, err := s.accounts.DecideTeamJoin(r.Context(), c, org, t.ID, id, accept)
	msg := textos.OrgCPeticionRechazada.T(r.Context())
	if accept {
		msg = textos.OrgCAnadidoAlEquipo.T(r.Context())
	}
	if err == nil {
		if accept {
			msg += s.tokensInherit(r.Context(), nil, who.ID)
		}
	}
	s.finish(w, r, teamPath(org, t), err, msg)
}

func (s *Server) orgTeamMaintainer(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, _, t, ok := s.loadTeam(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("uid"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	on := strings.TrimSpace(r.PostFormValue("mantenedor")) == "1"
	msg := textos.OrgCYaNoMantiene.T(r.Context())
	if on {
		msg = textos.OrgCAhoraMantiene.T(r.Context())
	}
	s.finish(w, r, teamPath(org, t), s.accounts.SetTeamMaintainer(r.Context(), c, org, t.ID, id, on), msg)
}

// noticeLang es ctx con el idioma de quien va a leer el aviso, que se guarda ya escrito.
func (s *Server) noticeLang(ctx context.Context, handle string) context.Context {
	to, err := s.q.GetUserByHandle(ctx, strings.ToLower(strings.TrimSpace(handle)))
	if err != nil {
		return idioma.Con(ctx, "")
	}
	return idioma.Con(ctx, to.Language)
}

// noticeTeamAsk avisa a quien puede contestar. La clave lleva el día: anular y volver a pedir no repite el aviso.
func (s *Server) noticeTeamAsk(ctx context.Context, by store.User, org store.Organization, t store.Team) {
	handles, err := s.accounts.TeamDeciders(ctx, org, t.ID)
	if err != nil {
		slog.Warn("equipos: no se pudo saber a quién avisar de una petición", "organización", org.Slug, "equipo", t.Slug, "error", err)
		return
	}
	dest := "equipo-pide:" + t.ID.String() + ":" + by.ID.String() + ":" + time.Now().UTC().Format("2006-01-02")
	for _, h := range handles {
		lctx := s.noticeLang(ctx, h)
		s.evAccess(ctx, by, h, org.ID, dest, notify.Event{Title: textos.OrgCAvisoPideEntrar.T(lctx, by.Handle, org.Slug+"/"+t.Slug),
			Href: teamPath(org, t), Body: textos.OrgCAvisoFichaEquipo.T(lctx)})
	}
}

// noticeTeamMemberAsk es accounts.OnTeamAsked: alguien pide que se sume a otra cuenta.
func (s *Server) noticeTeamMemberAsk(ctx context.Context, n accounts.TeamAsk) {
	by, err := s.q.GetUser(ctx, n.By.ID)
	if err != nil {
		slog.Warn("equipos: no se pudo avisar de una petición", "organización", n.Org.Slug, "equipo", n.Team.Slug, "error", err)
		return
	}
	handles, err := s.accounts.TeamDeciders(ctx, n.Org, n.Team.ID)
	if err != nil {
		slog.Warn("equipos: no se pudo saber a quién avisar de una petición", "organización", n.Org.Slug, "equipo", n.Team.Slug, "error", err)
		return
	}
	dest := "equipo-pide-otro:" + n.Team.ID.String() + ":" + n.To.ID.String() + ":" + time.Now().UTC().Format("2006-01-02")
	for _, h := range handles {
		lctx := s.noticeLang(ctx, h)
		s.evAccess(ctx, by, h, n.Org.ID, dest, notify.Event{Title: textos.OrgCAvisoPideSumar.T(lctx, by.Handle, n.To.Handle, n.Org.Slug+"/"+n.Team.Slug),
			Href: teamPath(n.Org, n.Team), Body: textos.OrgCAvisoUnaPersona.T(lctx)})
	}
}

// noticeTeamAnswer es accounts.OnTeamAnswered: el aviso es el mismo conteste quien conteste y por donde conteste.
func (s *Server) noticeTeamAnswer(ctx context.Context, n accounts.TeamAnswer) {
	by, err := s.q.GetUser(ctx, n.By.ID)
	if err != nil {
		slog.Warn("equipos: no se pudo avisar de la respuesta a una petición", "organización", n.Org.Slug, "equipo", n.Team.Slug, "error", err)
		return
	}
	lctx, team := idioma.Con(ctx, n.To.Language), n.Org.Slug+"/"+n.Team.Slug
	title := textos.OrgCAvisoNoAceptaron.T(lctx, team)
	if n.AskedForThem {
		title = textos.OrgCAvisoNoSumaron.T(lctx, team)
	}
	if n.Accept {
		title = textos.OrgCAvisoYaEstas.T(lctx, team)
	}
	s.evAccess(ctx, by, n.To.Handle, n.Org.ID, "equipo-respuesta:"+n.Request.String(), notify.Event{Title: title, Href: teamPath(n.Org, n.Team),
		Body: textos.OrgCAvisoContesto.T(lctx, by.Handle)})
}
