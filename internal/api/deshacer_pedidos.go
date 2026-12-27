package api

// Deshacer un pedido entero (internal/revert, pedido.go): un issue con sus sub-issues, o una tarea de jig. Pide lo mismo que
// revertir uno (`project.land`), revierte con la misma operación y deja la misma auditoría por cada @N.

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/revert"
	"jighub/internal/store"
)

type undoIn struct {
	// Issue es el número del pedido; Task, la tarea de jig. Va uno de los dos.
	Issue int    `json:"issue,omitempty"`
	Task  string `json:"task,omitempty"`
	// Omit son cambios del pedido que se dejan como están.
	Omit   []uint64 `json:"omit,omitempty"`
	DryRun bool     `json:"dry_run,omitempty"`
	Motive string   `json:"motive,omitempty"`
	// Seen es el `seen` del ensayo que se confirma; sin él no se deshace nada.
	Seen            string `json:"seen,omitempty"`
	AllowMassDelete bool   `json:"allow_mass_delete,omitempty"`
}

type undoRedoIn struct {
	DryRun          bool   `json:"dry_run,omitempty"`
	Motive          string `json:"motive,omitempty"`
	Seen            string `json:"seen,omitempty"`
	AllowMassDelete bool   `json:"allow_mass_delete,omitempty"`
}

type undoSource struct {
	Kind string `json:"kind"` // issue | task | redo
	Ref  string `json:"ref"`
}

type undoOther struct {
	Tx     uint64   `json:"tx"`
	Agent  string   `json:"agent"`
	Motive string   `json:"motive"`
	Paths  []string `json:"paths"`
}

type undoElsewhere struct {
	Project string   `json:"project"`
	Txs     []uint64 `json:"txs"`
}

type undoStopped struct {
	Tx  uint64 `json:"tx,omitempty"`
	Why string `json:"why"`
}

type undoStepJSON struct {
	Tx    uint64 `json:"tx"`
	Why   string `json:"why"` // fixes | task | redo | auto
	State string `json:"state"`
	// NewTx es la reversión que hizo este deshacer.
	NewTx    uint64 `json:"new_tx,omitempty"`
	Approval string `json:"approval,omitempty"`
}

type undoOut struct {
	ID     string     `json:"id,omitempty"`
	Source undoSource `json:"source"`
	// State: preview, running, waiting, stopped, done o redone.
	State  string `json:"state"`
	Motive string `json:"motive,omitempty"`
	DryRun bool   `json:"dry_run"`
	// Total son los cambios que se deshacen (sin los omitidos); Undone, los ya deshechos; Left, los que faltan.
	Total  int `json:"total"`
	Undone int `json:"undone"`
	Left   int `json:"left"`
	// Files son las rutas distintas que tocan los que faltan (solo en vista previa y tanda).
	Files int `json:"files,omitempty"`
	// Changes es el detalle de cada @N, del más nuevo al más viejo (vista previa y tanda).
	Changes []revertStep `json:"changes,omitempty"`
	// Why dice por qué cada @N es del pedido (vista previa y tanda).
	Why map[string]string `json:"why,omitempty"`
	// Steps es lo que quedó apuntado de cada @N.
	Steps []undoStepJSON `json:"steps,omitempty"`
	// Others son cambios posteriores que no son del pedido y tocan los mismos archivos.
	Others  []undoOther     `json:"others,omitempty"`
	Outside []undoElsewhere `json:"outside,omitempty"`
	Omitted []uint64        `json:"omitted,omitempty"`
	// Shared son cambios del pedido que además arreglan un issue de fuera de él: deshacerlos le alcanza.
	Shared    []uint64     `json:"shared,omitempty"`
	Meanwhile []uint64     `json:"meanwhile,omitempty"`
	Blocker   string       `json:"blocker,omitempty"`
	Seen      string       `json:"seen,omitempty"`
	Stopped   *undoStopped `json:"stopped,omitempty"`
	// Next dice qué hacer si no está hecho.
	Next string `json:"next,omitempty"`
	// Retry dice que solo faltó tiempo: `…/continue` sigue sin preguntar nada.
	Retry bool `json:"retry,omitempty"`
}

const undoMaxText = 200

func (a *API) registerUndos(b string) {
	a.handle("POST "+b+"/undos", a.need(a.readable(a.undoStart)))
	a.handle("GET "+b+"/undos", a.need(a.undoList))
	a.handle("GET "+b+"/undos/{id}", a.need(a.undoGet))
	a.handle("POST "+b+"/undos/{id}/continue", a.need(a.readable(a.undoContinue)))
	a.handle("POST "+b+"/undos/{id}/redo", a.need(a.readable(a.undoRedo)))
}

// undoScope es lo común de las rutas: el proyecto, `project.land` y la cuenta.
type undoScope struct {
	org  store.Organization
	p    store.Project
	cp   conv.Project
	c    caller
	u    store.User
	svc  revert.Service
	base string
}

func (a *API) undoScope(w http.ResponseWriter, r *http.Request, c caller, writes bool) (undoScope, bool) {
	org, p, cp, good := a.projectFor(w, r, c)
	if !good || !a.needLand(w, r, c, p, "project", p.ID.String()) {
		return undoScope{}, false
	}
	if writes && (!a.gateBlocked(w, r, c, p) || !a.canEnter(w, r, c, p)) {
		return undoScope{}, false
	}
	u, err := a.d.Q.GetUser(r.Context(), c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return undoScope{}, false
	}
	return undoScope{org: org, p: p, cp: cp, c: c, u: u, svc: revert.Service{JD: a.t.JD, Q: a.d.Q}, base: a.base(org, p)}, true
}

// undoSourceOf arma el pedido y comprueba que el issue existe para quien pide.
func (a *API) undoSourceOf(w http.ResponseWriter, r *http.Request, s undoScope, kind, ref string) (revert.Source, bool) {
	src := revert.Source{Kind: kind, Ref: ref}
	if kind == revert.SourceAuto && a.iss.Issues != nil {
		src.Issues, src.Project = a.iss.Issues, s.cp
	}
	if kind != revert.SourceIssue {
		return src, true
	}
	number, err := strconv.Atoi(ref)
	if err != nil || number <= 0 || a.iss.Issues == nil || s.p.IssuesOff {
		fail(w, http.StatusNotFound, "not_found", "No existe ese pedido.")
		return src, false
	}
	if _, err := a.iss.Issues.Get(r.Context(), s.cp, number); err != nil {
		a.failIssue(w, err)
		return src, false
	}
	src.Issues, src.Project = a.iss.Issues, s.cp
	return src, true
}

func (a *API) undoStart(w http.ResponseWriter, r *http.Request, c caller) {
	var in undoIn
	s, good := a.undoScope(w, r, c, false)
	if !good || !decodeBody(w, r, &in) {
		return
	}
	task := strings.TrimSpace(in.Task)
	if (in.Issue > 0) == (task != "") || len([]rune(task)) > 4*undoMaxText || len(in.Omit) > revert.MaxRequest {
		fail(w, http.StatusUnprocessableEntity, "invalid", "Di el pedido con issue (su número) o con task (la tarea de jig), uno de los dos.")
		return
	}
	kind, ref := revert.SourceTask, task
	if in.Issue > 0 {
		kind, ref = revert.SourceIssue, strconv.Itoa(in.Issue)
	}
	src, good := a.undoSourceOf(w, r, s, kind, ref)
	if !good {
		return
	}
	a.undoRun(w, r, s, src, in.Omit, undoRedoIn{DryRun: in.DryRun, Motive: in.Motive, Seen: in.Seen, AllowMassDelete: in.AllowMassDelete}, true)
}

func (a *API) undoRedo(w http.ResponseWriter, r *http.Request, c caller) {
	var in undoRedoIn
	s, good := a.undoScope(w, r, c, false)
	if !good || !decodeBody(w, r, &in) {
		return
	}
	id, good := undoID(w, r)
	if !good {
		return
	}
	a.undoRun(w, r, s, revert.Source{Kind: revert.SourceRedo, Ref: id.String()}, nil, in, true)
}

func (a *API) undoContinue(w http.ResponseWriter, r *http.Request, c caller) {
	s, good := a.undoScope(w, r, c, true)
	if !good {
		return
	}
	id, good := undoID(w, r)
	if !good {
		return
	}
	undo, err := s.svc.Get(r.Context(), s.p, id)
	if err != nil {
		a.failRevert(w, err)
		return
	}
	if undo.Row.State != "open" {
		ok(w, a.undoRecorded(r.Context(), s, undo))
		return
	}
	src, good := a.undoSourceOf(w, r, s, undo.Row.SourceKind, undo.Row.Source)
	if !good {
		return
	}
	a.undoRun(w, r, s, src, nil, undoRedoIn{}, false)
}

// undoRun ensaya, confirma o sigue. confirm con DryRun=false exige `seen` y motivo.
func (a *API) undoRun(w http.ResponseWriter, r *http.Request, s undoScope, src revert.Source, omit []uint64, in undoRedoIn, confirm bool) {
	ctx := r.Context()
	motive := strings.TrimSpace(in.Motive)
	if confirm && !in.DryRun {
		if msg := revert.CheckReason(motive); msg != "" {
			fail(w, http.StatusUnprocessableEntity, "invalid", msg)
			return
		}
		if strings.TrimSpace(in.Seen) == "" {
			fail(w, http.StatusUnprocessableEntity, "invalid", "Antes de deshacer se mira qué pasará: pide dry_run y confirma con su seen.")
			return
		}
		if !a.gateBlocked(w, r, s.c, s.p) || !a.canEnter(w, r, s.c, s.p) {
			return
		}
	}
	v, err := s.svc.Survey(ctx, s.p, s.u, src, omit)
	if err != nil {
		a.failRevert(w, err)
		return
	}
	if confirm && in.DryRun {
		ok(w, a.undoPreview(ctx, s, v))
		return
	}
	ran, err := s.svc.Run(ctx, s.p, s.u, v, revert.RunInput{
		Confirm: confirm, Seen: strings.TrimSpace(in.Seen), Motive: motive, AllowMassDelete: in.AllowMassDelete,
		Done: func(st revert.Step) { a.undoAudit(ctx, s, src, st) },
	})
	if err != nil {
		a.failRevert(w, err)
		return
	}
	out := a.undoRecorded(ctx, s, ran.Undo)
	out.Changes = a.heldSteps(ctx, s.c, s.p, "", a.revertSteps(s.base, ran.Batch))
	out.Why, out.Files, out.Meanwhile = whyJSON(v.Why), len(v.Files()), ran.Meanwhile
	out.Others, out.Outside, out.Shared = undoOthers(v), a.undoOutside(ctx, v.Outside), v.Shared
	ok(w, out)
}

func (a *API) undoAudit(ctx context.Context, s undoScope, src revert.Source, st revert.Step) {
	detail := map[string]any{"reverts": st.Tx, "origen": "api", "proyecto": s.p.Slug, "pedido": src.Kind + " " + src.Ref}
	if st.State == revert.StepPending {
		detail["pending"], detail["approval"] = true, st.Approval
	} else {
		detail["tx"] = st.New
	}
	a.au.Log(context.WithoutCancel(ctx), audit.Event{OrgID: &s.org.ID, Action: "code.revert", ResourceKind: "project", ResourceID: s.p.ID.String(), Detail: detail, IP: s.c.ip}.By(s.c.actor))
	a.reverted(s.p, "", st.Tx)
}

func whyJSON(why map[uint64]string) map[string]string {
	out := make(map[string]string, len(why))
	for tx, w := range why {
		out[strconv.FormatUint(tx, 10)] = w
	}
	return out
}

func undoOthers(v revert.Survey) []undoOther {
	out := []undoOther{}
	for _, l := range v.Others {
		out = append(out, undoOther{Tx: l.Tx, Agent: l.Agent, Motive: l.Motive, Paths: l.Paths})
	}
	return out
}

// undoOutside nombra los proyectos que quien pide puede leer; los demás no se cuentan.
func (a *API) undoOutside(ctx context.Context, in []revert.Elsewhere) []undoElsewhere {
	var out []undoElsewhere
	for _, e := range in {
		if !conv.CanRead(ctx, uuid.Nil, e.Project) {
			continue
		}
		if p, err := a.d.Q.ProjectByID(ctx, e.Project); err == nil {
			slices.Sort(e.Txs)
			out = append(out, undoElsewhere{Project: p.Slug, Txs: e.Txs})
		}
	}
	return out
}

func (a *API) undoPreview(ctx context.Context, s undoScope, v revert.Survey) undoOut {
	out := undoOut{Source: undoSource{v.Source.Kind, v.Source.Ref}, State: "preview", DryRun: true,
		Changes: a.heldSteps(ctx, s.c, s.p, "", a.revertSteps(s.base, v.Batch)), Why: whyJSON(v.Why), Files: len(v.Files()),
		Others: undoOthers(v), Outside: a.undoOutside(ctx, v.Outside), Omitted: v.Omitted, Shared: v.Shared, Blocker: v.Blocker(), Seen: v.Seen(),
		Total: len(v.Batch.Steps), Undone: v.Batch.Count(revert.StepAlready) + v.Batch.Count(revert.StepCancels)}
	out.Left = out.Total - out.Undone
	// Con una congelación u otro freno de entrada, la vista previa ya lo dice: confirmar se negaría.
	if out.Blocker == "" && a.gate != nil {
		if shut := a.gate.PuedeEntrar(ctx, s.c.actor, s.p); shut != nil {
			out.Blocker = shut.Motivo
		}
	}
	if v.Open != nil {
		out.ID = v.Open.Row.ID.String()
	}
	return out
}

// undoRecorded es lo que quedó apuntado de un deshacer: no vuelve a preguntar a jig.
func (a *API) undoRecorded(ctx context.Context, s undoScope, u revert.Undo) undoOut {
	out := undoOut{ID: u.Row.ID.String(), Source: undoSource{u.Row.SourceKind, u.Row.Source}, State: u.State(time.Now()), Motive: u.Row.Motive}
	for _, st := range u.Steps {
		if st.State == "omitted" {
			out.Omitted = append(out.Omitted, uint64(st.Tx))
			continue
		}
		step := undoStepJSON{Tx: uint64(st.Tx), Why: st.Why, State: st.State, NewTx: uint64(st.NewTx), Approval: st.Approval}
		if st.State == "trying" && out.State == revert.UndoStopped { // ya no se intenta: es el que no entró
			step.State = revert.StepFailed
		}
		out.Steps = append(out.Steps, step)
		out.Total++
		if st.State == "done" {
			out.Undone++
		}
	}
	// Hecho: lo que no hizo este deshacer ya estaba deshecho antes.
	if out.State == revert.UndoDone || out.State == revert.UndoRedone {
		out.Undone = out.Total
	}
	out.Left = out.Total - out.Undone
	switch out.State {
	case revert.UndoStopped:
		why := u.Row.StoppedWhy
		if why == "" {
			why = "Se interrumpió a medias (se cortó el servidor)."
		}
		out.Stopped = &undoStopped{Tx: uint64(u.Row.StoppedTx), Why: why}
		out.Retry = revert.TimedOut(why)
		out.Next = "Sigue con POST …/undos/" + out.ID + "/continue; si dice preview_changed, pide otra vista previa y confírmala."
	case revert.UndoWaiting:
		out.Stopped = &undoStopped{Tx: uint64(u.Row.StoppedTx), Why: u.Row.StoppedWhy}
		out.Next = "Cuando se apruebe o rechace, sigue con POST …/undos/" + out.ID + "/continue."
	case revert.UndoRunning:
		out.Next = "Otra petición lo está ejecutando: vuelve a mirar en un momento."
	}
	return out
}

func undoID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "No hay un deshacer con ese id en este proyecto.")
		return id, false
	}
	return id, true
}

func (a *API) undoGet(w http.ResponseWriter, r *http.Request, c caller) {
	s, good := a.undoScope(w, r, c, false)
	if !good {
		return
	}
	id, good := undoID(w, r)
	if !good {
		return
	}
	undo, err := s.svc.Get(r.Context(), s.p, id)
	if err != nil {
		a.failRevert(w, err)
		return
	}
	ok(w, a.undoRecorded(r.Context(), s, undo))
}

type undoListOut struct {
	Undos []undoOut `json:"undos"`
}

func (a *API) undoList(w http.ResponseWriter, r *http.Request, c caller) {
	s, good := a.undoScope(w, r, c, false)
	if !good {
		return
	}
	rows, err := a.d.Q.ListRequestUndos(r.Context(), s.p.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la lista.")
		return
	}
	out := undoListOut{Undos: []undoOut{}}
	for _, row := range rows {
		undo, err := s.svc.Get(r.Context(), s.p, row.ID)
		if err != nil {
			a.failRevert(w, err)
			return
		}
		one := a.undoRecorded(r.Context(), s, undo)
		one.Steps = nil
		out.Undos = append(out.Undos, one)
	}
	ok(w, out)
}

func init() {
	const b = "/api/v1/projects/{org}/{project}/undos"
	docs["POST "+b] = opDoc{Tag: tTronco, Summary: "Deshacer un pedido entero", Perm: authz.ProjectLand, Body: undoIn{}, Resp: undoOut{},
		Desc: "Deshace los cambios de un issue y sus sub-issues (`issue`) o de una tarea de jig (`task`), del más nuevo al más viejo, con una reversión por cambio. Con `dry_run` dice cuántos cambios y archivos, qué cambios posteriores de otros tocan lo mismo (`others`) y cuáles chocarían, sin escribir; confirmar pide su `seen` y un motivo. Hasta 500 cambios. Una llamada hace hasta unos 100 s: `state` `done` solo si todo está deshecho; si no, `stopped` o `waiting`, con dónde y por qué, y se sigue con `…/continue`. Uno en marcha por proyecto (409 `undo_running`)."}
	docs["GET "+b] = opDoc{Tag: tTronco, Summary: "Deshacer de pedidos del proyecto", Perm: authz.ProjectLand, Resp: undoListOut{}, Desc: "Los últimos 50, con su estado y por dónde van."}
	docs["GET "+b+"/{id}"] = opDoc{Tag: tTronco, Summary: "Cómo va un deshacer de pedido", Perm: authz.ProjectLand, Resp: undoOut{}, Desc: "Estado (`running`, `waiting`, `stopped`, `done`, `redone`) y, en `steps`, qué pasó con cada @N."}
	docs["POST "+b+"/{id}/continue"] = opDoc{Tag: tTronco, Summary: "Seguir un deshacer a medias", Perm: authz.ProjectLand, Resp: undoOut{},
		Desc: "Sigue con lo que se confirmó. Si entró algo que no se había enseñado (un cambio nuevo del pedido, o de otros sobre los mismos archivos), 409 `preview_changed`: ensaya y confirma otra vez con `POST …/undos`."}
	docs["POST "+b+"/{id}/redo"] = opDoc{Tag: tTronco, Summary: "Rehacer lo que quitó un deshacer", Perm: authz.ProjectLand, Body: undoRedoIn{}, Resp: undoOut{},
		Desc: "Revierte las reversiones que hizo ese deshacer, con el mismo ensayo y confirmación (`dry_run`, `seen`, motivo)."}
}
