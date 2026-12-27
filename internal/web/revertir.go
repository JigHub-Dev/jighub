package web

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/revert"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
	"jighub/internal/web/vistas/vrevision"
)

// Revertir un cambio desde su página (docs/CODIGO.md, «Revertir un cambio»). La regla está en internal/revert: aquí, quién puede,
// la página que enseña qué se deshace y la confirmación con el motivo.

// maxRevertDiffs es cuántos archivos enseñan su diff en la página; del resto se dice qué les pasa.
const maxRevertDiffs = 30

func init() {
	flashAdd("revertido-ok", "ok", textos.RevisionPropuestasAvisoRevertido)
	vbase.AuditLabels["code.revert"] = "Revirtió un cambio" // idioma: no (AuditLabels se traduce en la auditoría)
}

func (s *Server) registerRevertir(p *http.ServeMux) {
	const b = "/{org}/{proj}/cambio/{tx}/revertir"
	p.HandleFunc("GET "+b, s.project(s.revertOpen))
	// writer(project.propose) pone el tope del cuerpo y los bloqueos de la comunidad, como al editar; revertGate exige `project.land`.
	p.HandleFunc("POST "+b, s.project(s.writer(authz.ProjectPropose, s.revertPost)))
	s.registerRevertirVarios(p)
	s.registerPedido(p)
}

// forgetReverted olvida lo guardado al revertir @tx: la punta se movió y sin ello la página del cambio nuevo diría que «todavía no
// existe» y la de @tx, que nadie lo ha revertido.
func (s *Server) forgetReverted(p store.Project, tx uint64) {
	s.cache.drop("status:"+jigKey(p), "refresh:"+jigKey(p), "show:"+jigKey(p)+":"+strconv.FormatUint(tx, 10))
}

func (s *Server) reverter() revert.Service { return revert.Service{JD: s.jd, Q: s.q} }

// revertHref es el botón «Revertir» de la página de @tx; vacío para quien no puede.
func (s *Server) revertHref(r *http.Request, ref vbase.ProjectRef, u *store.User, tx uint64) string {
	if u == nil || tx <= 1 || ref.Project.ArchivedAt.Valid || vbase.ReceiveOnly(r.Context()) || !s.can(r.Context(), u, authz.ProjectLand, ref) || s.otroTronco(r, ref.Project) != "" {
		return ""
	}
	return vbase.TxHref(ref.Base(), tx) + "/revertir"
}

func (s *Server) revertGate(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) (uint64, bool) {
	switch {
	case u == nil:
		s.toLogin(w, r)
		return 0, false
	case !s.can(r.Context(), u, authz.ProjectLand, ref):
		s.deny(w, r, ref)
		return 0, false
	case ref.Project.ArchivedAt.Valid:
		s.fail(w, r, http.StatusForbidden, textos.RevisionPropuestasProyectoEstaArchivado.T(r.Context()), textos.RevisionPropuestasArchivadoSoloLectura.T(r.Context()))
		return 0, false
	}
	if t := s.otroTronco(r, ref.Project); t != "" {
		s.fail(w, r, http.StatusNotFound, textos.RevisionPropuestasRevertirSoloPrincipal.T(r.Context()), textos.RevisionPropuestasRevertirEnElTronco.T(r.Context(), t))
		return 0, false
	}
	tx, ok := parseTx(r)
	if !ok {
		s.notFound(w, r)
	}
	return tx, ok
}

// revertFail responde a un fallo que no deja ni pintar la página de la reversión.
func (s *Server) revertFail(w http.ResponseWriter, r *http.Request, err error) {
	if e := revert.Explain(err); e != nil && !jigd.IsNotFound(err) {
		s.fail(w, r, e.Status, textos.RevisionPropuestasNoSePuedeRevertirDesdeAqui.T(r.Context()), e.MsgIn(r.Context()))
		return
	}
	s.jigdFail(w, r, err)
}

// revertVM arma la página. plan es nil si @tx ya no tiene nada que deshacer (why dice por qué).
func (s *Server) revertVM(ctx context.Context, ref vbase.ProjectRef, u store.User, tx uint64, plan *revert.Plan) (vrevision.RevertirVM, error) {
	n := "@" + strconv.FormatUint(tx, 10)
	base := vbase.TxHref(ref.Base(), tx)
	pg, err := s.projectPage(ctx, ref, &u, "tronco", textos.RevisionPropuestasRevertirNumero.T(ctx, n),
		vbase.Crumb{Label: textos.ComunTronco.T(ctx), Href: ref.Base() + "/tronco"}, vbase.Crumb{Label: n, Href: base}, vbase.Crumb{Label: textos.RevisionPropuestasRevertir.T(ctx)})
	if err != nil {
		return vrevision.RevertirVM{}, err
	}
	vm := vrevision.RevertirVM{Page: pg, Tx: tx, Project: ref.Base(), Action: base + "/revertir", CancelHref: base, Key: rand.Text()}
	if plan != nil {
		vm.Motive = plan.Motive
		s.titleMotives(ctx, ref.Project.ID, &vm.Motive)
		vm.Files, err = s.revertFiles(ctx, ref.Project.JigdProject, *plan)
	}
	return vm, err
}

// revertFiles dice, archivo por archivo, qué se deshace: el diff va de como lo dejó @N a como estaba antes.
func (s *Server) revertFiles(ctx context.Context, project string, plan revert.Plan) ([]vrevision.RevertirFile, error) {
	out := make([]vrevision.RevertirFile, 0, len(plan.Changes))
	diffCtx, cancel := context.WithTimeout(ctx, 10*time.Second) // comparar, en total, para toda la página
	defer cancel()
	for i, c := range plan.Changes {
		f := vrevision.RevertirFile{Path: c.Path}
		from := c.Path
		switch c.Op {
		case "add":
			f.What = textos.RevisionPropuestasSeBorraLoCreo.T(ctx)
		case "delete":
			f.What = textos.RevisionPropuestasVuelveLoBorro.T(ctx)
		case "rename":
			from = c.From
			f.What = textos.RevisionPropuestasVuelveALlamarse.T(ctx, c.From)
		default:
			f.What = textos.RevisionPropuestasVuelveAComoEstaba.T(ctx)
		}
		if i >= maxRevertDiffs {
			out = append(out, f)
			continue
		}
		now, err := s.editSnapshot(ctx, project, plan.Tx, c.Path)
		if err != nil {
			return nil, err
		}
		was, err := s.editSnapshot(ctx, project, plan.Parent, from)
		if err != nil {
			return nil, err
		}
		switch {
		case was.Kind == "symlink" || now.Kind == "symlink":
			f.Note = textos.RevisionPropuestasEnlaceSimbolico.T(ctx)
		case now.TooBig || was.TooBig || vcodigo.EditableText(now.Content) != "" || vcodigo.EditableText(was.Content) != "":
			f.Note = textos.RevisionPropuestasBinarioSinDiff.T(ctx)
		default:
			f.Lines, f.Added, f.Removed, f.Hidden = diffOf(diffCtx, vbase.ToLF(string(now.Content)), vbase.ToLF(string(was.Content)))
			if len(f.Lines) == 0 {
				f.Note = textos.RevisionPropuestasSinCambiosDeTexto.T(ctx)
			}
		}
		out = append(out, f)
	}
	return out, nil
}

// revertPreview lee el plan y lo ensaya, y pinta la página con lo que pasaría; alert y reason son de un envío anterior.
func (s *Server) revertPreview(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User, tx uint64, status int, reason, alert string) {
	ctx := r.Context()
	svc := s.reverter()
	var shown *revert.Plan
	var preview revert.Preview
	nothing := ""
	plan, err := svc.Prepare(ctx, ref.Project.JigdProject, tx)
	var own *revert.Error
	switch {
	case errors.As(err, &own) && own.Code == revert.CodeNothing:
		nothing = own.MsgIn(ctx)
	case err != nil:
		s.revertFail(w, r, err)
		return
	default:
		if preview, err = svc.Rehearse(ctx, ref.Project.JigdProject, plan, u); err != nil {
			s.revertFail(w, r, err)
			return
		}
		shown = &plan
		if preview.Nothing {
			shown, nothing = nil, revert.Nothing(tx).MsgIn(ctx)
		}
	}
	vm, err := s.revertVM(ctx, ref, u, tx, shown)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm.Reason, vm.Alert, vm.Nothing, vm.Zones = reason, alert, nothing, preview.Zones
	if shown != nil {
		vm.Deletes = preview.Deletes
	}
	if shown != nil {
		var review *jigd.ReviewError
		switch err := s.jd.CheckRevert(ctx, ref.Project.JigdProject, tx); {
		case errors.As(err, &review):
			vm.Blocked, vm.Alert = review.UserMessage(), ""
		case err != nil:
			s.jigdFail(w, r, err)
			return
		}
	}
	vm.ShowClashes(revert.ClashesIn(ctx, preview.Clashes))
	s.render(w, r, status, vrevision.RevertPage(vm))
}

func (s *Server) revertOpen(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	tx, ok := s.revertGate(w, r, ref, u)
	if !ok {
		return
	}
	if _, view := s.edicion.limiters(); !view.allow(u.ID.String()) {
		s.fail(w, r, http.StatusTooManyRequests, textos.RevisionPropuestasDemasiadasVistasPrevias.T(r.Context()), overRate(w, r, view, u.ID.String(), vcodigo.EditViews))
		return
	}
	s.revertPreview(w, r, ref, *u, tx, http.StatusOK, "", "")
}

func (s *Server) revertPost(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	ctx := r.Context()
	tx, ok := s.revertGate(w, r, ref, &u)
	if !ok {
		return
	}
	reason := strings.TrimSpace(r.PostFormValue("motivo"))
	if save, _ := s.edicion.limiters(); !save.allow(u.ID.String()) {
		s.fail(w, r, http.StatusTooManyRequests, textos.RevisionPropuestasMuchosCambiosSeguidos.T(ctx), overRate(w, r, save, u.ID.String(), vcodigo.EditSaves))
		return
	}
	if msg := revert.CheckReasonIn(ctx, reason); msg != "" {
		s.revertPreview(w, r, ref, u, tx, http.StatusUnprocessableEntity, reason, msg)
		return
	}
	// Los frenos de entrada (tokens/puerta.go): `revert` no pasa por la guardia de `land`, se pregunta aquí.
	if err := s.entryAllowed(ctx, ref.Project.JigdProject, "", 0); err != nil {
		var shut *jigd.ClosedGate
		if !errors.As(err, &shut) {
			s.logErr(r, err)
			s.revertFail(w, r, err)
			return
		}
		s.revertPreview(w, r, ref, u, tx, http.StatusForbidden, reason, shut.Motivo)
		return
	}
	svc := s.reverter()
	plan, err := svc.Prepare(ctx, ref.Project.JigdProject, tx)
	if err != nil {
		s.revertFail(w, r, err)
		return
	}
	// `borrado` solo lo manda el formulario que enseñó la lista de lo que se borra.
	out, err := svc.Apply(ctx, ref.Project, plan, u, reason, r.PostFormValue("envio"), r.PostFormValue("borrado") == "si")
	if err != nil {
		var clash *revert.ClashError
		var own *revert.Error
		var mass *revert.MassDeleteError
		switch {
		case errors.As(err, &mass):
			s.revertPreview(w, r, ref, u, tx, http.StatusConflict, reason, textos.RevisionPropuestasReversionBorraMucho.T(ctx))
		case errors.As(err, &clash):
			vm, verr := s.revertVM(ctx, ref, u, tx, &plan)
			if verr != nil {
				s.jigdFail(w, r, verr)
				return
			}
			vm.Reason = reason
			vm.ShowClashes(revert.ClashesIn(ctx, clash.Clashes))
			s.render(w, r, http.StatusConflict, vrevision.RevertPage(vm))
		case errors.As(err, &own) && own.Code == revert.CodeNothing:
			vm, verr := s.revertVM(ctx, ref, u, tx, nil)
			if verr != nil {
				s.jigdFail(w, r, verr)
				return
			}
			vm.Nothing = own.MsgIn(ctx)
			s.render(w, r, http.StatusConflict, vrevision.RevertPage(vm))
		default:
			e := revert.Explain(err)
			if e == nil {
				s.logErr(r, err)
				s.jigdFail(w, r, err)
				return
			}
			s.revertPreview(w, r, ref, u, tx, e.Status, reason, e.MsgIn(ctx))
		}
		return
	}
	detail := map[string]any{"reverts": tx, "proyecto": ref.Project.Slug}
	if out.Pending {
		detail["pending"], detail["approval"] = true, out.Approval
	} else {
		detail["tx"] = out.Tx
	}
	s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: "code.revert", ResourceKind: "project", ResourceID: ref.Project.ID.String(), Detail: detail, IP: clientIP(r)}.By(authz.ActorOf(u)))
	s.forgetReverted(ref.Project, tx)
	if !out.Pending {
		s.setFlash(w, "revertido-ok")
		http.Redirect(w, r, vbase.TxHref(ref.Base(), out.Tx), http.StatusSeeOther)
		return
	}
	pg, err := s.projectPage(ctx, ref, &u, "tronco", textos.RevisionPropuestasReversionRetenida.T(ctx), vbase.Crumb{Label: textos.RevisionPropuestasReversionRetenida.T(ctx)})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, vrevision.RevertPendingPage(vrevision.RevertirPendingVM{Page: pg, Tx: tx, Approval: out.Approval, ApprovalsHref: ref.Base() + "/aprobaciones",
		CanApprove: s.can(ctx, &u, authz.ProjectApprove, ref), BackHref: vbase.TxHref(ref.Base(), tx)}))
}
