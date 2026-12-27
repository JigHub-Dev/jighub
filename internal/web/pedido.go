package web

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/revert"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vrevision"
)

// El pedido en la web: el de un issue con sus sub-issues (/pedido/{número}) y el que nace solo de una conversación
// (/pedido-auto/{primer @N}). No hay reglas nuevas: el pedido es de internal/issues, las filas son las del tronco y deshacerlo
// es de internal/revert.

// pedidoMax son las filas que la página enseña.
const pedidoMax = trunkPageSize

func (s *Server) registerPedido(p *http.ServeMux) {
	for kind, path := range map[string]string{revert.SourceIssue: "/{org}/{proj}/pedido/{n}", revert.SourceAuto: "/{org}/{proj}/pedido-auto/{n}"} {
		p.HandleFunc("GET "+path, s.visitorTurn(s.project(s.pedidoPage(kind))))
		p.HandleFunc("POST "+path+"/visto", s.project(s.pedidoSeen(kind)))
		p.HandleFunc("GET "+path+"/deshacer", s.project(s.pedidoUndoPreview(kind)))
		p.HandleFunc("POST "+path+"/deshacer", s.project(s.writer(authz.ProjectPropose, s.pedidoUndo(kind))))
	}
	const undo = "/{org}/{proj}/deshacer/{id}"
	p.HandleFunc("GET "+undo, s.project(s.undoProgress))
	p.HandleFunc("POST "+undo+"/seguir", s.project(s.writer(authz.ProjectPropose, s.undoContinue)))
}

// pedidoWeb es un pedido de cualquiera de las dos clases.
type pedidoWeb struct {
	ref, href, titulo, miga string
	changes                 []issues.PedidoChange
	tasks                   []vrevision.PedidoTarea
	member, truncated       bool
	left                    func(context.Context) ([]issues.LeftFile, error) // lo que dejaron los agentes
}

var errNoPedido = errors.New("no hay ese pedido")

// pedidoFind lee el pedido que ref nombra, con lo que quien mira puede ver y lo que dio por visto. El automático es de miembros.
func (s *Server) pedidoFind(ctx context.Context, pr vbase.ProjectRef, u *store.User, kind, ref string) (pedidoWeb, error) {
	q := pedidoWeb{ref: ref, member: s.isMember(ctx, pr.Project, u)}
	viewer := uuid.Nil
	if u != nil {
		viewer = u.ID
	}
	n, err := strconv.ParseUint(ref, 10, 31)
	if err != nil || n == 0 {
		return q, errNoPedido
	}
	if kind == revert.SourceAuto {
		if !q.member {
			return q, errNoPedido
		}
		got, err := s.issues.AutoRequests(ctx, convProject(pr), viewer)
		if err != nil {
			return q, err
		}
		i := slices.IndexFunc(got.Requests, func(a issues.AutoRequest) bool { return a.ID == n })
		if i < 0 {
			return q, errNoPedido
		}
		a := got.Requests[i]
		q.href = pr.Base() + "/pedido-auto/" + ref
		q.titulo, q.miga = cmp.Or(a.Title, textos.PedidoSinTitulo.T(ctx)), textos.PedidoMiga.T(ctx, "@"+ref)
		q.changes = a.Changes
		q.left = func(ctx context.Context) ([]issues.LeftFile, error) {
			txs := make([]int64, 0, len(a.Changes))
			for _, c := range a.Changes {
				txs = append(txs, int64(c.Tx))
			}
			return s.issues.LeftOnChanges(ctx, convProject(pr), txs)
		}
		seen := map[string]bool{a.Title: true}
		for _, c := range a.Changes {
			if c.Task != "" && !seen[c.Task] {
				seen[c.Task] = true
				q.tasks = append(q.tasks, vrevision.PedidoTarea{Titulo: c.Task})
			}
		}
		return q, nil
	}
	if pr.Project.IssuesOff {
		return q, errNoPedido
	}
	x, err := s.issues.Pedido(ctx, convProject(pr), int(n), viewer)
	if errors.Is(err, issues.ErrNotFound) {
		return q, errNoPedido
	} else if err != nil {
		return q, err
	}
	q.href, q.titulo, q.miga = pr.Base()+"/pedido/"+ref, x.Root.Title, textos.PedidoMiga.T(ctx, "#"+ref)
	q.changes, q.truncated = x.Changes, x.Truncated
	q.left = func(ctx context.Context) ([]issues.LeftFile, error) {
		return s.issues.LeftOf(ctx, convProject(pr), int(n), x.PedidoChanges)
	}
	for _, t := range x.Tasks {
		if t.ProjectID == pr.Project.ID && t.Number == int(n) { // el título ya está arriba
			continue
		}
		q.tasks = append(q.tasks, vrevision.PedidoTarea{Titulo: t.Title, Estado: t.State,
			Href: "/" + pr.Org.Slug + "/" + cmp.Or(t.Project, pr.Project.Slug) + "/issues/" + strconv.Itoa(t.Number)})
	}
	return q, nil
}

// pedidoOf es pedidoFind para una petición; si no lo hay, ya respondió.
func (s *Server) pedidoOf(w http.ResponseWriter, r *http.Request, pr vbase.ProjectRef, u *store.User, kind string) (pedidoWeb, bool) {
	q, err := s.pedidoFind(r.Context(), pr, u, kind, r.PathValue("n"))
	switch {
	case errors.Is(err, errNoPedido):
		s.notFound(w, r)
	case err != nil:
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.PedidoNoLeimos.T(r.Context()), "")
	}
	return q, err == nil
}

// trunkRowsOf son las filas del tronco de esos @N, de la más nueva a la más vieja.
func (s *Server) trunkRowsOf(ctx context.Context, p store.Project, txs []int64) ([]vbase.TrunkRow, error) {
	if len(txs) == 0 {
		return nil, nil
	}
	st, err := s.loadStatus(ctx, p)
	if err != nil {
		return nil, err
	}
	page, err := s.loadTrunkOnly(ctx, p, st, 0, "", txs)
	return page.Rows, err
}

func (s *Server) pedidoVM(ctx context.Context, pr vbase.ProjectRef, q pedidoWeb) vrevision.PedidoVM {
	base := pr.Base()
	vm := vrevision.PedidoVM{Titulo: q.titulo, Proyecto: pr.Org.Slug + "/" + pr.Project.Slug, ProyectoHref: base,
		Cambios: len(q.changes), Cortado: q.truncated, Tareas: q.tasks}
	agents := map[string]int{}
	var order []string
	var own []issues.PedidoChange
	for _, c := range q.changes {
		if agents[c.Agent] == 0 {
			order = append(order, c.Agent)
		}
		agents[c.Agent]++
		if c.At.After(vm.Hasta) {
			vm.Hasta = c.At
		}
		if c.RevertedBy != 0 {
			vm.Revertidos++
		}
		if q.member && !c.Seen {
			vm.SinVer++
		}
		if c.Project.ID == pr.Project.ID {
			own = append(own, c)
		} else {
			tx := "@" + strconv.FormatUint(c.Tx, 10)
			vm.Otros = append(vm.Otros, vrevision.PedidoOtro{Donde: c.Project.Slug + " " + tx, Motivo: c.Motive,
				Href: "/" + pr.Org.Slug + "/" + c.Project.Slug + "/cambio/" + strconv.FormatUint(c.Tx, 10)})
		}
	}
	for _, a := range order {
		vm.Agentes = append(vm.Agentes, vrevision.PedidoAgente{Nombre: a, Cambios: agents[a]})
	}
	slices.SortFunc(own, func(a, b issues.PedidoChange) int { return cmp.Compare(b.Tx, a.Tx) })
	txs := make([]int64, 0, min(len(own), pedidoMax))
	for _, c := range own[:min(len(own), pedidoMax)] {
		txs = append(txs, int64(c.Tx))
	}
	vm.Mas = len(own) - len(txs)
	rows, err := s.trunkRowsOf(ctx, pr.Project, txs)
	if err != nil {
		slog.WarnContext(ctx, "pedido: filas del tronco", "proyecto", pr.Project.Slug, "error", err)
		return vm
	}
	s.pedidoDebiles(ctx, pr, own[:len(txs)], &vm)
	vm.Filas = vbase.TrunkRows(base, rows, vbase.TrunkExtra{})
	passed := 0
	for i, row := range rows {
		vm.Archivos += row.Files
		vm.Filas[i].Calm = true
		switch row.State.Kind {
		case "sin-probar":
			vm.SinProbar++
		case "probado":
			passed++
		}
	}
	// «Probado» solo si están todos a la vista y ninguno de los que siguen puestos se quedó sin pasar.
	vm.Probado = passed > 0 && vm.Mas == 0 && len(vm.Otros) == 0 && passed == len(own)-vm.Revertidos
	return vm
}

func (s *Server) pedidoPage(kind string) func(http.ResponseWriter, *http.Request, vbase.ProjectRef, *store.User) {
	return func(w http.ResponseWriter, r *http.Request, pr vbase.ProjectRef, u *store.User) {
		ctx := r.Context()
		if kind == revert.SourceAuto && u == nil {
			s.toLogin(w, r)
			return
		}
		q, ok := s.pedidoOf(w, r, pr, u, kind)
		if !ok {
			return
		}
		vm := s.pedidoVM(ctx, pr, q)
		anchor := issues.LeftRef{}
		if n, err := strconv.ParseUint(q.ref, 10, 31); err == nil && kind == revert.SourceAuto {
			anchor.Change = n
		} else if err == nil {
			anchor.Issue = int(n)
		}
		proof, shown := s.pedidoProof(ctx, convProject(pr), anchor)
		vm.Prueba = proof
		if files, err := q.left(ctx); err != nil {
			s.logErr(r, err) // la página sale igual, sin lo dejado
		} else if vm.Dejado, err = s.pedidoLeft(ctx, convProject(pr), slices.DeleteFunc(files, func(f issues.LeftFile) bool { return shown[f.ID] })); err != nil {
			s.logErr(r, err)
		}
		vm.Page = s.lite(w, r, pr, u, "tronco", q.titulo, vbase.Crumb{Label: q.miga})
		if q.member && u != nil {
			vm.Visto = q.href + "/visto"
		}
		// El botón de deshacer lo ven los mismos que el de revertir varios, y solo si queda algo puesto aquí.
		if s.revertManyHref(r, pr, u) != "" && slices.ContainsFunc(q.changes, func(c issues.PedidoChange) bool {
			return c.Project.ID == pr.Project.ID && c.RevertedBy == 0
		}) {
			vm.Deshacer = q.href + "/deshacer"
		}
		s.render(w, r, http.StatusOK, vrevision.PedidoView(vm))
	}
}

func (s *Server) pedidoSeen(kind string) func(http.ResponseWriter, *http.Request, vbase.ProjectRef, *store.User) {
	return func(w http.ResponseWriter, r *http.Request, pr vbase.ProjectRef, u *store.User) {
		if u == nil {
			s.toLogin(w, r)
			return
		}
		q, ok := s.pedidoOf(w, r, pr, u, kind)
		if !ok {
			return
		}
		if !q.member {
			s.deny(w, r, pr)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		s.finish(w, r, q.href, s.issues.MarkChangesSeen(ctx, u.ID, q.changes), textos.PedidoMarcadoVisto.T(ctx))
	}
}

func (s *Server) undoSource(pr vbase.ProjectRef, kind, ref string) revert.Source {
	return revert.Source{Kind: kind, Ref: ref, Issues: s.issues, Project: convProject(pr)}
}

// pedidoUndoShow enseña qué haría deshacer el pedido. alert y motive son de un envío que no pasó.
func (s *Server) pedidoUndoShow(w http.ResponseWriter, r *http.Request, pr vbase.ProjectRef, u store.User, q pedidoWeb, kind string, status int, motive, alert string) {
	ctx := r.Context()
	v, err := s.reverter().Survey(ctx, pr.Project, u, s.undoSource(pr, kind, q.ref), nil)
	if err != nil {
		s.logErr(r, err)
		s.revertFail(w, r, err)
		return
	}
	if v.Open != nil && v.Open.State(time.Now()) == revert.UndoRunning {
		http.Redirect(w, r, pr.Base()+"/deshacer/"+v.Open.Row.ID.String(), http.StatusSeeOther)
		return
	}
	vm := vrevision.PedidoEnsayoVM{Titulo: q.titulo, Proyecto: pr.Base(), Volver: q.href, Accion: q.href + "/deshacer",
		Pasos: s.revertManySteps(ctx, pr, v.Batch), Visto: v.Seen(), Motivo: motive, Alerta: alert, Borra: v.Batch.Deletes(),
		Quedan: v.Batch.Ready()}
	for i := range vm.Pasos {
		vm.Pasos[i].Remove = ""
	}
	if vm.Quedan > 0 || v.Open != nil {
		vm.Bloqueo = v.Blocker()
		if vm.Bloqueo != "" {
			vm.Bloqueo = v.Batch.BlockerIn(ctx)
		}
	}
	if len(v.Shared) > 0 {
		vm.Compartidos = revert.FormatSelection(v.Shared)
	}
	for _, e := range v.Outside {
		if !conv.CanRead(ctx, pr.Project.ID, e.Project) {
			continue
		}
		other, err := s.q.ProjectByID(ctx, e.Project)
		if err != nil {
			continue
		}
		for _, tx := range slices.Sorted(slices.Values(e.Txs)) {
			n := strconv.FormatUint(tx, 10)
			vm.Fuera = append(vm.Fuera, vrevision.PedidoOtro{Donde: other.Slug + " @" + n, Href: "/" + pr.Org.Slug + "/" + other.Slug + "/cambio/" + n})
		}
	}
	vm.Page = s.lite(w, r, pr, &u, "tronco", textos.PedidoDeshacerTitulo.T(ctx), vbase.Crumb{Label: q.miga, Href: q.href}, vbase.Crumb{Label: textos.PedidoDeshacer.T(ctx)})
	s.render(w, r, status, vrevision.PedidoEnsayoView(vm))
}

func (s *Server) pedidoUndoPreview(kind string) func(http.ResponseWriter, *http.Request, vbase.ProjectRef, *store.User) {
	return func(w http.ResponseWriter, r *http.Request, pr vbase.ProjectRef, u *store.User) {
		if !s.revertManyAccess(w, r, pr, u) {
			return
		}
		q, ok := s.pedidoOf(w, r, pr, u, kind)
		if !ok {
			return
		}
		if _, view := s.edicion.limiters(); !view.allow(u.ID.String()) {
			s.fail(w, r, http.StatusTooManyRequests, textos.RevisionPropuestasDemasiadasVistasPrevias.T(r.Context()), "")
			return
		}
		s.pedidoUndoShow(w, r, pr, *u, q, kind, http.StatusOK, "", "")
	}
}

// undoGate son los frenos de entrada: revertir no pasa por la guardia de `land`, se pregunta aquí. Devuelve por qué no se
// puede; vacío si se puede.
func (s *Server) undoGate(ctx context.Context, p store.Project) (string, error) {
	err := s.entryAllowed(ctx, p.JigdProject, "", 0)
	var shut *jigd.ClosedGate
	if errors.As(err, &shut) {
		return shut.Motivo, nil
	}
	return "", err
}

// undoRun entra lo que falta de v y apunta cada reversión en la auditoría.
func (s *Server) undoRun(r *http.Request, pr vbase.ProjectRef, u store.User, v revert.Survey, in revert.RunInput) (revert.Ran, error) {
	ctx, ip := r.Context(), clientIP(r)
	save, _ := s.edicion.limiters()
	in.Charge = func() bool { return save.allow(u.ID.String()) }
	in.Done = func(st revert.Step) {
		detail := map[string]any{"reverts": st.Tx, "origen": "web", "proyecto": pr.Project.Slug, "pedido": v.Source.Kind + " " + v.Source.Ref}
		if st.State == revert.StepPending {
			detail["pending"], detail["approval"] = true, st.Approval
		} else {
			detail["tx"] = st.New
		}
		s.audit.Log(context.WithoutCancel(ctx), audit.Event{OrgID: &pr.Org.ID, Action: "code.revert", ResourceKind: "project", ResourceID: pr.Project.ID.String(), Detail: detail, IP: ip}.By(authz.ActorOf(u)))
		s.forgetReverted(pr.Project, st.Tx)
	}
	return s.reverter().Run(ctx, pr.Project, u, v, in)
}

// undoMessage es por qué no se pudo, en el idioma de quien mira; false si es un fallo y no un «no».
func undoMessage(ctx context.Context, err error) (string, int, bool) {
	e := revert.Explain(err)
	if e == nil {
		return "", 0, false
	}
	var mass *revert.MassDeleteError
	if errors.As(err, &mass) {
		return textos.RevisionPropuestasReversionBorraMucho.T(ctx), e.Status, true
	}
	return e.MsgIn(ctx), e.Status, true
}

func (s *Server) pedidoUndo(kind string) writeFn {
	return func(w http.ResponseWriter, r *http.Request, pr vbase.ProjectRef, u store.User) {
		ctx := r.Context()
		if !s.revertManyAccess(w, r, pr, &u) {
			return
		}
		q, ok := s.pedidoOf(w, r, pr, &u, kind)
		if !ok {
			return
		}
		motive := strings.TrimSpace(r.PostFormValue("motivo"))
		no := func(status int, msg string) { s.pedidoUndoShow(w, r, pr, u, q, kind, status, motive, msg) }
		if msg := revert.CheckReasonIn(ctx, motive); msg != "" {
			no(http.StatusUnprocessableEntity, msg)
			return
		}
		shut, err := s.undoGate(ctx, pr.Project)
		if err != nil {
			s.logErr(r, err)
			s.revertFail(w, r, err)
			return
		}
		if shut != "" {
			no(http.StatusForbidden, shut)
			return
		}
		v, err := s.reverter().Survey(ctx, pr.Project, u, s.undoSource(pr, kind, q.ref), nil)
		var ran revert.Ran
		if err == nil {
			ran, err = s.undoRun(r, pr, u, v, revert.RunInput{Confirm: true, Seen: r.PostFormValue("visto"), Motive: motive,
				AllowMassDelete: r.PostFormValue("borrado") == "si"}) // solo lo manda el formulario que enseñó la lista
		}
		if err != nil {
			s.logErr(r, err)
			if msg, status, said := undoMessage(ctx, err); said {
				no(status, msg)
				return
			}
			s.revertFail(w, r, err)
			return
		}
		http.Redirect(w, r, pr.Base()+"/deshacer/"+ran.Undo.Row.ID.String(), http.StatusSeeOther)
	}
}

// undoFind lee el deshacer de la dirección; si no lo hay, ya respondió.
func (s *Server) undoFind(w http.ResponseWriter, r *http.Request, pr vbase.ProjectRef) (revert.Undo, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return revert.Undo{}, false
	}
	undo, err := s.reverter().Get(r.Context(), pr.Project, id)
	if err != nil {
		if e := revert.Explain(err); e != nil && e.Status == http.StatusNotFound {
			s.notFound(w, r)
		} else {
			s.logErr(r, err)
			s.revertFail(w, r, err)
		}
		return undo, false
	}
	return undo, true
}

func (s *Server) undoProgress(w http.ResponseWriter, r *http.Request, pr vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	if !s.revertManyAccess(w, r, pr, u) {
		return
	}
	undo, ok := s.undoFind(w, r, pr)
	if !ok {
		return
	}
	row := undo.Row
	vm := vrevision.PedidoAvanceVM{Titulo: row.Source, Proyecto: pr.Base(), Volver: pr.Base() + "/tronco",
		Aprobaciones: pr.Base() + "/aprobaciones", Estado: undo.State(time.Now())}
	if q, err := s.pedidoFind(ctx, pr, u, row.SourceKind, row.Source); err == nil && (row.SourceKind == revert.SourceIssue || row.SourceKind == revert.SourceAuto) {
		vm.Titulo, vm.Volver = q.titulo, q.href
	}
	var txs []int64
	for _, st := range undo.Steps {
		if st.State != "omitted" {
			txs = append(txs, st.Tx)
		}
	}
	motives := map[uint64]string{}
	rows, err := s.trunkRowsOf(ctx, pr.Project, txs)
	if err != nil {
		slog.WarnContext(ctx, "deshacer: filas del tronco", "proyecto", pr.Project.Slug, "error", err)
	}
	for _, t := range rows {
		motives[t.Tx] = t.Motive
	}
	slices.SortFunc(undo.Steps, func(a, b store.RequestUndoStep) int { return cmp.Compare(b.Tx, a.Tx) })
	finished := vm.Estado == revert.UndoDone || vm.Estado == revert.UndoRedone
	for _, st := range undo.Steps {
		// Terminado, lo que sigue sin tocar ya estaba revertido de antes: no es de este deshacer.
		if st.State == "omitted" || finished && st.State == "todo" {
			continue
		}
		tx := uint64(st.Tx)
		step := vrevision.VariosStep{Step: revert.Step{Tx: tx, Motive: motives[tx], State: revert.StepNotTried}, Href: vbase.TxHref(pr.Base(), tx)}
		switch st.State {
		case "done":
			step.State, step.New = revert.StepReverted, uint64(st.NewTx)
			step.NewHref = vbase.TxHref(pr.Base(), step.New)
			vm.Hechos++
		case "pending":
			step.State, step.Approval = revert.StepPending, st.Approval
		default:
			if step.By = uint64(row.StoppedTx); step.By == 0 {
				step.Note = textos.PedidoTareaPendiente.T(ctx)
			}
		}
		vm.Total++
		vm.Pasos = append(vm.Pasos, step)
	}
	if vm.Estado == revert.UndoStopped || vm.Estado == revert.UndoWaiting {
		vm.Seguir = pr.Base() + "/deshacer/" + url.PathEscape(row.ID.String()) + "/seguir"
	}
	if vm.Estado == revert.UndoStopped && row.StoppedTx > 0 {
		vm.Porque = "@" + strconv.FormatInt(row.StoppedTx, 10)
		// El porqué lo apuntó el motor en español: a quien mira en inglés le queda el @N.
		if idioma.Actual(ctx) == idioma.ES {
			vm.Porque += ": " + row.StoppedWhy
		}
	}
	vm.Page = s.lite(w, r, pr, u, "tronco", textos.PedidoAvanceTitulo.T(ctx), vbase.Crumb{Label: textos.PedidoDeshacer.T(ctx)})
	s.render(w, r, http.StatusOK, vrevision.PedidoAvanceView(vm))
}

func (s *Server) undoContinue(w http.ResponseWriter, r *http.Request, pr vbase.ProjectRef, u store.User) {
	ctx := r.Context()
	if !s.revertManyAccess(w, r, pr, &u) {
		return
	}
	undo, ok := s.undoFind(w, r, pr)
	if !ok {
		return
	}
	back := pr.Base() + "/deshacer/" + undo.Row.ID.String()
	if undo.Row.State != "open" {
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	shut, err := s.undoGate(ctx, pr.Project)
	if err == nil && shut == "" {
		var v revert.Survey
		if v, err = s.reverter().Survey(ctx, pr.Project, u, s.undoSource(pr, undo.Row.SourceKind, undo.Row.Source), nil); err == nil {
			_, err = s.undoRun(r, pr, u, v, revert.RunInput{})
		}
	}
	if err != nil {
		s.logErr(r, err)
		msg, _, said := undoMessage(ctx, err)
		if !said {
			s.revertFail(w, r, err)
			return
		}
		shut = msg
		// Si el pedido cambió, se vuelve a mirar qué pasaría antes de seguir.
		if errors.Is(err, revert.ErrUndoChanged) {
			switch undo.Row.SourceKind {
			case revert.SourceIssue:
				back = pr.Base() + "/pedido/" + undo.Row.Source + "/deshacer"
			case revert.SourceAuto:
				back = pr.Base() + "/pedido-auto/" + undo.Row.Source + "/deshacer"
			}
		}
	}
	if shut != "" {
		s.avisoSet(w, "aviso", shut)
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

// requestLinks dice a qué pedido lleva cada @N del proyecto: el de su issue o, a los miembros, el automático.
func (s *Server) requestLinks(ctx context.Context, pr vbase.ProjectRef, u *store.User, txs []uint64) map[uint64]string {
	if len(txs) == 0 || pr.Trunk != "" { // los @N de otro tronco son otra numeración
		return nil
	}
	things := make([]issues.About, len(txs))
	for i, tx := range txs {
		things[i] = issues.About{Project: pr.Project.ID, Change: tx}
	}
	readable := map[uuid.UUID]issues.Readable{pr.Project.ID: {Project: convProject(pr), IssuesOff: pr.Project.IssuesOff}}
	found, err := issues.RequestsOf(ctx, s.q, readable, things)
	if err != nil {
		slog.WarnContext(ctx, "pedido: enlaces", "proyecto", pr.Project.Slug, "error", err)
		return nil
	}
	member := s.isMember(ctx, pr.Project, u)
	out := map[uint64]string{}
	for i, q := range found {
		switch {
		case q == nil:
		case q.Issue > 0:
			out[txs[i]] = pr.Base() + "/pedido/" + strconv.Itoa(q.Issue)
		case member:
			out[txs[i]] = pr.Base() + "/pedido-auto/" + strconv.FormatUint(q.Change, 10)
		}
	}
	return out
}
