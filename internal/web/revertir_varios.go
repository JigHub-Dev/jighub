package web

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/revert"
	"jighub/internal/store"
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
func (s *Server) revertManyHref(r *http.Request, ref ProjectRef, u *store.User) string {
	if u == nil || ref.Project.ArchivedAt.Valid || !s.can(r.Context(), u, authz.ProjectLand, ref) || s.otroTronco(r, ref.Project) != "" {
		return ""
	}
	return ref.Base() + "/revertir-varios"
}

func revertManyLink(base string, txs []uint64) string {
	if len(txs) == 0 {
		return base + "/revertir-varios"
	}
	return base + "/revertir-varios?cambios=" + qs(revert.FormatSelection(txs))
}

// VariosRecent es un cambio que se ofrece para marcar.
type VariosRecent struct {
	Tx            uint64
	Agent, Motive string
	Note          string // «revertido en @9», «reversión de @4»
	Checked       bool
	First         bool // el primer cambio no se revierte
}

// VariosStep es un @N del lote tal como se pinta.
type VariosStep struct {
	revert.Step
	Href, NewHref string
	Remove        string // la vista previa sin este
}

// RevertManyVM es la página de elegir, ver y confirmar.
type RevertManyVM struct {
	Page
	Project, Action, CancelHref string
	Text                        string // lo escrito: lo elegido que no está en la lista
	Recent                      []VariosRecent
	Alert                       string
	Steps                       []VariosStep
	Blocker                     string
	Ready                       int
	Selection                   string // la selección normalizada que se confirma
	With                        []uint64
	AddAll                      string // la selección más todo lo posterior que choca o no se sabe
	Zones                       []string
	Reason, Key, Seen           string
}

// VariosDoneVM es lo que pasó al confirmar.
type VariosDoneVM struct {
	Page
	Steps                                []VariosStep
	Reverted, Pending, Left              int
	AgainHref, ApprovalsHref, TroncoHref string
}

func (s *Server) revertManySteps(ctx context.Context, ref ProjectRef, b revert.Batch) []VariosStep {
	all := make([]uint64, len(b.Steps))
	for i, st := range b.Steps {
		all[i] = st.Tx
	}
	out := make([]VariosStep, len(b.Steps))
	var motives []*string
	for i, st := range b.Steps {
		out[i] = VariosStep{Step: st, Href: txHref(ref.Base(), st.Tx),
			Remove: revertManyLink(ref.Base(), slices.DeleteFunc(slices.Clone(all), func(tx uint64) bool { return tx == st.Tx }))}
		if st.New != 0 {
			out[i].NewHref = txHref(ref.Base(), st.New)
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

func (s *Server) revertManyPage(ctx context.Context, ref ProjectRef, u store.User) (RevertManyVM, error) {
	pg, err := s.projectPage(ctx, ref, &u, "tronco", "Revertir varios cambios",
		Crumb{Label: "Tronco", Href: ref.Base() + "/tronco"}, Crumb{Label: "Revertir varios"})
	if err != nil {
		return RevertManyVM{}, err
	}
	return RevertManyVM{Page: pg, Project: ref.Base(), Action: ref.Base() + "/revertir-varios", CancelHref: ref.Base() + "/tronco", Key: rand.Text()}, nil
}

// revertManyRecentList llena la lista para marcar; lo elegido que no está en ella va al campo de texto.
func (s *Server) revertManyRecentList(ctx context.Context, ref ProjectRef, vm *RevertManyVM, chosen []uint64) error {
	log, err := s.jd.Log(ctx, ref.Project.JigdProject, 0, 0, revertManyRecent)
	if err != nil {
		return err
	}
	listed := map[uint64]bool{}
	for _, rec := range log.Records {
		row := VariosRecent{Tx: rec.Tx, Agent: rec.Agent, Motive: rec.Motive, Checked: slices.Contains(chosen, rec.Tx),
			First: rec.Parent == 0 || rec.Kind.Type == "import" || rec.Kind.Type == "origin"}
		switch {
		case rec.RevertedBy != nil:
			row.Note = "revertido en " + txs(*rec.RevertedBy)
		case rec.Kind.Type == "revert" && rec.Kind.Of != nil:
			row.Note = "reversión de " + txs(*rec.Kind.Of)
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
func (s *Server) revertManyShow(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User, written string, status int, reason, alert string) {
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
			status, vm.Alert, vm.Text = e.Status, e.Msg, written
		}
	}
	if batch != nil {
		vm.Steps = s.revertManySteps(ctx, ref, *batch)
		vm.Blocker, vm.Ready, vm.Seen = batch.Blocker(), batch.Ready(), batch.Seen()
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
			vm.AddAll = revertManyLink(ref.Base(), add)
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
	s.render(w, r, status, revertManyView(vm))
}

func (s *Server) revertManyAccess(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) bool {
	switch {
	case u == nil:
		s.toLogin(w, r)
	case !s.can(r.Context(), u, authz.ProjectLand, ref):
		s.deny(w, r, ref)
	case ref.Project.ArchivedAt.Valid:
		s.fail(w, r, http.StatusForbidden, "Este proyecto está archivado", "Un proyecto archivado es de solo lectura. Quien es dueño puede reabrirlo en Ajustes → Avanzado.")
	case s.otroTronco(r, ref.Project) != "":
		s.fail(w, r, http.StatusNotFound, "Revertir solo cubre principal", "En otro tronco se revierte con jig.")
	default:
		return true
	}
	return false
}

func (s *Server) revertManyOpen(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if !s.revertManyAccess(w, r, ref, u) {
		return
	}
	q := r.URL.Query()
	written := strings.TrimSpace(strings.Join(append(q["tx"], q.Get("cambios")), " "))
	if written != "" {
		if _, view := s.edicion.limiters(); !view.allow(u.ID.String()) {
			s.fail(w, r, http.StatusTooManyRequests, "Demasiadas vistas previas seguidas", overRate(w, r, view, u.ID.String(), editViews))
			return
		}
	}
	s.revertManyShow(w, r, ref, *u, written, http.StatusOK, "", "")
}

func (s *Server) revertManyPost(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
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
	if msg := revert.CheckReason(reason); msg != "" {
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
		Charge: func() bool { return save.allow(u.ID.String()) },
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
		s.revertManyShow(w, r, ref, u, written, e.Status, reason, e.Msg)
		return
	}
	pg, err := s.projectPage(ctx, ref, &u, "tronco", "Resultado de revertir",
		Crumb{Label: "Tronco", Href: ref.Base() + "/tronco"}, Crumb{Label: "Revertir varios"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm := VariosDoneVM{Page: pg, Steps: s.revertManySteps(ctx, ref, batch), Reverted: batch.Count(revert.StepReverted), Pending: batch.Count(revert.StepPending),
		Left:          batch.Count(revert.StepFailed) + batch.Count(revert.StepNotTried) + batch.Count(revert.StepWaiting),
		ApprovalsHref: ref.Base() + "/aprobaciones", TroncoHref: ref.Base() + "/tronco"}
	if vm.Left > 0 {
		vm.AgainHref = revertManyLink(ref.Base(), chosen)
	}
	status := http.StatusOK
	if vm.Reverted == 0 && vm.Pending == 0 && vm.Left > 0 {
		status = http.StatusConflict
	}
	s.render(w, r, status, revertManyDonePage(vm))
}

// variosFileOp dice qué le pasa a un archivo al revertir lo que hizo el cambio.
func variosFileOp(op string) string {
	switch op {
	case "add":
		return "se borra"
	case "delete":
		return "vuelve"
	}
	return "vuelve a como estaba"
}

// variosState es la marca de un @N en la vista previa y en el resultado.
func variosState(st VariosStep, done bool) (label, tone string) {
	switch st.State {
	case revert.StepRevert:
		switch {
		case len(st.Clashes) > 0:
			return "choca", "peligro"
		case st.Waits != 0:
			return "esperará a " + txs(st.Waits), "aviso"
		case len(st.Unknown) > 0:
			return "no se sabe si choca", "aviso"
		case len(st.Zones) > 0:
			return "quedará por aprobar", "aviso"
		}
		return "entra limpio", "ok"
	case revert.StepAlready:
		return "ya estaba revertido", "neutro"
	case revert.StepCancels:
		return "se anulan", "neutro"
	case revert.StepPending:
		return "espera aprobación", "aviso"
	case revert.StepRefused:
		return "no se puede", "peligro"
	case revert.StepReverted:
		return "revertido", "ok"
	case revert.StepFailed:
		return "no entró", "peligro"
	case revert.StepWaiting:
		return "sin intentar", "aviso"
	}
	if done {
		return "sin intentar", "aviso"
	}
	return st.State, "neutro"
}

// variosNote explica la marca en una frase.
func variosNote(st VariosStep, done bool) string {
	switch st.State {
	case revert.StepRevert:
		var out []string
		if len(st.Shared) > 0 {
			out = append(out, "Comparte archivos con "+variosList(st.Shared)+", que se revierten antes.")
		}
		if len(st.Unknown) > 0 {
			out = append(out, "Sobre "+strings.Join(st.Unknown, ", ")+" jig no puede decir si chocará hasta que esos estén revertidos, porque también lo tocaron cambios que no has elegido. Si choca, el lote se para aquí.")
		}
		if st.Waits != 0 {
			out = append(out, "No se intentará mientras "+txs(st.Waits)+" espere una aprobación.")
		}
		return strings.Join(out, " ")
	case revert.StepAlready:
		if st.By != 0 {
			return "Lo revirtió " + txs(st.By) + ". No se vuelve a tocar."
		}
		return "El tronco ya no tiene lo que puso. No se toca."
	case revert.StepCancels:
		return "Con " + txs(st.By) + " se anulan: uno revirtió al otro. No se toca ninguno."
	case revert.StepPending:
		if done {
			return "Toca una zona protegida y quedó esperando una aprobación" + pendingId(st.Approval) + ". Todavía no está revertido."
		}
		return "Su reversión ya espera una aprobación" + pendingId(st.Approval) + "."
	case revert.StepWaiting:
		return "Comparte archivos con " + txs(st.By) + ", que espera una aprobación."
	case revert.StepNotTried:
		if st.Note != "" {
			return st.Note
		}
		return "El lote se paró en " + txs(st.By) + "."
	}
	return st.Note
}

func variosList(list []uint64) string {
	parts := make([]string, len(list))
	for i, tx := range list {
		parts[i] = txs(tx)
	}
	return strings.Join(parts, ", ")
}

// variosSummary es la frase de arriba del resultado.
func variosSummary(vm VariosDoneVM) string {
	out := []string{plural(vm.Reverted, "cambio revertido", "cambios revertidos")}
	if vm.Pending > 0 {
		out = append(out, strconv.Itoa(vm.Pending)+" esperando aprobación")
	}
	if vm.Left > 0 {
		out = append(out, strconv.Itoa(vm.Left)+" sin revertir")
	}
	return fmt.Sprintf("%s.", strings.Join(out, ", "))
}
