package web

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/jobs"
	"jighub/internal/proposals"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// «Unir cuando pase» (docs/diseno/UNIR-CUANDO-PASE.md): lo que la web pone a proposals (cola, sesiones, aplicaciones, issues) y sus formularios.

// wireAutoMerge conecta la petición de unión con la cola, las sesiones y los issues.
func (s *Server) wireAutoMerge() {
	s.props.SetAutoMergeQueue(func(ctx context.Context, project, proposal uuid.UUID) error {
		if s.jobs == nil {
			return nil
		}
		return jobs.EnqueueAutoMerge(ctx, s.jobs, jobs.AutoMergeArgs{ProjectID: project, ProposalID: proposal})
	})
	s.props.SetAutoMergeSession(s.autoMergeSession)
	s.props.SetAutoMergeCloses(s.autoMergeCloses)
	s.props.SetAutoMergeApp(s.oauth.LiveScope)
}

// RunAutoMerge es el trabajo de la cola (jobs.AutoMerger).
func (s *Server) RunAutoMerge(ctx context.Context, a jobs.AutoMergeArgs, last bool) error {
	p, err := s.q.GetProjectByID(rls.Maintenance(ctx, "unir cuando pase: el proyecto de la petición"), a.ProjectID) // idioma: no
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil {
		return nil // su nombre en jig está en duda: se vuelve a preguntar cuando se resuelva
	}
	ctx = rls.WithOrg(ctx, p.OrgID)
	org, err := s.q.GetOrg(ctx, p.OrgID)
	if err != nil {
		return err
	}
	if s.auth.EnterpriseAdminOnly {
		ctx = authz.OnlyAdminEnterprise(ctx)
	}
	ref := vbase.ProjectRef{Org: org, Project: p}
	return s.props.RunAutoMerge(ctx, p, ref.Base(), a.ProposalID, last)
}

// autoMergeSession actúa como la sesión con la que se pidió la unión, con el alcance que le dé el SSO del que nació.
func (s *Server) autoMergeSession(ctx context.Context, u store.User, id uuid.UUID) (context.Context, store.User, bool, error) {
	hash, err := s.q.GetSessionTokenHash(rls.Maintenance(ctx, "unir cuando pase: la sesión con la que se pidió"), store.GetSessionTokenHashParams{ID: id, UserID: u.ID}) // idioma: no
	if errors.Is(err, pgx.ErrNoRows) {
		return ctx, u, false, nil
	}
	if err != nil {
		return ctx, u, false, err
	}
	ctx = authz.WithSession(ctx, hash)
	switch _, ss, err := s.ssoSession(ctx, hash); {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return ctx, u, false, err
	default:
		ss.Open = true
		ctx = authz.WithSSOSession(ctx, ss)
		u.IsInstanceAdmin = u.IsInstanceAdmin && !ss.Narrow
	}
	return ctx, u, true, nil
}

// autoMergeCloses deja de lo confirmado al pedir solo lo que el texto sigue pidiendo y quien une puede cerrar ahora.
func (s *Server) autoMergeCloses(ctx context.Context, p store.Project, merger store.User, pr proposals.Proposal, asked []issues.Confirmado) ([]issues.Confirmado, error) {
	text, err := s.props.MergeText(ctx, p, pr)
	if err != nil {
		return nil, err
	}
	list, err := s.issues.Cierres(ctx, s.props.Project(ctx, p), merger, text)
	if err != nil {
		return nil, err
	}
	actor, ok := authz.ActorFrom(ctx)
	if !ok {
		actor = authz.ActorOf(merger)
	}
	var out []issues.Confirmado
	for _, c := range list {
		want := issues.Confirmado{Project: c.ProjectID, Number: c.Number}
		if !c.May || !slices.Contains(asked, want) {
			continue
		}
		target := p
		if c.ProjectID != p.ID {
			if target, err = s.q.GetProjectByID(rls.Maintenance(ctx, "unir cuando pase: el proyecto de un issue que se cierra"), c.ProjectID); err != nil { // idioma: no
				return nil, err
			}
		}
		if s.authz.Can(ctx, actor, authz.ProjectLand, authz.ProjectRes(target)) {
			out = append(out, want)
		}
	}
	return out, nil
}

// propAutoMerge deja pedida la unión de la versión que se está viendo. Va con lo mismo que manda «Unir».
func (s *Server) propAutoMerge(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	if seenVersion(r, &u) == 0 {
		s.propPage(w, r, ref, &u, pr, "archivos", textos.EntregaEDiffNoVisto.T(r.Context()), statusRejected)
		return
	}
	var cierres []issues.Cierre
	text, err := s.props.MergeText(r.Context(), ref.Project, pr)
	if err == nil {
		cierres, err = s.issues.Cierres(r.Context(), convProject(ref), u, text)
	}
	if err != nil {
		s.logErr(r, err)
		s.propPage(w, r, ref, &u, pr, "resumen", textos.ProyectoAjustesUnirNoIssues.T(r.Context()), statusRejected)
		return
	}
	version := reviewedVersion(r, &u) // lee el formulario: antes que sus casillas
	marcados := r.PostForm["cierra"]
	in := proposals.AutoMergeRequest{Version: version, Title: r.FormValue("titulo"), Actor: reopenActor(r.Context(), &u)}
	for _, c := range cierres {
		if c.May && slices.Contains(marcados, c.Ref()) {
			in.Closes = append(in.Closes, issues.Confirmado{Project: c.ProjectID, Number: c.Number})
		}
	}
	if tok := sessionToken(r); tok != "" {
		id, err := s.q.GetSessionID(r.Context(), auth.SessionHash(tok))
		switch {
		case err == nil:
			in.Session = &id
		case !errors.Is(err, pgx.ErrNoRows):
			s.logErr(r, err)
			s.propPage(w, r, ref, &u, pr, "resumen", textos.ProyectoAjustesUnirNoSesion.T(r.Context()), statusRejected)
			return
		}
	}
	if _, err := s.props.RequestAutoMerge(audit.WithIP(r.Context(), clientIP(r)), ref.Project, u, pr.Number, in); err != nil {
		var moved *proposals.ErrVersionChanged
		switch {
		case errors.Is(err, proposals.ErrTitleChanged):
			if now, ok := s.propLoad(w, r, ref); ok {
				s.propPage(w, r, ref, &u, now, "resumen", idioma.Mensaje(r.Context(), err), statusRejected)
			}
		case errors.As(err, &moved):
			if now, ok := s.propLoad(w, r, ref); ok {
				s.propPage(w, r, ref, &u, now, "archivos", idioma.Mensaje(r.Context(), err), statusRejected)
			}
		default:
			s.propActionFail(w, r, ref, u, pr, err)
		}
		return
	}
	s.setFlash(w, "prop-unir-pedida")
	http.Redirect(w, r, ref.Base()+"/propuestas/"+strconv.Itoa(pr.Number), http.StatusSeeOther)
}

// propAutoMergeCancel quita lo pedido. Quién puede lo decide CancelAutoMerge.
func (s *Server) propAutoMergeCancel(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	if err := s.props.CancelAutoMerge(audit.WithIP(r.Context(), clientIP(r)), ref.Project, u, pr.Number); err != nil {
		s.propActionFail(w, r, ref, u, pr, err)
		return
	}
	s.setFlash(w, "prop-unir-cancelada")
	http.Redirect(w, r, ref.Base()+"/propuestas/"+strconv.Itoa(pr.Number), http.StatusSeeOther)
}

// autoMergeVM llena lo que la página enseña de «Unir cuando pase».
func (s *Server) autoMergeVM(ctx context.Context, p store.Project, u *store.User, vm *vbase.PropVM, member bool) {
	if vm.P.State != proposals.StateOpen {
		return
	}
	auto, err := s.props.AutoMergeOf(ctx, vm.P)
	if err != nil {
		return
	}
	if auto != nil {
		vm.Auto = true
		vm.AutoBy = authz.MembersOnly(member, auto.Handle)
		vm.AutoCancel = u != nil && (auto.By == u.ID || vm.CV.X.CanWrite || s.props.ActsForAuthor(ctx, u.ID, vm.P))
		return
	}
	if !vm.CanMerge || vm.MergeWhy != "" || vm.NoAuto || vm.P.Draft {
		return
	}
	for _, c := range vm.Checks {
		if c.Name == "verde" && c.State != "ok" && c.State != "fail" {
			vm.AutoOffer = s.props.AutoMergeBlocked(ctx, p, vm.P) == ""
		}
	}
	// En verde pero sin los vistos buenos que pide el proyecto: también se puede dejar pedida.
	if !vm.AutoOffer {
		if st, err := s.props.ReviewState(ctx, p, vm.P); err == nil && st.AwaitsApproval() {
			vm.AutoOffer = s.props.AutoMergeBlocked(ctx, p, vm.P) == ""
		}
	}
}
