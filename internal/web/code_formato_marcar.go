package web

// Marcar un cambio como de solo formato desde su página, o quitarlo, sin escribir `.jighub/autoria-ignorar` a mano
// (internal/escritura/formato.go). La lista entra como cualquier otro cambio: al tronco o como propuesta.

import (
	"context"
	"errors"
	"net/http"

	"jighub/internal/authz"
	"jighub/internal/blame"
	"jighub/internal/escritura"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/quota"
	"jighub/internal/store"
)

func init() {
	auditLabels["code.format_only"] = "Cambió la lista de solo formato"
}

func (s *Server) registerFormatoMarcar(p *http.ServeMux) {
	const b = "/{org}/{proj}/cambio/{tx}/formato"
	p.HandleFunc("GET "+b, s.project(s.formatOpen))
	p.HandleFunc("POST "+b, s.project(s.writer(authz.ProjectPropose, s.formatPost)))
}

// formatHref es el botón «Solo formato» de la página de @tx; vacío para quien no entra cambios.
func (s *Server) formatHref(r *http.Request, ref ProjectRef, u *store.User, tx uint64) string {
	if u == nil || tx == 0 || ref.Project.ArchivedAt.Valid || !s.can(r.Context(), u, authz.ProjectLand, ref) || s.otroTronco(r, ref.Project) != "" {
		return ""
	}
	return txHref(ref.Base(), tx) + "/formato"
}

// FormatMarkVM es la página que apunta @Tx en la lista o lo quita.
type FormatMarkVM struct {
	Page
	Tx                 uint64
	Motive             string // el de @Tx
	Action, CancelHref string
	Listed             bool
	Direct             bool
	Alert              string
}

// formatView comprueba que @tx existe y lee la punta, la lista y el motivo de @tx. Si ya respondió, ok es false.
func (s *Server) formatView(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) (vm FormatMarkVM, tip uint64, ok bool) {
	ctx := r.Context()
	tx, good := parseTx(r)
	if !good {
		s.notFound(w, r)
		return
	}
	tip, err := s.editTip(ctx, ref.Project)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if tx > tip {
		s.notFound(w, r)
		return
	}
	ignored, err := blame.ReadIgnored(ctx, s.jd, ref.Project.JigdProject, tip)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	page, err := s.jd.LogQuery(ctx, ref.Project.JigdProject, jigd.LogQuery{To: tx, Limit: 1})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	base := txHref(ref.Base(), tx)
	pg, err := s.projectPage(ctx, ref, &u, "tronco", "Solo formato "+at(tx),
		Crumb{Label: "Tronco", Href: ref.Base() + "/tronco"}, Crumb{Label: at(tx), Href: base}, Crumb{Label: "Solo formato"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm = FormatMarkVM{Page: pg, Tx: tx, Action: base + "/formato", CancelHref: base, Listed: ignored[tx], Direct: s.canDirect(ctx, &u, ref)}
	if len(page.Records) == 1 && page.Records[0].Tx == tx {
		vm.Motive = page.Records[0].Motive
		s.titleMotives(ctx, ref.Project.ID, &vm.Motive)
	}
	return vm, tip, true
}

func (s *Server) formatOpen(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if !s.editGate(w, r, ref, u) {
		return
	}
	if vm, _, ok := s.formatView(w, r, ref, *u); ok {
		s.render(w, r, http.StatusOK, formatMarkPage(vm))
	}
}

func (s *Server) formatPost(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	if !s.editGate(w, r, ref, &u) {
		return
	}
	vm, tip, ok := s.formatView(w, r, ref, u)
	if !ok {
		return
	}
	ctx := r.Context()
	again := func(status int, msg string) {
		vm.Alert = msg
		s.render(w, r, status, formatMarkPage(vm))
	}
	// Lo que se pidió, no lo contrario de lo que hay ahora: repetido, dice que ya estaba.
	on := r.PostFormValue("accion") != "quitar"
	change, err := escritura.FormatList(ctx, s.jd, ref.Project.JigdProject, tip, vm.Tx, on)
	var no *escritura.Refusal
	switch {
	case errors.As(err, &no):
		again(no.Status, no.Msg)
		return
	case err != nil:
		s.jigdFail(w, r, err)
		return
	}
	lim, err := s.restoreLimits(ctx, vm.Direct)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	req := escritura.Request{Base: tip, Motive: escritura.FormatMotive(vm.Tx, on), Changes: []escritura.Change{change},
		Task: "Lista de cambios de solo formato", Origin: "Marcado desde la web de jighub."}
	res, err := s.saveRequest(ctx, ref, u, req, lim, vm.Direct)
	if err != nil {
		var full *quota.Exceeded
		switch {
		case errors.As(err, &no):
			again(no.Status, no.Msg)
		case errors.As(err, &full):
			again(http.StatusRequestEntityTooLarge, "No se escribió nada: "+full.Error()+".")
		default:
			if status, msg, ok := s.writeProblem(w, r, ref, u, err); ok {
				again(status, msg)
				return
			}
			s.logErr(r, err)
			s.jigdFail(w, r, err)
		}
		return
	}
	out := editOutcome{Tx: res.Tx, Pending: res.Pending, Approval: res.Approval, Proposal: res.Proposal, SinCheck: res.CheckSkipped}
	s.webChangeDone(w, r, ref, u, out, webChange{Action: "code.format_only", What: req.Motive,
		Detail: map[string]any{"tx_listed": vm.Tx, "listed": on}, Flash: "edit-entro"})
}

// saveRequest entra un envío al tronco o lo deja como propuesta.
func (s *Server) saveRequest(ctx context.Context, ref ProjectRef, u store.User, req escritura.Request, lim escritura.Limits, direct bool) (escritura.Result, error) {
	if err := req.Check(lim); err != nil {
		return escritura.Result{}, err
	}
	svc := escritura.Service{JD: s.jd, Q: s.q, Space: s.space, Props: s.props}
	if direct {
		return svc.Land(ctx, ref.Project, u, req, "")
	}
	return svc.Propose(ctx, ref.Project, u, req, proposals.Input{})
}
