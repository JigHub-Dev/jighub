package web

// «Llevar al unirse» en la web (docs/diseno/LLEVAR-AL-UNIR.md): la cola, los formularios y lo que la propuesta enseña de sus
// troncos. La regla está en internal/llevar.

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/jobs"
	"jighub/internal/llevar"
	"jighub/internal/proposals"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

func init() {
	flashTexts["prop-llevar-pedido"] = [2]string{"ok", "Quedó pedido. Cada tronco dice abajo en qué quedó."}
	flashTexts["prop-llevar-quitado"] = [2]string{"ok", "Ya no se llevará a ese tronco."}
}

func (s *Server) registerPropBackports(p *http.ServeMux, pp string) {
	p.HandleFunc("POST "+pp+"/{n}/llevar-al-unir", s.project(s.writer(authz.ProjectLand, s.propBackport)))
	p.HandleFunc("POST "+pp+"/{n}/no-llevar", s.project(s.writer(authz.ProjectLand, s.propBackportCancel)))
}

func (s *Server) backporter() llevar.Backports {
	return llevar.Backports{Service: s.carrier(), Props: s.props}
}

// wireBackports conecta llevar al unirse con la cola.
func (s *Server) wireBackports() {
	s.props.SetBackportQueue(func(ctx context.Context, project uuid.UUID, number int) error {
		if s.jobs == nil {
			return nil
		}
		return jobs.EnqueueBackports(ctx, s.jobs, jobs.BackportArgs{ProjectID: project, Number: number})
	})
}

// RunBackports es el trabajo de la cola (jobs.Backporter).
func (s *Server) RunBackports(ctx context.Context, a jobs.BackportArgs, last bool) error {
	p, err := s.q.GetProjectByID(rls.Maintenance(ctx, "llevar al unirse: el proyecto de la propuesta"), a.ProjectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil {
		return nil // su nombre en jig está en duda: el barrido la vuelve a pedir
	}
	ctx = rls.WithOrg(ctx, p.OrgID)
	if s.auth.EnterpriseAdminOnly {
		ctx = authz.OnlyAdminEnterprise(ctx)
	}
	tx, err := s.backporter().Run(ctx, p, a.Number, last)
	if tx > 0 {
		s.forgetCarried(p, tx)
	}
	return err
}

// StuckBackports es lo que mira el barrido (jobs.Backporter).
func (s *Server) StuckBackports(ctx context.Context) ([]jobs.BackportArgs, error) {
	rows, err := s.q.ListStuckProposalBackports(rls.Maintenance(ctx, "llevar al unirse: lo que quedó sin trabajo"))
	if err != nil {
		return nil, err
	}
	out := make([]jobs.BackportArgs, len(rows))
	for i, r := range rows {
		out[i] = jobs.BackportArgs{ProjectID: r.ProjectID, Number: int(r.Number)}
	}
	return out, nil
}

// backportSession es la sesión web con la que se pide, para volver a comprobarla al llevar.
func (s *Server) backportSession(r *http.Request) (*uuid.UUID, error) {
	tok := sessionToken(r)
	if tok == "" {
		return nil, nil
	}
	id, err := s.q.GetSessionID(r.Context(), auth.SessionHash(tok))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &id, nil
}

func (s *Server) propBackport(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	s.propBackportDo(w, r, ref, u, "prop-llevar-pedido", func(ctx context.Context, number int, actor authz.Actor, session *uuid.UUID) error {
		return s.backporter().Request(ctx, ref.Project, number, actor, session, r.PostForm["destino"])
	})
}

func (s *Server) propBackportCancel(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	s.propBackportDo(w, r, ref, u, "prop-llevar-quitado", func(ctx context.Context, number int, actor authz.Actor, session *uuid.UUID) error {
		return s.backporter().Cancel(ctx, ref.Project, number, actor, session, r.PostFormValue("destino"))
	})
}

func (s *Server) propBackportDo(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User, flash string,
	do func(ctx context.Context, number int, actor authz.Actor, session *uuid.UUID) error) {
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		s.propPage(w, r, ref, &u, pr, "resumen", "No pudimos leer el formulario. Prueba otra vez.", statusRejected)
		return
	}
	session, err := s.backportSession(r)
	if err == nil {
		err = do(audit.WithIP(r.Context(), clientIP(r)), pr.Number, reopenActor(r.Context(), &u), session)
	}
	if err != nil {
		if e := llevar.Explain(err); e != nil {
			s.propPage(w, r, ref, &u, pr, "resumen", e.Msg, e.Status)
			return
		}
		s.logErr(r, err)
		s.jigdFail(w, r, err)
		return
	}
	s.setFlash(w, flash)
	http.Redirect(w, r, ref.Base()+"/propuestas/"+strconv.Itoa(pr.Number), http.StatusSeeOther)
}

// backportVM llena lo que la página enseña de los troncos de versión. Si jig no contesta, la página sale sin ello.
func (s *Server) backportVM(ctx context.Context, ref ProjectRef, u *store.User, vm *PropVM, member bool) {
	if vm.P.Trunk != trunks.Principal {
		return
	}
	rows, err := s.q.ListProposalBackports(ctx, vm.P.ID)
	if err != nil || len(rows) == 0 && len(s.openBranches(ctx, ref.Project)) == 0 {
		return
	}
	view, err := s.backporter().View(ctx, ref.Project, vm.P)
	if err != nil {
		return
	}
	if !member {
		for i := range view.Requests {
			view.Requests[i].Reason, view.Requests[i].By = "", ""
		}
	}
	can := u != nil && !ref.Project.ArchivedAt.Valid && vm.P.State != proposals.StateClosed && s.can(ctx, u, authz.ProjectLand, ref)
	if len(view.In) == 0 && len(view.Requests) == 0 && !(can && len(view.Available) > 0) {
		return
	}
	vm.Backports, vm.CanBackport = &view, can
}

// backportState es cómo está una petición, dicho.
func backportState(b llevar.Backport, merged bool) string {
	switch b.State {
	case llevar.BackportDone:
		if b.As > 0 {
			return "entró como @" + strconv.FormatUint(b.As, 10)
		}
		return "ya tenía ese contenido"
	case llevar.BackportHeld:
		return "espera la aprobación de una zona protegida"
	case llevar.BackportFailed:
		if reason := strings.TrimSpace(b.Reason); reason != "" {
			return "no entró: " + reason
		}
		return "no entró"
	}
	if b.Reason != "" {
		return "en espera y se vuelve a probar solo: " + strings.TrimSpace(b.Reason)
	}
	if merged {
		return "llevándose"
	}
	return "se llevará al unirse"
}
