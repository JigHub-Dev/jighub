package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"jighub/internal/antes"
	"jighub/internal/authz"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// loadAssignees pone en la vista los responsables y, para quien puede asignar (como en un issue), a quién.
func (s *Server) loadAssignees(ctx context.Context, ref vbase.ProjectRef, u *store.User, vm *vbase.PropVM) (err error) {
	p := convProject(ref)
	if vm.Assignees, err = s.issues.ProposalAssignees(ctx, p, vm.P.Number); err != nil {
		return err
	}
	if vm.CanAssign = u != nil && s.can(ctx, u, authz.ProjectLand, ref); vm.CanAssign {
		vm.People, err = s.issues.Candidates(ctx, p)
	}
	names := make([]string, 0, len(vm.Assignees)+len(vm.People))
	for _, a := range vm.Assignees {
		if a.UserID != nil { // un agente sin cuenta no lleva el estado de quien se llame igual
			names = append(names, a.Name)
		}
	}
	for _, c := range vm.People {
		if c.Account {
			names = append(names, c.Name)
		}
	}
	vm.Estados = s.conEstados(ctx, u, vm.Estados, names)
	return err
}

// propAssign asigna o quita un responsable, con el mismo formulario y permiso que issueAssign.
func (s *Server) propAssign(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	ctx, p := r.Context(), convProject(ref)
	var err error
	code := ""
	if who := r.FormValue("quitar"); who != "" {
		err = s.issues.UnassignProposal(ctx, p, pr.Number, convActor(u), who)
	} else {
		who := r.FormValue("asignado")
		name, typed := r.Form["agente"]
		if typed {
			who = strings.Join(name, "")
		}
		err = s.issues.AssignProposal(ctx, p, pr.Number, pr.Title, convActor(u), who, typed)
		if err == nil {
			if au, aerr := s.q.AssigneeUser(ctx, strings.TrimPrefix(strings.TrimSpace(who), "@")); aerr == nil && au.Kind == "agent" &&
				!s.authz.Can(ctx, authz.ActorOf(au), authz.ProjectRead, authz.ProjectRes(ref.Project)) {
				code = "issue-sin-acceso"
			}
		}
	}
	if err != nil {
		if code = issueFlash(err); code == "no-guardado" {
			s.logErr(r, err)
		}
	}
	s.done(w, r, ref, code, "asignados")
}

// Pedir revisión de una propuesta. Lo hace quien la propuso o quien puede unir, y solo se le puede pedir a quien puede unir en
// el proyecto: la respuesta es la misma para una cuenta que no existe y para una que no puede, para no decir quién hay.

// Quien la propuso sin ser miembro no puede: la respuesta le diría quién une en el proyecto.
func (s *Server) mayAskReview(r *http.Request, ref vbase.ProjectRef, u store.User, pr proposals.Proposal) bool {
	return s.can(r.Context(), &u, authz.ProjectLand, ref) || pr.Author.ID == u.ID && s.isMember(r.Context(), ref.Project, &u)
}

// loadReviewers pone en la vista a quién se le pidió, si quien mira puede saberlo.
func (s *Server) loadReviewers(ctx context.Context, ref vbase.ProjectRef, u *store.User, vm *vbase.PropVM, member bool) error {
	all, err := s.props.ReviewRequests(ctx, ref.Project, vm.P.Number)
	if err != nil {
		return err
	}
	asked := slices.ContainsFunc(all, func(q proposals.ReviewRequest) bool { return q.UserID == vm.Me })
	if member || asked || vm.CanAsk {
		vm.Reviewers = all
	}
	if vm.CanAsk && vm.P.State == proposals.StateOpen {
		s.loadSuggestedOwners(ctx, ref, vm)
	}
	names := make([]string, 0, len(vm.Reviewers)+len(vm.Owners)+len(vm.Authors))
	for _, q := range vm.Reviewers {
		names = append(names, q.Handle)
	}
	for _, o := range vm.Owners {
		if !o.Team {
			names = append(names, o.Owner)
		}
	}
	for _, a := range vm.Authors {
		names = append(names, a.User)
	}
	vm.Estados = s.conEstados(ctx, u, vm.Estados, names)
	return nil
}

// suggestedMax son los responsables sugeridos que caben en el panel.
const suggestedMax = 5

// loadSuggestedOwners pone a quién pedírselo según CODEOWNERS y, después, la autoría. Si no se puede leer ahora, la página sale
// sin esas sugerencias.
func (s *Server) loadSuggestedOwners(ctx context.Context, ref vbase.ProjectRef, vm *vbase.PropVM) {
	found, err := s.props.SuggestedOwners(ctx, ref.Project, vm.P)
	if err != nil {
		slog.WarnContext(ctx, "web: responsables sugeridos", "proyecto", ref.Project.Slug, "propuesta", vm.P.Number, "error", err)
	}
	for _, o := range found.Owners {
		if o.Status == "" && len(vm.Owners) < suggestedMax {
			vm.Owners = append(vm.Owners, o)
		}
	}
	authors, err := s.props.SuggestedAuthors(ctx, ref.Project, vm.P, found)
	if err != nil {
		slog.WarnContext(ctx, "web: revisores por autoría", "proyecto", ref.Project.Slug, "propuesta", vm.P.Number, "error", err)
		return
	}
	vm.Authors = authors.Authors
}

// reviewAccount es la cuenta que nombra el formulario.
func (s *Server) reviewAccount(r *http.Request) (store.User, bool, error) {
	handle := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(r.FormValue("quien")), "@"))
	if handle == "" {
		return store.User{}, false, nil
	}
	u, err := antes.User(r.Context(), s.q, handle)
	if errors.Is(err, pgx.ErrNoRows) {
		return store.User{}, false, nil
	}
	return u, err == nil, err
}

func (s *Server) propAskReview(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	if !s.mayAskReview(r, ref, u, pr) {
		s.done(w, r, ref, "nopuedes", "revisores")
		return
	}
	// Con barra es un equipo: «org/equipo».
	if name := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(r.FormValue("quien")), "@")); strings.Contains(name, "/") {
		s.propAskTeam(w, r, ref, u, pr, name)
		return
	}
	target, found, err := s.reviewAccount(r)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.RevisionPropuestasNoPedimosRevision.T(r.Context()), err.Error())
		return
	}
	// authz sobre la cuenta nombrada, no sobre quien pide.
	if !found || !s.authz.Can(r.Context(), actorOf(&target), authz.ProjectLand, authz.ProjectRes(ref.Project)) {
		s.done(w, r, ref, "rev-no", "revisores")
		return
	}
	asked, err := s.props.AskReview(r.Context(), ref.Project, pr, u, target)
	var rule *proposals.Error
	switch {
	case errors.As(err, &rule):
		s.done(w, r, ref, "rev-regla", "revisores")
	case err != nil:
		s.fail(w, r, http.StatusInternalServerError, textos.RevisionPropuestasNoPedimosRevision.T(r.Context()), err.Error())
	case !asked:
		s.done(w, r, ref, "ya-pedida", "revisores")
	default:
		s.done(w, r, ref, "rev-pedida", "revisores")
	}
}

// propAskTeam pide la revisión a las personas de un equipo que pueden unir aquí.
func (s *Server) propAskTeam(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User, pr proposals.Proposal, name string) {
	org, team, _ := strings.Cut(name, "/")
	asked, found, err := s.props.AskTeamReview(r.Context(), ref.Project, pr, u, org, team, r.FormValue("uno") != "", func(t store.User) bool {
		return s.authz.Can(r.Context(), actorOf(&t), authz.ProjectLand, authz.ProjectRes(ref.Project))
	})
	var rule *proposals.Error
	switch {
	case errors.As(err, &rule):
		s.done(w, r, ref, "rev-regla", "revisores")
	case err != nil:
		s.fail(w, r, http.StatusInternalServerError, textos.RevisionPropuestasNoPedimosRevision.T(r.Context()), err.Error())
	case !found:
		s.done(w, r, ref, "rev-sin-equipo", "revisores")
	case asked == 0:
		s.done(w, r, ref, "rev-equipo-nadie", "revisores")
	default:
		s.auditTeamReview(r, ref, u, "proposal", strconv.Itoa(pr.Number))
		if r.FormValue("uno") != "" {
			s.done(w, r, ref, "rev-equipo-uno", "revisores")
			return
		}
		s.done(w, r, ref, "rev-equipo", "revisores")
	}
}

func (s *Server) propDropReview(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	target, found, err := s.reviewAccount(r)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.RevisionPropuestasNoRetiramosPeticion.T(r.Context()), err.Error())
		return
	}
	// La persona a la que se le pidió también puede quitarse.
	if !s.mayAskReview(r, ref, u, pr) && (!found || target.ID != u.ID) {
		s.done(w, r, ref, "nopuedes", "revisores")
		return
	}
	code := "sin-solicitud"
	if found {
		removed, err := s.props.DropReview(r.Context(), ref.Project, pr.Number, target.ID, reopenActor(r.Context(), &u))
		if errors.Is(err, proposals.ErrNotYourReviewRequest) {
			s.fail(w, r, http.StatusForbidden, textos.RevisionPropuestasNoSeRetiroPeticion.T(r.Context()), firstUpper(proposals.Mensaje(r.Context(), err))+".")
			return
		}
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, textos.RevisionPropuestasNoRetiramosPeticion.T(r.Context()), err.Error())
			return
		}
		if removed {
			code = "retirada"
		}
	}
	s.done(w, r, ref, code, "revisores")
}
