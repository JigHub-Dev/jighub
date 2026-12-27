package web

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"slices"
	"strings"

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

// Revertir varios cambios de una vez (docs/CODIGO.md, «Revertir varios cambios»). Qué se puede afirmar antes de confirmar y en
// qué orden se revierte lo decide internal/revert; aquí, quién puede y la página: elegir, ver y confirmar.

// revertManyRecent es cuántos cambios de la punta se ofrecen para marcar.
const revertManyRecent = 30

func (s *Server) registerRevertirVarios(p *http.ServeMux) {
	const path = "/{org}/{proj}/revertir-varios"
	p.HandleFunc("GET "+path, s.project(s.revertManyOpen))
	p.HandleFunc("POST "+path, s.project(s.writer(authz.ProjectPropose, s.revertManyPost)))
}

// revertManyHref es el botón «Revertir varios» del tronco; vacío para quien no puede.
func (s *Server) revertManyHref(r *http.Request, ref vbase.ProjectRef, u *store.User) string {
	if u == nil || ref.Project.ArchivedAt.Valid || vbase.ReceiveOnly(r.Context()) || !s.can(r.Context(), u, authz.ProjectLand, ref) || s.otroTronco(r, ref.Project) != "" {
		return ""
	}
	return ref.Base() + "/revertir-varios"
}

func (s *Server) revertManySteps(ctx context.Context, ref vbase.ProjectRef, b revert.Batch) []vrevision.VariosStep {
	all := make([]uint64, len(b.Steps))
	for i, st := range b.Steps {
		all[i] = st.Tx
	}
	out := make([]vrevision.VariosStep, len(b.Steps))
	var motives []*string
	for i, st := range b.Steps {
		st.Clashes = revert.ClashesIn(ctx, st.Clashes)
		st.Note = st.NoteIn(ctx)
		out[i] = vrevision.VariosStep{Step: st, Href: vbase.TxHref(ref.Base(), st.Tx),
			Remove: vrevision.RevertManyLink(ref.Base(), slices.DeleteFunc(slices.Clone(all), func(tx uint64) bool { return tx == st.Tx }))}
		if st.New != 0 {
			out[i].NewHref = vbase.TxHref(ref.Base(), st.New)
		}
		out[i].Later = slices.Clone(st.Later) // los títulos no se escriben sobre el lote
		motives = append(motives, &out[i].Motive)
		for j := range out[i].Later {
			motives = append(motives, &out[i].Later[j].Motive)
		}
	}
	s.titleMotives(ctx, ref.Project.ID, motives...)
	return out
}

func (s *Server) revertManyPage(ctx context.Context, ref vbase.ProjectRef, u store.User) (vrevision.RevertManyVM, error) {
	pg, err := s.projectPage(ctx, ref, &u, "tronco", textos.RevisionPropuestasRevertirVariosCambios.T(ctx),
		vbase.Crumb{Label: textos.ComunTronco.T(ctx), Href: ref.Base() + "/tronco"}, vbase.Crumb{Label: textos.RevisionPropuestasRevertirVarios.T(ctx)})
	if err != nil {
		return vrevision.RevertManyVM{}, err
	}
	return vrevision.RevertManyVM{Page: pg, Project: ref.Base(), Action: ref.Base() + "/revertir-varios", CancelHref: ref.Base() + "/tronco", Key: rand.Text()}, nil
}

// revertManyRecentList llena la lista para marcar; lo elegido que no está en ella va al campo de texto.
func (s *Server) revertManyRecentList(ctx context.Context, ref vbase.ProjectRef, vm *vrevision.RevertManyVM, chosen []uint64) error {
	log, err := s.jd.Log(ctx, ref.Project.JigdProject, 0, 0, revertManyRecent)
	if err != nil {
		return err
	}
	listed := map[uint64]bool{}
	for _, rec := range log.Records {
		row := vrevision.VariosRecent{Tx: rec.Tx, Agent: rec.Agent, Motive: rec.ListedMotive(), Checked: slices.Contains(chosen, rec.Tx),
			First: rec.Parent == 0 || rec.Kind.Type == "import" || rec.Kind.Type == "origin"}
		switch {
		case rec.RevertedBy != nil:
			row.Note = textos.RevisionPropuestasRevertidoEn.T(ctx, vbase.Txs(*rec.RevertedBy))
		case rec.Kind.Type == "revert" && rec.Kind.Of != nil:
			row.Note = textos.RevisionPropuestasReversionDe.T(ctx, vbase.Txs(*rec.Kind.Of))
		}
		listed[rec.Tx] = !row.First
		vm.Recent = append(vm.Recent, row)
	}
	motives := make([]*string, len(vm.Recent))
	for i := range vm.Recent {
		motives[i] = &vm.Recent[i].Motive
	}
	s.titleMotives(ctx, ref.Project.ID, motives...)
	var rest []uint64
	for _, tx := range chosen {
		if !listed[tx] {
			rest = append(rest, tx)
		}
	}
	if len(rest) > 0 {
		vm.Text = revert.FormatSelection(rest)
	}
	return nil
}

// revertManyShow pinta la selección escrita y, si vale, lo que pasaría. alert y reason son de un envío anterior.
func (s *Server) revertManyShow(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User, written string, status int, reason, alert string) {
	ctx := r.Context()
	vm, err := s.revertManyPage(ctx, ref, u)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm.Reason, vm.Alert = reason, alert
	var chosen []uint64
	var batch *revert.Batch
	if strings.TrimSpace(written) != "" {
		chosen, err = revert.ParseSelection(written)
		if err == nil {
			var b revert.Batch
			if b, err = s.reverter().PreviewMany(ctx, ref.Project, chosen, u); err == nil {
				batch = &b
			}
		}
		if err != nil {
			e := revert.Explain(err)
			if e == nil {
				s.revertFail(w, r, err)
				return
			}
			status, vm.Alert, vm.Text = e.Status, e.MsgIn(ctx), written
		}
	}
	if batch != nil {
		vm.Steps = s.revertManySteps(ctx, ref, *batch)
		vm.Blocker, vm.Ready, vm.Seen = batch.BlockerIn(ctx), batch.Ready(), batch.Seen()
		vm.Deletes = batch.Deletes()
		vm.Selection = revert.FormatSelection(chosen)
		add := slices.Clone(chosen)
		for _, st := range batch.Steps {
			for _, z := range st.Zones {
				if !slices.Contains(vm.Zones, z) {
					vm.Zones = append(vm.Zones, z)
				}
			}
			if st.State != revert.StepRevert || (len(st.Clashes) == 0 && len(st.Unknown) == 0) {
				continue
			}
			for _, l := range st.Later {
				if !slices.Contains(add, l.Tx) {
					add, vm.With = append(add, l.Tx), append(vm.With, l.Tx)
				}
			}
		}
		slices.Sort(vm.With)
		if len(vm.With) > 0 && len(add) <= revert.MaxBatch {
			vm.AddAll = vrevision.RevertManyLink(ref.Base(), add)
		}
	}
	text := vm.Text
	if err := s.revertManyRecentList(ctx, ref, &vm, chosen); err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if batch == nil && text != "" { // lo que no se entendió se queda como se escribió
		vm.Text = text
	}
	s.render(w, r, status, vrevision.RevertManyView(vm))
}

func (s *Server) revertManyAccess(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) bool {
	switch {
	case u == nil:
		s.toLogin(w, r)
	case !s.can(r.Context(), u, authz.ProjectLand, ref):
		s.deny(w, r, ref)
	case ref.Project.ArchivedAt.Valid:
		s.fail(w, r, http.StatusForbidden, textos.RevisionPropuestasProyectoEstaArchivado.T(r.Context()), textos.RevisionPropuestasArchivadoSoloLectura.T(r.Context()))
	case s.otroTronco(r, ref.Project) != "":
		s.fail(w, r, http.StatusNotFound, textos.RevisionPropuestasRevertirSoloPrincipal.T(r.Context()), textos.RevisionPropuestasRevertirEnOtroTronco.T(r.Context()))
	default:
		return true
	}
	return false
}

func (s *Server) revertManyOpen(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if !s.revertManyAccess(w, r, ref, u) {
		return
	}
	q := r.URL.Query()
	written := strings.TrimSpace(strings.Join(append(q["tx"], q.Get("cambios")), " "))
	if written != "" {
		if _, view := s.edicion.limiters(); !view.allow(u.ID.String()) {
			s.fail(w, r, http.StatusTooManyRequests, textos.RevisionPropuestasDemasiadasVistasPrevias.T(r.Context()), overRate(w, r, view, u.ID.String(), vcodigo.EditViews))
			return
		}
	}
	s.revertManyShow(w, r, ref, *u, written, http.StatusOK, "", "")
}

func (s *Server) revertManyPost(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	ctx := r.Context()
	if !s.revertManyAccess(w, r, ref, &u) {
		return
	}
	written := r.PostFormValue("cambios")
	reason := strings.TrimSpace(r.PostFormValue("motivo"))
	chosen, err := revert.ParseSelection(written)
	if err != nil {
		s.revertManyShow(w, r, ref, u, written, http.StatusUnprocessableEntity, reason, "")
		return
	}
	if msg := revert.CheckReasonIn(ctx, reason); msg != "" {
		s.revertManyShow(w, r, ref, u, written, http.StatusUnprocessableEntity, reason, msg)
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
		s.revertManyShow(w, r, ref, u, written, http.StatusForbidden, reason, shut.Motivo)
		return
	}
	save, _ := s.edicion.limiters()
	ip := clientIP(r)
	batch, err := s.reverter().ApplyMany(ctx, ref.Project, u, revert.ManyInput{
		Txs: chosen, Reason: reason, Key: r.PostFormValue("envio"), Seen: r.PostFormValue("visto"),
		AllowMassDelete: r.PostFormValue("borrado") == "si", // solo lo manda el formulario que enseñó la lista
		Charge:          func() bool { return save.allow(u.ID.String()) },
		Done: func(st revert.Step) {
			detail := map[string]any{"reverts": st.Tx, "proyecto": ref.Project.Slug, "lote": len(chosen)}
			if st.State == revert.StepPending {
				detail["pending"], detail["approval"] = true, st.Approval
			} else {
				detail["tx"] = st.New
			}
			s.audit.Log(context.WithoutCancel(ctx), audit.Event{OrgID: &ref.Org.ID, Action: "code.revert", ResourceKind: "project", ResourceID: ref.Project.ID.String(), Detail: detail, IP: ip}.By(authz.ActorOf(u)))
			s.forgetReverted(ref.Project, st.Tx)
		},
	})
	if err != nil {
		e := revert.Explain(err)
		if e == nil {
			s.logErr(r, err)
			s.revertFail(w, r, err)
			return
		}
		msg := e.MsgIn(ctx)
		var mass *revert.MassDeleteError
		if errors.As(err, &mass) {
			msg = textos.RevisionPropuestasReversionBorraMucho.T(ctx)
		}
		s.revertManyShow(w, r, ref, u, written, e.Status, reason, msg)
		return
	}
	pg, err := s.projectPage(ctx, ref, &u, "tronco", textos.RevisionPropuestasResultadoDeRevertir.T(ctx),
		vbase.Crumb{Label: textos.ComunTronco.T(ctx), Href: ref.Base() + "/tronco"}, vbase.Crumb{Label: textos.RevisionPropuestasRevertirVarios.T(ctx)})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm := vrevision.VariosDoneVM{Page: pg, Steps: s.revertManySteps(ctx, ref, batch), Reverted: batch.Count(revert.StepReverted), Pending: batch.Count(revert.StepPending),
		Left:          batch.Count(revert.StepFailed) + batch.Count(revert.StepNotTried) + batch.Count(revert.StepWaiting),
		ApprovalsHref: ref.Base() + "/aprobaciones", TroncoHref: ref.Base() + "/tronco"}
	if vm.Left > 0 {
		vm.AgainHref = vrevision.RevertManyLink(ref.Base(), chosen)
	}
	status := http.StatusOK
	if vm.Reverted == 0 && vm.Pending == 0 && vm.Left > 0 {
		status = http.StatusConflict
	}
	s.render(w, r, status, vrevision.RevertManyDonePage(vm))
}
