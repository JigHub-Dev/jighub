package revert

// Deshacer un pedido entero (docs/API.md, «Deshacer un pedido entero»). Un pedido es un issue con sus sub-issues, o una tarea de
// jig. jig no revierte varios en un solo cambio, así que son reversiones de una en una, del más nuevo al más viejo, con una
// fila en request_undos que dice por dónde va:
//
//   - La verdad de lo deshecho es el tronco: cada vez se vuelve a mirar, y lo ya revertido no se toca.
//   - «done» solo si todo lo del pedido (menos lo que se dejó fuera a propósito) está deshecho y no entró nada nuevo de él.
//     Si no, queda «open», con dónde y por qué se paró; se sigue con la misma fila.
//   - Uno en marcha por proyecto. Quien lo ejecuta tiene un plazo que renueva; si el proceso muere, vence y otro sigue.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/textos"
)

const (
	// MaxRequest es cuántos cambios puede tener un pedido que se deshace.
	MaxRequest = 500
	// maxTail es cuánto del tronco sin leer todavía por jighub se mira directamente en jig.
	maxTail = 500
	// lease es el plazo de quien ejecuta un deshacer; lo renueva cada leaseBeat.
	lease     = 60 * time.Second
	leaseBeat = 15 * time.Second
	// undoBudget deja sitio al ensayo dentro del plazo de una llamada de `jh` (90 s).
	undoBudget = 45 * time.Second
)

// De dónde salen los cambios de un deshacer.
const (
	SourceIssue = "issue"
	SourceTask  = "task"
	SourceRedo  = "redo"
	SourceAuto  = "auto" // el pedido que nace solo de una conversación: Ref es el @N de su primer cambio
)

// Por qué un cambio es del pedido.
const (
	WhyFixes = "fixes" // dice que arregla uno de sus issues
	WhyTask  = "task"  // su tarea de jig lo nombra
	WhyRedo  = "redo"  // la reversión que hizo el deshacer que se rehace
	WhyAuto  = "auto"  // entró en la misma conversación
)

// Estados de un deshacer, como se cuentan (los de la fila son open, done y redone).
const (
	UndoRunning = "running"
	UndoWaiting = "waiting" // algo espera una aprobación
	UndoStopped = "stopped"
	UndoDone    = "done"
	UndoRedone  = "redone"
)

var (
	// ErrUndoRunning: ya hay un deshacer en marcha en el proyecto.
	ErrUndoRunning = says(http.StatusConflict, "undo_running", textos.PedidoErrEnMarcha.T)
	// ErrUndoChanged: entró algo que no se había enseñado.
	ErrUndoChanged = says(http.StatusConflict, "preview_changed", textos.PedidoErrCambio.T)
)

// Source dice qué pedido es.
type Source struct {
	Kind string
	Ref  string // número del issue, tarea de jig o id del deshacer que se rehace
	// Issues y Project van con Kind issue: de ahí sale la lista de sus cambios.
	Issues  *issues.Service
	Project conv.Project
}

// Elsewhere son cambios del pedido que entraron en otro proyecto: aquí no se deshacen.
type Elsewhere struct {
	Project uuid.UUID
	Txs     []uint64
}

// Undo es una fila de request_undos con sus pasos.
type Undo struct {
	Row   store.RequestUndo
	Steps []store.RequestUndoStep
}

// State es el estado que se cuenta.
func (u Undo) State(now time.Time) string {
	switch {
	case u.Row.State == "done":
		return UndoDone
	case u.Row.State == "redone":
		return UndoRedone
	case u.Row.Holder != nil && u.Row.LeaseUntil.Time.After(now):
		return UndoRunning
	}
	for _, s := range u.Steps {
		if s.State == "pending" {
			return UndoWaiting
		}
	}
	return UndoStopped
}

// Survey es lo que haría deshacer (o seguir deshaciendo) un pedido.
type Survey struct {
	Source  Source
	Batch   Batch
	Why     map[uint64]string
	Omitted []uint64
	// Others son los cambios posteriores, que no son del pedido, que tocan los mismos archivos.
	Others  []jigd.LaterChange
	Outside []Elsewhere
	// Shared son los cambios del pedido que además arreglan un issue de fuera: deshacerlos le alcanza.
	Shared []uint64
	// Open es el deshacer sin terminar de este pedido; nil si no hay.
	Open *Undo
	// Fresh son los cambios del pedido que no estaban en Open.
	Fresh []uint64
}

// Files son las rutas distintas que tocan los cambios que faltan por deshacer.
func (v Survey) Files() []string {
	var out []string
	for _, s := range v.Batch.Steps {
		if s.State == StepRevert {
			for _, f := range s.Files {
				out = append(out, f.Path)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// Seen resume la vista previa que se confirma.
func (v Survey) Seen() string {
	return v.Batch.Seen() + fmt.Sprintf("-%d-%d", len(v.Why), len(v.Omitted))
}

// Blocker dice por qué no se puede confirmar; vacío si se puede.
func (v Survey) Blocker() string { return v.BlockerIn(idioma.Con(context.Background(), "es")) }

// BlockerIn es Blocker en el idioma de ctx, dicho para un pedido: aquí no hay selección que cambiar, se deja fuera un cambio.
// Que no quede nada no lo es si hay uno abierto que cerrar.
func (v Survey) BlockerIn(ctx context.Context) string {
	if st, ok := v.Stuck(); ok {
		alone := !v.CanLeave(st.Tx)
		if st.State == StepRefused {
			said := textos.PedidoNoDesdeAqui.T(ctx, st.Tx)
			if alone {
				said = textos.PedidoSoloNoSePuede.T(ctx, st.Tx)
			}
			if why := st.NoteIn(ctx); why != "" {
				said += " " + why
			}
			return said
		}
		later := st.clashingWith()
		with := FormatSelection(later)
		if len(later) == 0 {
			with = textos.PedidoLoPosterior.T(ctx)
		}
		if alone {
			return textos.PedidoChocaSolo.T(ctx, st.Tx, with)
		}
		return textos.PedidoChoca.T(ctx, st.Tx, with, st.Tx)
	}
	switch {
	case v.Batch.Ready() > 0:
		return ""
	case v.Batch.Count(StepPending) > 0:
		return textos.PedidoNadaEspera.T(ctx)
	case v.Open != nil:
		return ""
	case len(v.Omitted) > 0:
		return textos.PedidoNadaFuera.T(ctx)
	}
	return textos.PedidoNadaQueDeshacer.T(ctx)
}

// CanLeave dice si dejando tx como está queda algo que deshacer: sin eso, dejarlo no lleva a nada.
func (v Survey) CanLeave(tx uint64) bool {
	return slices.ContainsFunc(v.Batch.Steps, func(st Step) bool { return st.Tx != tx && st.State == StepRevert })
}

// Stuck es el primer cambio que no deja confirmar: uno que desde aquí no se revierte o uno que choca.
func (v Survey) Stuck() (Step, bool) {
	for _, state := range []string{StepRefused, StepRevert} {
		for _, st := range v.Batch.Steps {
			if st.State == state && (state == StepRefused || len(st.Clashes) > 0) {
				return st, true
			}
		}
	}
	return Step{}, false
}

// clashingWith son los cambios posteriores que tocaron lo que choca.
func (s Step) clashingWith() []uint64 {
	var out []uint64
	for _, c := range s.Clashes {
		out = append(out, c.Txs...)
		for _, l := range s.Later {
			if slices.Contains(l.Paths, c.Path) {
				out = append(out, l.Tx)
			}
		}
	}
	out = slices.DeleteFunc(out, func(tx uint64) bool { return tx <= s.Tx })
	slices.Sort(out)
	return slices.Compact(out)
}

var stoppedClash = regexp.MustCompile(`^@([0-9]+) no se puede revertir solo sobre @[0-9]+: choca en (.+)\. No se guardó nada\.`)

// StopReasonIn dice en el idioma de ctx por qué se paró un deshacer: lo apuntado (stopped_why) está en español.
func StopReasonIn(ctx context.Context, tx uint64, why string) string {
	if why == "" {
		return textos.PedidoAvanceCortado.T(ctx)
	}
	for _, t := range []idioma.Texto{textos.PedidoParoTiempo, textos.PedidoParoMuchos, textos.PedidoParoAprobar, textos.PedidoParoSinVer,
		textos.RevisionPropuestasTroncoCambioAlRevertir, textos.RevisionPropuestasTroncoCerrado, textos.RevisionPropuestasJigOcupado,
		textos.RevisionTroncoReversionSinRespuesta} {
		if why == t.En(idioma.ES) {
			return t.T(ctx)
		}
	}
	if why == jigd.ReviewMessage {
		return textos.EntregaEExigeRevision.T(ctx)
	}
	if m := stoppedClash.FindStringSubmatch(why); m != nil {
		n, _ := strconv.ParseUint(m[1], 10, 64)
		return textos.PedidoParoChoca.T(ctx, n, m[2])
	}
	if idioma.Actual(ctx) == idioma.ES {
		return why
	}
	if fresh := newLanded.FindStringSubmatch(why); fresh != nil {
		return textos.PedidoParoNuevos.T(ctx, fresh[1])
	}
	return textos.PedidoParoOtro.T(ctx, tx, why)
}

var newLanded = regexp.MustCompile(`^Entraron cambios nuevos del pedido mientras se deshacía: ([@0-9 ]+)\.`)

// Get lee un deshacer del proyecto.
func (s Service) Get(ctx context.Context, p store.Project, id uuid.UUID) (Undo, error) {
	row, err := s.Q.GetRequestUndo(ctx, store.GetRequestUndoParams{ProjectID: p.ID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return Undo{}, failf(http.StatusNotFound, "not_found", "No hay un deshacer con ese id en este proyecto.") // idioma: no (la web da su 404)
	} else if err != nil {
		return Undo{}, err
	}
	return s.withSteps(ctx, p, row)
}

func (s Service) withSteps(ctx context.Context, p store.Project, row store.RequestUndo) (Undo, error) {
	steps, err := s.Q.ListRequestUndoSteps(ctx, store.ListRequestUndoStepsParams{ProjectID: p.ID, UndoID: row.ID})
	return Undo{Row: row, Steps: steps}, err
}

// members son los cambios del pedido, sin sus propias reversiones; shared, los que además son de un issue de fuera.
func (s Service) members(ctx context.Context, p store.Project, src Source, shared map[uint64]bool) (map[uint64]string, []Elsewhere, error) {
	why := map[uint64]string{}
	var numbers []int
	away := map[uuid.UUID][]uint64{}
	add := func(tx uint64, w string) {
		if why[tx] != WhyFixes {
			why[tx] = w
		}
	}
	read := int64(0) // hasta dónde leyó jighub lo que aquí se le pregunta a la base
	var unread []int64
	switch src.Kind {
	case SourceTask:
		txs, err := s.Q.UndoChangesByTask(ctx, store.UndoChangesByTaskParams{ProjectID: p.ID, Task: src.Ref, Limit: MaxRequest + 1})
		if err != nil {
			return nil, nil, err
		}
		for _, tx := range txs {
			add(uint64(tx), WhyTask)
		}
		state, err := s.Q.GetIndexState(ctx, p.ID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, nil, err
		}
		read = state.IndexedTip
	case SourceAuto:
		// La misma lista que su página (internal/issues, pedido_auto.go). Solo lo que jighub ya leyó: es lo que se enseña.
		first, err := strconv.ParseUint(src.Ref, 10, 64)
		if err != nil {
			return nil, nil, failf(http.StatusUnprocessableEntity, "invalid", "El pedido automático es el @N de su primer cambio.") // idioma: no (API y jh)
		}
		got, err := src.Issues.AutoRequests(ctx, src.Project, uuid.Nil)
		if err != nil {
			return nil, nil, err
		}
		for _, q := range got.Requests {
			if q.ID != first {
				continue
			}
			if len(q.Changes) > MaxRequest {
				return nil, nil, tooMany()
			}
			for _, c := range q.Changes {
				add(c.Tx, WhyAuto)
			}
		}
	case SourceIssue:
		// La misma lista que la página del pedido (internal/issues, pedido_cambios.go).
		number, err := strconv.Atoi(src.Ref)
		if err != nil {
			return nil, nil, failf(http.StatusUnprocessableEntity, "invalid", "El pedido es el número de su issue.") // idioma: no (API y jh)
		}
		list, err := src.Issues.PedidoChanges(ctx, src.Project, number)
		if err != nil {
			return nil, nil, err
		}
		if list.Truncated {
			return nil, nil, tooMany()
		}
		numbers = []int{number}
		for _, n := range list.Tree.Flat() {
			if n.ProjectID == p.ID {
				numbers = append(numbers, n.Number)
			}
		}
		for _, c := range list.Changes {
			if c.Project.ID != p.ID {
				away[c.Project.ID] = append(away[c.Project.ID], c.Tx)
				continue
			}
			w := WhyTask
			if c.Claims {
				w = WhyFixes
			}
			add(c.Tx, w)
			if c.Shared {
				shared[c.Tx] = true
			}
		}
		scanned, err := s.Q.GetIssueScanState(ctx, p.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			scanned = -1
		} else if err != nil {
			return nil, nil, err
		}
		read = scanned
		// Los que el escaneo apartó sin leer están por debajo de scanned y se miran aparte.
		if unread, err = s.Q.ListUnreadIssueScan(ctx, p.ID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, nil, err
		}
	default:
		return nil, nil, failf(http.StatusUnprocessableEntity, "invalid", "Ese origen no se conoce.") // idioma: no (API y jh)
	}
	if src.Kind != SourceAuto {
		if err := s.tail(ctx, p, src, numbers, read, unread, add); err != nil {
			return nil, nil, err
		}
	}

	// Una reversión de algo del pedido (la nuestra, o la del propio agente) no es otro cambio del pedido: es el estado de aquel.
	rs := &records{jd: s.JD, project: p.JigdProject, seen: map[uint64]jigd.Record{}, own: map[uint64]bool{}}
	if len(why) > MaxRequest*3 {
		return nil, nil, tooMany()
	}
	for tx := range why {
		rec, err := rs.get(ctx, tx)
		if err != nil {
			return nil, nil, err
		}
		if _, err := rs.undoneBy(ctx, rec); err != nil {
			return nil, nil, err
		}
	}
	for tx := range rs.own {
		delete(why, tx)
	}
	outside := make([]Elsewhere, 0, len(away))
	for id, txs := range away {
		outside = append(outside, Elsewhere{Project: id, Txs: txs})
	}
	slices.SortFunc(outside, func(a, b Elsewhere) int { return strings.Compare(a.Project.String(), b.Project.String()) })
	return why, outside, nil
}

// tail mira en jig lo que entró después de read: lo que jighub todavía no ha leído también es del pedido. Con read < 0 nunca se
// leyó y se miran los últimos.
func (s Service) tail(ctx context.Context, p store.Project, src Source, numbers []int, read int64, unread []int64, add func(uint64, string)) error {
	names := func(tx uint64, text, task string) {
		for _, number := range numbers {
			switch of, claims := issues.PedidoNames(src.Project, text, task, number); {
			case claims:
				add(tx, WhyFixes)
			case of:
				add(tx, WhyTask)
			}
		}
	}
	for _, tx := range unread {
		show, err := s.JD.Show(ctx, p.JigdProject, uint64(tx))
		if err != nil {
			return err
		}
		text := show.Motive
		if n := show.AgentSays.Notes; n != nil {
			text += "\n" + n.Text
		}
		names(uint64(tx), text, show.Task)
	}
	head, err := s.JD.Log(ctx, p.JigdProject, 0, 0, 1)
	if err != nil {
		return err
	}
	from := uint64(max(read, 0)) + 1
	if head.Tip < from {
		return nil
	}
	if read < 0 && head.Tip > maxTail {
		from = head.Tip - maxTail + 1
	}
	if head.Tip-from+1 > maxTail {
		return says(http.StatusConflict, "index_behind", func(ctx context.Context) string { return textos.PedidoErrLeyendo.T(ctx, read, head.Tip) })
	}
	log, err := s.JD.Log(ctx, p.JigdProject, from, head.Tip, maxTail)
	if err != nil {
		return err
	}
	for _, r := range log.Records {
		if r.Kind.Type != "land" {
			continue
		}
		if src.Kind == SourceTask {
			if r.Task == src.Ref {
				add(r.Tx, WhyTask)
			}
			continue
		}
		text := r.Motive
		if r.HasNotes {
			show, err := s.JD.Show(ctx, p.JigdProject, r.Tx)
			if err != nil {
				return err
			}
			if n := show.AgentSays.Notes; n != nil {
				text += "\n" + n.Text
			}
		}
		names(r.Tx, text, r.Task)
	}
	return nil
}

func tooMany() *Error {
	return says(http.StatusUnprocessableEntity, "too_many", func(ctx context.Context) string { return textos.PedidoErrMuchos.T(ctx, MaxRequest) })
}

// Survey dice qué pasaría, sin escribir nada. omit son cambios que se dejan como están, además de los que ya se dejaron.
func (s Service) Survey(ctx context.Context, p store.Project, u store.User, src Source, omit []uint64) (Survey, error) {
	ctx = signed(s.on(ctx), u)
	v := Survey{Source: src}
	row, err := s.Q.OpenRequestUndo(ctx, store.OpenRequestUndoParams{ProjectID: p.ID, SourceKind: src.Kind, Source: src.Ref})
	switch {
	case err == nil:
		open, err := s.withSteps(ctx, p, row)
		if err != nil {
			return v, err
		}
		v.Open = &open
	case !errors.Is(err, pgx.ErrNoRows):
		return v, err
	}
	why := map[uint64]string{}
	if src.Kind == SourceRedo {
		id, err := uuid.Parse(src.Ref)
		if err != nil {
			return v, failf(http.StatusUnprocessableEntity, "invalid", "Ese id no vale.") // idioma: no (API y jh)
		}
		orig, err := s.Get(ctx, p, id)
		if err != nil {
			return v, err
		}
		if orig.Row.SourceKind == SourceRedo {
			return v, failf(http.StatusConflict, "conflict", "Eso ya es un rehacer: para volver a quitarlo, deshaz el pedido otra vez.") // idioma: no (API y jh)
		}
		if orig.State(time.Now()) == UndoRunning {
			return v, ErrUndoRunning
		}
		for _, st := range orig.Steps {
			if st.State == "done" && st.NewTx > 0 {
				why[uint64(st.NewTx)] = WhyRedo
			}
		}
		if len(why) == 0 {
			return v, failf(http.StatusConflict, CodeNothing, "Ese deshacer no llegó a revertir nada: no hay qué rehacer.") // idioma: no (API y jh)
		}
	} else {
		shared := map[uint64]bool{}
		if why, v.Outside, err = s.members(ctx, p, src, shared); err != nil {
			return v, err
		}
		for tx := range shared {
			if _, in := why[tx]; in {
				v.Shared = append(v.Shared, tx)
			}
		}
		slices.Sort(v.Shared)
	}

	omitted := map[uint64]bool{}
	for _, tx := range omit {
		omitted[tx] = true
	}
	known := map[uint64]bool{}
	if v.Open != nil {
		for _, st := range v.Open.Steps {
			tx := uint64(st.Tx)
			known[tx] = true
			if st.State == "omitted" {
				omitted[tx] = true
			} else if _, ok := why[tx]; !ok {
				why[tx] = st.Why
			}
		}
	}
	var txs []uint64
	for tx := range why {
		if omitted[tx] {
			v.Omitted = append(v.Omitted, tx)
			continue
		}
		if v.Open != nil && !known[tx] {
			v.Fresh = append(v.Fresh, tx)
		}
		txs = append(txs, tx)
	}
	v.Why = why
	slices.Sort(v.Omitted)
	slices.Sort(v.Fresh)
	slices.Sort(txs)
	slices.Reverse(txs)
	switch {
	case len(txs) > MaxRequest:
		return v, tooMany()
	case len(txs) == 0:
		return v, says(http.StatusConflict, CodeNothing, textos.PedidoErrNada.T)
	}
	if v.Batch, err = s.PreviewMany(ctx, p, txs, u); err != nil {
		return v, err
	}
	others := map[uint64]jigd.LaterChange{}
	for _, st := range v.Batch.Steps {
		if st.State != StepRevert {
			continue
		}
		for _, l := range st.Later {
			have, ok := others[l.Tx]
			if !ok {
				have = l
				have.Paths = nil
			}
			have.Paths = append(have.Paths, l.Paths...)
			others[l.Tx] = have
		}
	}
	for _, l := range others {
		slices.Sort(l.Paths)
		l.Paths = slices.Compact(l.Paths)
		v.Others = append(v.Others, l)
	}
	slices.SortFunc(v.Others, func(a, b jigd.LaterChange) int { return int(int64(a.Tx) - int64(b.Tx)) })
	return v, nil
}

// RunInput es una confirmación (o la orden de seguir) de un deshacer.
type RunInput struct {
	// Confirm dice que la persona confirma Seen; sin él se sigue con lo que ya había confirmado.
	Confirm         bool
	Seen, Motive    string
	AllowMassDelete bool
	Charge          func() bool
	// Done se llama tras cada reversión que jig aceptó.
	Done func(Step)
}

// Ran es el resultado de una tanda de un deshacer.
type Ran struct {
	Undo  Undo
	Batch Batch
	// Meanwhile son los cambios ajenos que entraron mientras se deshacía; se conservan.
	Meanwhile []uint64
}

// Run entra lo que falta de v (de Survey, con el mismo quien). Se para en lo primero que jig no entre; repetido, sigue. Con
// error no se escribió nada en el tronco.
func (s Service) Run(ctx context.Context, p store.Project, u store.User, v Survey, in RunInput) (Ran, error) {
	motive := strings.TrimSpace(in.Motive)
	allow := in.AllowMassDelete
	if v.Open != nil && !in.Confirm {
		motive, allow = v.Open.Row.Motive, v.Open.Row.AllowMassDelete
	}
	switch {
	case in.Confirm && in.Seen != v.Seen():
		return Ran{}, ErrChanged
	case !in.Confirm && v.Open == nil:
		return Ran{}, says(http.StatusConflict, "conflict", textos.PedidoErrSinMedias.T)
	case !in.Confirm && (len(v.Fresh) > 0 || slices.ContainsFunc(v.Others, func(l jigd.LaterChange) bool { return !slices.Contains(v.Open.Row.AcceptedLater, int64(l.Tx)) })):
		return Ran{}, ErrUndoChanged
	}
	if v.Blocker() != "" {
		return Ran{}, says(http.StatusConflict, CodeBlocked, func(ctx context.Context) string {
			return textos.RevisionTroncoLoteNoSeRevirtio.T(ctx, v.BlockerIn(ctx))
		})
	}
	if mass := v.Batch.Braked(); mass != nil && !allow {
		return Ran{}, mass
	}
	ctx = context.WithoutCancel(ctx) // empezado, se sigue aunque quien lo pidió se vaya
	ctx = signed(s.on(ctx), u)

	accepted := []int64{}
	for _, l := range v.Others {
		accepted = append(accepted, int64(l.Tx))
	}
	if err := s.Q.ReleaseExpiredRequestUndos(ctx, p.ID); err != nil {
		return Ran{}, err
	}
	holder := uuid.New()
	row, err := s.open(ctx, p, u, v, holder, motive, allow, accepted)
	if err != nil {
		return Ran{}, err
	}
	renew := func() error {
		n, err := s.Q.RenewRequestUndo(ctx, store.RenewRequestUndoParams{ProjectID: p.ID, ID: row.ID, Holder: holder, Seconds: int32(lease / time.Second)})
		if err == nil && n == 0 {
			return ErrUndoRunning
		}
		return err
	}
	beat, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		for t := time.NewTicker(leaseBeat); ; {
			select {
			case <-beat.Done():
				t.Stop()
				return
			case <-t.C:
				if err := renew(); err != nil && beat.Err() == nil {
					slog.WarnContext(ctx, "no se pudo renovar el plazo del deshacer", "error", err)
				}
			}
		}
	}()
	set := func(tx uint64, state string, newTx uint64, approval string) error {
		return s.Q.SetRequestUndoStep(ctx, store.SetRequestUndoStepParams{ProjectID: p.ID, UndoID: row.ID, Tx: int64(tx), State: state, NewTx: int64(newTx), Approval: approval})
	}
	s.recover(ctx, p, u, v, set, in.Done)

	var last uint64 = v.Batch.Tip
	var meanwhile []uint64
	b := s.applyBatch(ctx, p, u, v.Batch, ManyInput{
		Reason: motive, Key: row.ID.String() + "/" + holder.String(), AllowMassDelete: allow, Charge: in.Charge, Budget: undoBudget,
		Before: func(st Step) error {
			if err := renew(); err != nil {
				return err
			}
			return set(st.Tx, "trying", 0, "")
		},
		Done: func(st Step) {
			var err error
			if st.State == StepPending {
				err = set(st.Tx, "pending", 0, st.Approval)
			} else {
				for x := last + 1; x < st.New; x++ {
					meanwhile = append(meanwhile, x)
				}
				last = max(last, st.New)
				err = set(st.Tx, "done", st.New, "")
			}
			if err != nil { // el cambio ya está en el tronco: al seguir se reconoce (recover)
				slog.ErrorContext(ctx, "no se pudo apuntar un paso del deshacer", "tx", st.Tx, "error", err)
			}
			if in.Done != nil {
				in.Done(st)
			}
		},
	})

	state, at, why := s.outcome(ctx, p, v.Source, b, v.Omitted)
	if err := s.Q.FinishRequestUndo(ctx, store.FinishRequestUndoParams{ProjectID: p.ID, ID: row.ID, Holder: holder, State: state, StoppedTx: int64(at), StoppedWhy: why}); err != nil {
		return Ran{}, err
	}
	undo, err := s.Get(ctx, p, row.ID)
	return Ran{Undo: undo, Batch: b, Meanwhile: meanwhile}, err
}

// open coge el deshacer para holder: crea su fila (o pone al día la que hay) y sus pasos.
func (s Service) open(ctx context.Context, p store.Project, u store.User, v Survey, holder uuid.UUID, motive string, allow bool, accepted []int64) (store.RequestUndo, error) {
	var row store.RequestUndo
	seconds := int32(lease / time.Second)
	if v.Open != nil {
		row = v.Open.Row
		n, err := s.Q.TakeRequestUndo(ctx, store.TakeRequestUndoParams{ProjectID: p.ID, ID: row.ID, Holder: holder, Seconds: seconds})
		if isUnique(err) || err == nil && n == 0 {
			return row, ErrUndoRunning
		} else if err != nil {
			return row, err
		}
		if err := s.Q.ConfirmRequestUndo(ctx, store.ConfirmRequestUndoParams{ProjectID: p.ID, ID: row.ID, Motive: motive, AllowMassDelete: allow, AcceptedLater: accepted}); err != nil {
			return row, err
		}
	} else {
		var err error
		row, err = s.Q.CreateRequestUndo(ctx, store.CreateRequestUndoParams{ID: uuid.New(), ProjectID: p.ID, SourceKind: v.Source.Kind, Source: v.Source.Ref,
			Motive: motive, AllowMassDelete: allow, AcceptedLater: accepted, CreatedBy: &u.ID, Holder: holder, Seconds: seconds})
		if isUnique(err) { // hay otro en marcha, o alguien lo abrió a la vez
			return row, ErrUndoRunning
		} else if err != nil {
			return row, err
		}
		if v.Source.Kind == SourceRedo {
			id, err := uuid.Parse(v.Source.Ref)
			if err != nil {
				return row, err
			}
			if _, err := s.Q.CloseRequestUndoAsRedone(ctx, store.CloseRequestUndoAsRedoneParams{ProjectID: p.ID, ID: id}); err != nil {
				return row, err
			}
		}
	}
	for tx, why := range v.Why {
		state := "todo"
		if slices.Contains(v.Omitted, tx) {
			state = "omitted"
		}
		if err := s.Q.PutRequestUndoStep(ctx, store.PutRequestUndoStepParams{UndoID: row.ID, ProjectID: p.ID, Tx: int64(tx), Why: why, State: state}); err != nil {
			return row, err
		}
	}
	return row, nil
}

// recover apunta lo que entró y no se llegó a apuntar (el proceso murió entre jig y la base, o se aprobó después).
func (s Service) recover(ctx context.Context, p store.Project, u store.User, v Survey, set func(uint64, string, uint64, string) error, done func(Step)) {
	if v.Open == nil {
		return
	}
	for _, old := range v.Open.Steps {
		if old.State != "trying" && old.State != "pending" {
			continue
		}
		for _, st := range v.Batch.Steps {
			if st.Tx != uint64(old.Tx) || st.State != StepAlready || st.By == 0 {
				continue
			}
			log, err := s.JD.Log(ctx, p.JigdProject, st.By, st.By, 1)
			if err != nil || len(log.Records) == 0 || log.Records[0].Task != "Revertir @"+strconv.FormatUint(st.Tx, 10) {
				continue // lo revirtió otro por su lado: no es de este deshacer y rehacer no lo devuelve
			}
			if err := set(st.Tx, "done", st.By, ""); err != nil {
				slog.ErrorContext(ctx, "no se pudo apuntar un paso del deshacer", "tx", st.Tx, "error", err)
			} else if done != nil {
				st.State, st.New = StepReverted, st.By
				done(st)
			}
		}
	}
}

// outcome dice cómo quedó tras una tanda: el estado de la fila, en qué @N se paró y por qué.
func (s Service) outcome(ctx context.Context, p store.Project, src Source, b Batch, omitted []uint64) (string, uint64, string) {
	for _, st := range b.Steps {
		if st.State == StepFailed || st.State == StepNotTried {
			return "open", st.Tx, stopNote(st.Note)
		}
	}
	for _, st := range b.Steps {
		if st.State == StepPending || st.State == StepWaiting {
			return "open", st.Tx, textos.PedidoParoAprobar.En(idioma.ES)
		}
	}
	for _, st := range b.Steps {
		if st.State != StepReverted && st.State != StepAlready && st.State != StepCancels {
			return "open", st.Tx, st.Note
		}
	}
	if src.Kind == SourceRedo {
		return "done", 0, ""
	}
	// Antes de decir «hecho»: ¿entró algo más del pedido mientras tanto?
	why, _, err := s.members(ctx, p, src, map[uint64]bool{})
	if err != nil {
		slog.ErrorContext(ctx, "no se pudo comprobar el pedido al terminar", "error", err)
		return "open", 0, textos.PedidoParoSinVer.En(idioma.ES)
	}
	var fresh []uint64
	for tx := range why {
		if !slices.Contains(omitted, tx) && !slices.ContainsFunc(b.Steps, func(st Step) bool { return st.Tx == tx }) {
			fresh = append(fresh, tx)
		}
	}
	if len(fresh) > 0 {
		slices.Sort(fresh)
		return "open", fresh[0], textos.PedidoParoNuevos.T(idioma.Con(ctx, "es"), FormatSelection(fresh))
	}
	return "done", 0, ""
}

// TimedOut dice si why es que solo faltó tiempo: seguir basta.
func TimedOut(why string) bool { return why == textos.PedidoParoTiempo.En(idioma.ES) }

// stopNote cambia lo que un lote dice de repetir la misma selección por lo que se hace con un pedido: seguir.
func stopNote(note string) string {
	switch note {
	case OutOfTime:
		return textos.PedidoParoTiempo.En(idioma.ES)
	case textos.RevisionTroncoLoteDemasiados.En(idioma.ES):
		return textos.PedidoParoMuchos.En(idioma.ES)
	}
	return note
}

func isUnique(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505"
}
