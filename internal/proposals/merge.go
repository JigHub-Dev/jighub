package proposals

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/approvals"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/filtro"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/tapado"
	"jighub/internal/textos"
	"jighub/internal/tokens"
	"jighub/internal/tope"
	"jighub/internal/udiff"
)

type action int

const (
	actSkip   action = iota // el tronco ya tiene lo mismo
	actWrite                // escribir el archivo
	actDelete               // borrar el archivo
	actClash                // no entra limpio
)

type planItem struct {
	change  Change
	action  action
	content []byte
	why     string // por qué se salta (actSkip)
	say     saying // por qué choca (actClash)
	exec    bool
	moved   bool   // principal cambió ese archivo desde la base de la propuesta
	gone    bool   // choca porque principal ya no lo tiene: lo borró o lo renombró
	to      string // si lo renombró, a dónde; vacío si no
	curHash string // hash de lo que principal tiene ahora («» si no existe)
}

// mergePlan es lo que habría que entrar para que la propuesta quede sobre la punta.
type mergePlan struct {
	tip   uint64
	items []planItem
}

// loaded son los bytes de la versión que el plan tiene en memoria.
func (m mergePlan) loaded() (n int) {
	for _, it := range m.items {
		n += len(it.content) + len(it.change.content) + len(it.change.Diff)
	}
	return n
}

// clashes son los archivos que jighub ve que no entran limpios.
func (m mergePlan) clashes() []Clash {
	var out []Clash
	for _, it := range m.items {
		if it.action == actClash {
			out = append(out, Clash{Path: it.change.Path, Why: it.say.es(), say: it.say})
		}
	}
	slices.SortFunc(out, func(a, b Clash) int { return strings.Compare(a.Path, b.Path) })
	return out
}

func (m mergePlan) writes() int {
	n := 0
	for _, it := range m.items {
		if it.action == actWrite || it.action == actDelete {
			n++
		}
	}
	return n
}

// plan calcula, archivo por archivo, cómo entra la propuesta sobre la punta actual del tronco. No entra nada.
//
// Un archivo que no cambió en el tronco desde la base de la propuesta (mismo hash) se reemplaza entero; uno que sí cambió se
// intenta con el diff de la propuesta sobre el contenido de la punta (con desplazamiento); si no encaja, choca.
func (s *Service) plan(ctx context.Context, p store.Project, pr Proposal) (mergePlan, uint64, error) {
	return s.planAt(ctx, p, pr, 0)
}

// planAt es plan sobre un @N anterior a la punta (0 = la punta).
func (s *Service) planAt(ctx context.Context, p store.Project, pr Proposal, at uint64) (mergePlan, uint64, error) {
	// Cada lectura a jig va en tope.Await: si tarda, no se retiene más que lo cargado.
	var lr jigd.LogResult
	err := tope.Heavy.Await(ctx, waitWeight(0), func() (err error) {
		lr, err = s.jig.Log(ctx, p.JigdProject, 0, 0, 1)
		return err
	})
	if err != nil {
		return mergePlan{}, 0, err
	}
	tip := lr.Tip
	if at > 0 {
		tip = min(at, tip)
	}
	// Encadenada: se mezcla contra el tronco más lo de las de debajo que aún no entraron (cadena.go).
	if ctx, err = s.stacked(ctx, p, pr, tip); err != nil {
		return mergePlan{}, 0, err
	}
	changes, err := s.changesFull(ctx, pr)
	if err != nil {
		return mergePlan{}, 0, err
	}
	loaded := changesLoaded(changes) // crece con lo que se va mezclando
	m := mergePlan{tip: tip}
	// Una propuesta guardada no escribe una ruta que hoy no se admite, ni una que la punta convirtió en choque (rutas.go).
	bad, err := s.pathProblems(ctx, p.JigdProject, tip, changes, loaded)
	if err != nil {
		return mergePlan{}, 0, err
	}
	refused := map[string]saying{}
	for _, b := range bad {
		refused[b.Path] = b.dicho
	}
	for _, c := range changes {
		it := planItem{change: c}
		src := c.Path
		if c.Op == "rename" {
			src = c.OldPath
		}
		cur, exec, exists, err := s.readHolding(ctx, loaded, p.JigdProject, tip, src)
		if err != nil {
			return mergePlan{}, 0, err
		}
		it.exec = c.Executable || exec
		curHash := ""
		if exists {
			curHash = hashOf(cur)
		}
		it.curHash = curHash
		if c.Op == "add" {
			it.moved = exists
		} else {
			it.moved = curHash != c.BaseHash
		}
		switch c.Op {
		case "add":
			switch {
			case !exists:
				it.action, it.content = actWrite, c.content
			case curHash == c.NewHash:
				it.action, it.why = actSkip, "ya está en el tronco con el mismo contenido" // idioma: no (no se enseña)
			default:
				it.action, it.say = actClash, says(textos.RevisionUnionChoqueYaExiste)
			}
		case "delete":
			switch {
			case !exists:
				it.action, it.why = actSkip, "ya no existe en el tronco" // idioma: no (no se enseña)
			case curHash == c.BaseHash:
				it.action = actDelete
			default:
				it.action, it.say = actClash, says(textos.RevisionUnionChoqueCambiado)
			}
		default: // modify, rename
			switch {
			case !exists:
				it.action, it.say, it.gone = actClash, says(textos.RevisionUnionChoqueBorrado), true
			case c.ModeOnly(): // solo el permiso: se pone sobre el contenido que haya ahora
				it.exec = c.Executable
				if exec == c.Executable {
					it.action, it.why = actSkip, "ya tiene ese permiso en el tronco" // idioma: no (no se enseña)
				} else {
					it.action, it.content = actWrite, cur
				}
			case curHash == c.NewHash && c.Op == "modify":
				it.action, it.why = actSkip, "ya está en el tronco con el mismo contenido" // idioma: no (no se enseña)
			case curHash == c.BaseHash:
				it.action, it.content = actWrite, c.content
			case c.Binary || isBinary(cur):
				it.action, it.say = actClash, says(textos.RevisionUnionChoqueBinario)
			default:
				merged, err := udiff.ApplyAnchored(string(cur), c.Diff)
				if err != nil {
					it.action, it.say = actClash, says(textos.RevisionUnionChoqueNoEncaja)
				} else {
					it.action, it.content = actWrite, []byte(merged)
					loaded += len(merged)
				}
			}
			if c.Op == "rename" && it.action == actWrite {
				_, _, there, err := s.readHolding(ctx, loaded+len(cur), p.JigdProject, tip, c.Path)
				// Solo se escribe si consta que el destino está libre. Uno que pesa más de lo que se lee, existe.
				var big *jigd.ContentTooLarge
				switch {
				case there || errors.As(err, &big):
					it.action, it.say = actClash, says(textos.RevisionUnionChoqueDestino)
				case err != nil && refused[c.Path] == nil: // si la ruta ya está rechazada, abajo se dice por qué
					return mergePlan{}, 0, err
				}
			}
		}
		if why := refused[c.Path]; why != nil && it.action == actWrite {
			it.action, it.say = actClash, why
		}
		m.items = append(m.items, it)
	}
	s.whereItWent(ctx, p, pr.BaseTx, &m)
	return m, tip, nil
}

// Check es una comprobación de una propuesta.
type Check struct {
	Name   string
	State  string // ok | fail | pending | info
	Title  string
	Detail string
	// Clashes son los archivos que no entran limpios, en la comprobación «aplica» que falla.
	Clashes []Clash
	say     func(context.Context) (title, detail string) // cómo lo lee la web (In, troncos.go)
}

// checkOrder es el nombre de la comprobación que dice qué le pasa a una encadenada con la de abajo.
const checkOrder = "orden"

// checkApproval es el nombre de la comprobación de la aprobación de zona que retiene la unión.
const checkApproval = "aprobacion"

// ForViewer deja las comprobaciones de pr como las ve quien mira (authz.MembersOnly).
func ForViewer(cs []Check, pr Proposal, member bool) []Check {
	for i := range cs {
		if cs[i].Name == checkApproval {
			held := approvalCheck(authz.MembersOnly(member, pr.PendingBy), authz.MembersOnly(member, pr.PendingApproval))
			cs[i].Detail, cs[i].say = held.Detail, held.say
		}
	}
	return cs
}

// approvalDetail explica la retención; sin by no dice quién la pidió y sin id no nombra la aprobación.
func approvalDetail(by, id string) string { return approvalSaid(by, id).es() }

func approvalSaid(by, id string) saying {
	return func(ctx context.Context) string {
		held := textos.RevisionUnionRetenida.T(ctx)
		if by != "" {
			held = textos.RevisionUnionRetenidaDe.T(ctx, by)
		}
		ref := ""
		if id != "" {
			ref = " (" + id + ")"
		}
		return textos.RevisionUnionRetencionExplica.T(ctx, held, ref, textos.RevisionAgentesAprobSiguientePaso.T(ctx))
	}
}

// approvalCheck es la comprobación de la aprobación de zona que retiene la unión.
func approvalCheck(by, id string) Check {
	return trunkCheck(checkApproval, "pending", textos.RevisionUnionEsperaZona, approvalSaid(by, id))
}

// Checks calcula las comprobaciones de una propuesta contra la punta de ahora, y guarda su resultado.
func (s *Service) Checks(ctx context.Context, p store.Project, pr Proposal) ([]Check, error) {
	var out []Check
	if pr.State == StateOpen {
		c, release, err := s.ReserveView(ctx, pr)
		if err != nil {
			return nil, err
		}
		defer release()
		ctx = c
	}
	switch pr.State {
	case StateMerged:
		out = append(out, trunkCheck("aplica", "ok", textos.RevisionUnionEntroAlTronco, says1(textos.RevisionUnionUnidaComo, pr.MergedTx)))
		out = append(out, s.mergedGreen(ctx, p, pr.MergedTx))
		return out, nil
	case StateClosed:
		return out, nil
	}
	chain, err := s.Chain(ctx, p, pr)
	if err != nil {
		return nil, err
	}
	if chain.Status != "" {
		out = append(out, trunkCheck(checkOrder, "pending", textos.RevisionUnionOrdenCadena, chain.StatusIn))
	}
	m, tip, err := s.plan(ctx, p, pr)
	var busy *tope.MemoryError
	if errors.As(err, &busy) {
		return nil, err
	}
	var tried rehearsed
	if err == nil && len(m.clashes()) == 0 && m.writes() > 0 && !chain.Waiting { // jig no tiene lo de abajo que ensayar
		if err := tope.Heavy.Await(ctx, waitWeight(m.loaded()), func() error {
			tried = s.rehearse(ctx, p, pr, m)
			return nil
		}); err != nil {
			return nil, err
		}
	}
	if err != nil {
		out = append(out, trunkCheck("aplica", "pending", textos.RevisionUnionEntraLimpia, saysPlain(textos.RevisionUnionNoComprobadoAhora, err)))
	} else if tried.outdated != "" {
		out = append(out, trunkCheck("aplica", "pending", textos.RevisionUnionNoSeEnsayo, lit(tried.outdated)))
	} else if len(tried.clashes) > 0 {
		out = append(out, clashCheck(says1(textos.RevisionUnionGuiaEnsayo, tip), tried.clashes))
	} else if bad := m.clashes(); len(bad) > 0 {
		out = append(out, clashCheck(says1(textos.RevisionUnionGuiaPlan, tip), bad))
	} else if m.writes() == 0 {
		out = append(out, trunkCheck("aplica", "info", textos.RevisionUnionNadaQueUnir, says1(textos.RevisionUnionTodoYaEsta, tip)))
	} else if tip == pr.BaseTx {
		out = append(out, trunkCheck("aplica", "ok", textos.RevisionUnionEntraLimpia, says1(textos.RevisionUnionSobreLaPunta, tip)))
	} else {
		detail := says2(textos.RevisionUnionNoChocan, pr.BaseTx, tip)
		if tried.asked {
			detail = followedBy(detail, says(textos.RevisionUnionLoEnsayo))
		}
		out = append(out, trunkCheck("aplica", "ok", textos.RevisionUnionEntraLimpia, detail))
	}
	if pr.State == StateOpen {
		if c, ok := s.undoesCheck(ctx, pr); ok {
			out = append(out, c)
		}
	}
	if pr.PendingApproval != "" {
		out = append(out, approvalCheck(pr.PendingBy, pr.PendingApproval))
	}
	if err := tope.Heavy.Await(ctx, waitWeight(m.loaded()), func() error {
		if chain.Waiting { // sin tronco corto hasta que entre lo de abajo
			return nil
		}
		out = append(out, s.trunkChecks(ctx, p, pr, tip)...)
		return nil
	}); err != nil {
		return nil, err
	}
	if need, err := s.reviewRequired(ctx, p); err == nil && need {
		out = append(out, trunkCheck("revision", "info", textos.RevisionUnionRevisionExigida, says(s.whoMergesReviewed(ctx, p, pr))))
	}
	if need, n, err := s.openThreads(ctx, p, pr.Number); err == nil && need && pr.State == StateOpen {
		if n > 0 {
			said := func(c context.Context) string { return unresolvedSaid(c, n) }
			out = append(out, trunkCheck("conversaciones", "fail", textos.RevisionUnionHilosSin, followedBy(said, says(textos.RevisionUnionHilosPide))))
		} else {
			out = append(out, trunkCheck("conversaciones", "ok", textos.RevisionUnionHilosResueltos, says(textos.RevisionUnionHilosNinguno)))
		}
	}
	out = append(out, trunkCheck("zonas", "info", textos.RevisionUnionZonasTitulo, says(textos.RevisionUnionZonasSiToca)))
	for _, c := range out {
		if c.State == "ok" || c.State == "fail" || c.State == "pending" || c.State == "info" {
			_ = s.q.UpsertProposalCheck(ctx, store.UpsertProposalCheckParams{ProposalID: pr.ID, Rev: int32(pr.Rev), Name: c.Name, State: c.State, Detail: c.Detail})
		}
	}
	return out, nil
}

// clashCheck es la comprobación «aplica» que falla: dónde choca y qué hacer.
func clashCheck(lead saying, clashes []Clash) Check {
	paths := len(clashes)
	check := trunkCheck("aplica", "fail", textos.RevisionUnionYaNoEntra, func(ctx context.Context) string {
		return textos.RevisionUnionChocaDetalle.T(ctx, lead(ctx), textos.RevisionUnionArchivos.T(ctx, paths), textos.RevisionUnionSubeQueRepita.T(ctx))
	})
	check.Clashes = clashes
	return check
}

// ---------- unir ----------

// mergeLockWait es lo que «Unir» espera a cada cerrojo.
const mergeLockWait = 5 * time.Second

// ErrTitleChanged: el título, que va al mensaje del @N, no es el que vio quien une.
var ErrTitleChanged = idioma.NuevoError(textos.RevisionUnionTituloCambio)

type titleChanged struct{ said *Error }

func (t titleChanged) Error() string      { return t.said.Msg }
func (titleChanged) Is(target error) bool { return target == ErrTitleChanged }
func (t titleChanged) Unwrap() error      { return t.said }

// titleSeen rechaza unir un título que quien une no vio: seen es el que tenía delante. Sin él (la API no lo exige), se rechaza si
// el de ahora lo puso alguien que no puede unir y no llegó con la versión que se une.
func (s *Service) titleSeen(ctx context.Context, p store.Project, pr Proposal, seen string) error {
	if seen = cleanTitle(seen); seen != "" {
		if seen != cleanTitle(pr.Title) {
			return titleChanged{diTexto1(textos.RevisionUnionTituloCambioAhora, pr.Title)}
		}
		return nil
	}
	sub := Subject(conv.Project{ID: p.ID}, pr.Number)
	events, err := s.q.ListEvents(ctx, store.ListEventsParams{ProjectID: p.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	if err != nil {
		return err
	}
	var last struct { // el último cambio de título
		Untriaged bool `json:"untriaged"`
		Rev       int  `json:"rev"`
	}
	for _, e := range events {
		if e.Kind != "renamed" {
			continue
		}
		last.Untriaged, last.Rev = false, 0
		if err := json.Unmarshal(e.Data, &last); err != nil {
			return err
		}
	}
	if last.Untriaged && last.Rev != pr.Rev {
		return titleChanged{diTexto2(textos.RevisionUnionTituloAjeno, pr.Title, pr.Rev)}
	}
	return nil
}

// mergeable dice por qué no se puede unir pr, si no se puede; version es la que quien une tenía delante.
func (s *Service) mergeable(ctx context.Context, pr Proposal, version int) error {
	switch {
	case pr.State != StateOpen:
		return decir(func(c context.Context) string {
			return textos.RevisionUnionYaEsta.T(c, pr.Number, StateText(pr.State).T(c))
		})
	case pr.Rev != version:
		return s.versionChanged(ctx, pr, version)
	}
	if err := cmp.Or(draftStop(pr), pendingStop(pr)); err != nil { // falta.go
		return err
	}
	if err := s.inOrder(ctx, pr); err != nil { // encadenada: nada entra antes que lo de abajo (cadena.go)
		return err
	}
	return s.depsMet(ctx, pr) // ni antes que aquello de lo que depende (depende.go)
}

// thaw dice si principal admite cambios ahora (congelado, fuera de horario).
func (s *Service) thaw(ctx context.Context, p store.Project) error {
	if c, ok := s.jig.(interface {
		CheckThaw(ctx context.Context, project, trunk string) error
	}); ok {
		return c.CheckThaw(ctx, p.JigdProject, jigd.Principal)
	}
	return nil
}

// MergeResult dice qué pasó al unir.
type MergeResult struct {
	Tx      uint64
	Pending bool   // una zona protegida retuvo el land: entrará al aprobarse
	Detail  string // para mostrar (p. ej. el id de aprobación)
	// SinCheck es por qué entró sin `check` (jigd.Landed.CheckSkipped).
	SinCheck string
	// Warnings son los avisos de [scan] de lo que se unió: quien une tiene que verlos.
	Warnings []string
}

// Merge une la propuesta: la entra en el tronco como un solo @N con la autoría delegada de jig (P3.1): el autor del registro es
// quien propuso y `merged_by` lo pone el servidor (por el socket es el usuario del sistema que corre jighub; quien pulsó «Unir»
// queda en el motivo y en jighub). Si la propuesta tiene su tronco corto, jig lo injerta (`mergeByGraft`); si no puede tenerlo (cupo
// lleno o una zona retuvo la versión en él), entra sus archivos en principal (`mergeDirect`). En los dos casos entra entera o no
// entra nada. version es la que quien une tenía delante: si ya no es la actual, no se une ni se prueba nada (ErrVersionChanged).
//
// closes son los issues que quien une confirmó: son los únicos que este cambio cierra (su mensaje no se analiza).
func (s *Service) Merge(ctx context.Context, p store.Project, base string, merger store.User, number, version int, closes ...issues.Confirmado) (MergeResult, error) {
	return s.MergeSeen(ctx, p, base, merger, number, version, "", closes...)
}

// MergeSeen es Merge diciendo además el título que se tenía delante (titleSeen).
func (s *Service) MergeSeen(ctx context.Context, p store.Project, base string, merger store.User, number, version int, title string, closes ...issues.Confirmado) (MergeResult, error) {
	pr, err := s.Get(ctx, p, number)
	if err != nil {
		return MergeResult{}, err
	}
	if err := s.mergeable(ctx, pr, version); err != nil { // lo que no se va a unir no toma turno
		return MergeResult{}, err
	}
	// La memoria se espera antes de tomar nada: con los cerrojos puestos no se espera.
	ctx, release, err := s.reserveMerge(ctx, pr)
	if err != nil {
		return MergeResult{}, err
	}
	defer release()
	// Con el cerrojo de la propuesta: ni otra versión entra en el tronco a medio injertar ni dos «Unir» a la vez.
	// Con memoria apartada no se espera a un cerrojo que otro puede tener minutos.
	mu := s.lockFor(pr.ID)
	if !mu.LockWithin(mergeLockWait) {
		return MergeResult{}, pasajero{mu.ocupada(diTexto(textos.RevisionUnionPropuestaOcupada))}
	}
	defer mu.Unlock()
	ver := s.versionLock(pr.ID)
	if !ver.LockWithin(mergeLockWait) {
		return MergeResult{}, pasajero{ver.ocupada(diTexto(textos.RevisionUnionPropuestaOcupada))}
	}
	defer ver.Unlock()
	// La memoria y los cerrojos se esperan: a quien le quitaron el permiso entretanto ya no une. El proyecto se relee: si pasó a
	// privado, el rol de la organización ya no cuenta.
	p, err = s.q.GetProjectByID(ctx, p.ID)
	if errors.Is(err, pgx.ErrNoRows) { // lo borraron durante la espera, y con él la propuesta
		return MergeResult{}, ErrNotFound
	} else if err != nil {
		return MergeResult{}, err
	}
	if err := s.still(ctx, merger.ID, authz.ProjectLand, authz.ProjectRes(p)); err != nil {
		return MergeResult{}, err
	}
	if p.ArchivedAt.Valid { // después del permiso: a quien ya no lo tiene no se le cuenta
		return MergeResult{}, diTexto(textos.RevisionUnionArchivado)
	}
	if pr, err = s.Get(ctx, p, number); err != nil {
		return MergeResult{}, err
	}
	if err := s.mergeable(ctx, pr, version); err != nil {
		return MergeResult{}, err
	}
	// Con el cerrojo de versión el título ya no cambia (Rewrite lo pide): el que se comprueba es el que entra.
	if err := s.titleSeen(ctx, p, pr, title); err != nil {
		return MergeResult{}, err
	}
	if ctx, err = s.underReview(ctx, p, merger, pr); err != nil {
		return MergeResult{}, err
	}
	// Congelado se dice antes de apuntar nada ni de planear la unión; la puerta de jigd lo vuelve a mirar al entrar.
	if err := s.thaw(ctx, p); err != nil {
		return MergeResult{}, err
	}
	if err := s.resolvedGuard(ctx, p, pr.Number); err != nil {
		return MergeResult{}, err
	}
	// Los veredictos (veredictos.go): con el cerrojo de versión puesto, ninguno entra entre esta mirada y la unión.
	_, auto := autoRow(ctx)
	over, err := s.reviewGate(ctx, p, merger, pr, auto)
	if err != nil {
		return MergeResult{}, err
	}
	if err := s.analysisGuard(ctx, p, pr); err != nil { // umbrales de análisis que bloquean (analisis_umbrales.go)
		if auto && IsUserError(err) {
			err = pasajero{err} // el informe puede llegar: la unión pedida no se pierde
		}
		return MergeResult{}, err
	}
	if err := s.stillAuto(ctx, p, pr); err != nil { // «Unir cuando pase» (automerge.go)
		return MergeResult{}, err
	}
	// Si una zona protegida la retiene, al aprobarse se vuelve a preguntar todo con lo de entonces (aprobar.go).
	ctx = heldContext(ctx, merger, over)
	ctx = s.actAs(ctx, p, merger, pr.ID)
	m, tip, err := s.plan(ctx, p, pr)
	if err != nil {
		return MergeResult{}, err
	}
	if bad := m.clashes(); len(bad) > 0 {
		return MergeResult{}, &ErrNeedsUpdate{Tip: tip, Clashes: bad}
	}
	if m.writes() == 0 {
		return MergeResult{}, diTexto2(textos.RevisionUnionNadaQueUnirCierra, number, tip)
	}
	// Lo que sigue espera a jig, que puede tardar minutos: queda apartado solo lo que sigue cargado, y el turno del trabajo
	// grande, para otro. Al contestar jig ya solo se anota, así que no se vuelve a pedir nada.
	tope.Heavy.Yield(ctx, waitWeight(m.loaded()))
	if err := s.mergeFits(ctx, p, merger, pr, m); err != nil { // antes de mandar nada a jig: no se une a medias
		return MergeResult{}, err
	}
	row, note, did := s.syncLocked(ctx, p, merger, number, true)
	if err := ctx.Err(); err != nil { // cortaron antes de pedir nada en principal: no se une
		return MergeResult{}, err
	}
	var res MergeResult
	if did && note == "" && row.ID != uuid.Nil {
		res, err = s.mergeByGraft(ctx, p, base, merger, pr, row, tip, m, closes...)
	} else {
		slog.Info("propuestas: se une sin tronco corto", "proyecto", p.Slug, "propuesta", number, "motivo", note)
		res, err = s.mergeDirect(ctx, p, base, merger, pr, tip, m, closes...)
	}
	// Entró, quedó esperando a una zona o no se sabe: el motivo no se pierde.
	if len(over) > 0 && (res.Tx != 0 || res.Pending || jigd.MaybeDone(err)) {
		s.tellOverride(context.WithoutCancel(ctx), p, pr, merger, over)
	}
	return res, err
}

// MergeText es lo que escribió quien propuso: de ahí salen los `fixes` que se le enseñan a quien une.
func (s *Service) MergeText(ctx context.Context, p store.Project, pr Proposal) (string, error) {
	sub := Subject(s.cp(ctx, p), pr.Number)
	body, err := s.q.GetDescriptionBody(ctx, store.GetDescriptionBodyParams{ProjectID: p.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	return pr.Title + "\n\n" + body, nil
}

// mergeByGraft une la propuesta injertando su tronco corto en `principal` (`graft --squash`: un solo @N con la autoría delegada
// de quien propuso) y cierra el tronco. Antes comprueba que el tronco tiene justo lo que se revisó. La unión la hace jig con lo
// que ya tiene: jighub no manda ningún archivo.
func (s *Service) mergeByGraft(ctx context.Context, p store.Project, base string, merger store.User, pr Proposal, row store.ProposalTrunk, tip uint64, m mergePlan, closes ...issues.Confirmado) (MergeResult, error) {
	det, err := s.trunkDetail(ctx, p.JigdProject, row.Name)
	if err != nil {
		return MergeResult{}, err
	}
	if det.IsClosed() {
		s.markTrunkClosed(ctx, row, "cerrado en jig") // idioma: no (se guarda)
		return MergeResult{}, diTexto1(textos.RevisionUnionTroncoCerrado, row.Name)
	}
	bad, extra, err := s.trunkDiffers(ctx, p, pr, row, det.Tip)
	if errors.Is(err, errTrunkHeavy) { // no se puede comprobar el tronco sin retener demasiado: entran los archivos de la versión
		return s.mergeDirect(ctx, p, base, merger, pr, tip, m, closes...)
	}
	if err != nil {
		return MergeResult{}, err
	}
	if len(bad) > 0 {
		return MergeResult{}, trunkMoved(row.Name, pr.Rev, bad)
	}
	// El injerto se lleva todo lo que el tronco cambió desde su origen: con algo de más, entran solo los archivos de la versión.
	if len(extra) > 0 {
		slog.Warn("propuestas: el tronco corto tiene cambios que no son de la versión; no se injerta", "proyecto", p.Slug, "propuesta", pr.Number, "tronco", row.Name, "rutas", extra)
		return s.mergeDirect(ctx, p, base, merger, pr, tip, m, closes...)
	}
	entra := s.entra(ctx, merger)
	entra.Trunk, entra.To = row.Name, det.Tip
	mark, err := issues.Marcar(ctx, s.q, p.ID, merger.ID, pr.Number, closes, entra) // antes de pedirle nada a jig: el vigilante no puede adelantarse
	if err != nil {
		return MergeResult{}, err
	}
	motive := fmt.Sprintf("Unir %s (propuesta #%d de %s, unida por @%s)", mark, pr.Number, mentionOf(pr.Author.Handle), merger.Handle) // idioma: no (motivo que se guarda en jig); sin el título: jig no se reescribe
	clashes := m.clashes()
	var written []string
	for _, it := range m.items {
		if it.action == actWrite {
			written = append(written, it.change.Path)
		}
	}
	m = mergePlan{} // el injerto no manda archivos: lo cargado se suelta antes de esperarlo
	tope.Heavy.Yield(ctx, waitWeight(0))
	ctx, cancel := jigd.Uncut(ctx)
	defer cancel()
	g, err := s.jig.Graft(ctx, jigd.GraftInput{
		Project: p.JigdProject, Agent: merger.Handle, Motive: motive, Squash: true, Author: pr.Author.Handle, Notes: s.landNotes(ctx, pr, merger, base),
		Source: fmt.Sprintf("%s@2..%s@%d", row.Name, row.Name, det.Tip),
	})
	if err != nil {
		return MergeResult{}, cmp.Or(s.noRoom(ctx, err, p.OrgID, merger.ID), mapLandErr(err, tip, clashes))
	}
	if g.IsPending() {
		s.held(ctx, p, mark, g.Approval)
		return s.markPending(heldOnTrunk(ctx, row.Name), p, merger, pr.Number, g.Approval)
	}
	if g.Tx == 0 || g.NothingToLand {
		return MergeResult{}, diTexto1(textos.RevisionUnionInjertoVacio, row.Name)
	}
	if err := s.afterMerge(ctx, p, merger, pr, g.Tx, map[string]any{"trunk": row.Name}); err != nil {
		return MergeResult{Tx: g.Tx}, err
	}
	return MergeResult{Tx: g.Tx, SinCheck: g.CheckSkipped, Warnings: s.trunkWarnings(ctx, p, row.Name, det.Tip, written)}, nil
}

// trunkWarnings son los avisos con que la versión entró en su tronco corto, de las rutas que se unen: el injerto de jig no los
// repite. Lo que no se pueda leer se anota y no falla una unión que ya entró.
func (s *Service) trunkWarnings(ctx context.Context, p store.Project, trunk string, tip uint64, paths []string) []string {
	j, ok := s.jig.(interface {
		Show(context.Context, string, uint64) (jigd.Show, error)
	})
	if !ok {
		return nil
	}
	var out []string
	for tx := tip; tx >= 2 && tip-tx < 10; tx-- { // @1 es el origen del tronco; cada versión es un cambio más
		sh, err := j.Show(jigd.WithTrunk(ctx, trunk), p.JigdProject, tx)
		if err != nil {
			slog.Warn("propuestas: no se pudieron leer los avisos del tronco corto", "proyecto", p.Slug, "tronco", trunk, "error", err)
			break
		}
		for _, w := range filtro.Warnings(sh.ServerSaw.Warnings) {
			about := func(path string) bool { return strings.HasPrefix(w, path+":") }
			if slices.ContainsFunc(paths, about) && !slices.Contains(out, w) {
				out = append(out, w)
			}
		}
	}
	return out
}

// trunkMoved es la negativa cuando el tronco corto ya no tiene la versión que se revisó.
func trunkMoved(trunk string, rev int, bad []string) error {
	return diTexto3(textos.RevisionUnionTroncoMovido, trunk, rev, strings.Join(bad, ", "))
}

// trunkDiffers compara el tronco corto en tip con la versión actual. bad son las rutas de la versión que no coinciden (contenido,
// existencia o permiso de ejecución); extra, las que el tronco cambió desde su origen y no son de la versión (lo que dejó una
// versión retenida y aprobada después, o un `land` directo en `propuesta/N`).
func (s *Service) trunkDiffers(ctx context.Context, p store.Project, pr Proposal, row store.ProposalTrunk, tip uint64) (bad, extra []string, err error) {
	ops, _, err := s.revisionOps(ctx, p, pr, row)
	if err != nil {
		return nil, nil, err
	}
	tctx := jigd.WithTrunk(ctx, row.Name)
	ours := map[string]bool{}
	for _, op := range ops {
		ours[op.path] = true
		cur, exec, exists, err := s.readBase(tctx, p.JigdProject, tip, op.path)
		if err != nil {
			return nil, nil, err
		}
		if exists == op.del || (exists && (exec != op.exec || !bytes.Equal(cur, op.content))) {
			bad = append(bad, op.path)
		}
	}
	d, err := s.jig.DiffAll(ctx, p.JigdProject, fmt.Sprintf("%s@1..%s@%d", row.Name, row.Name, tip))
	if err != nil {
		return nil, nil, err
	}
	// Una lista a medias no prueba nada.
	if len(d.Files) < d.Matching {
		return nil, nil, diTexto1(textos.RevisionUnionListaAMedias, row.Name)
	}
	for _, f := range d.Files {
		for _, path := range []string{f.Path, f.OldPath} {
			if path != "" && !ours[path] {
				extra = append(extra, path)
			}
		}
	}
	sort.Strings(bad)
	sort.Strings(extra)
	return bad, extra, nil
}

// entra es con qué cuenta se va a pedir la unión: lo mismo que lleva su token hacia jig.
func (s *Service) entra(ctx context.Context, merger store.User) issues.Entra {
	return issues.Entra{Agent: merger.Handle, Responsible: tokens.AccountClaims(ctx, s.q, merger).Responsible}
}

// held ata la marca de la unión a la aprobación que la retiene. Si no se puede anotar, la marca sigue atada a la cuenta y al
// contenido: no se falla una unión que jig ya retuvo.
func (s *Service) held(ctx context.Context, p store.Project, mark, approval string) {
	if err := issues.Retenida(ctx, s.q, p.ID, mark, approval); err != nil {
		slog.Error("propuestas: no se pudo atar la marca a la aprobación", "proyecto", p.Slug, "aprobacion", approval, "error", err)
	}
}

// markPending guarda la aprobación de zona que retiene el land y deja constancia en la conversación.
func (s *Service) markPending(ctx context.Context, p store.Project, merger store.User, number int, approval string) (MergeResult, error) {
	// Se guarda el id de la aprobación (`land` lo devuelve en `approval`): el Watcher lo sigue hasta que jig decida (Reconcile).
	var lost error
	if approval != "" {
		// Antes de marcarla: esperando y sin saber con qué se pulsó, al aprobarse se preguntaría mal.
		if lost = s.saveHeld(ctx, p, number, approval); lost == nil {
			_, lost = s.q.SetProposalPending(ctx, store.SetProposalPendingParams{ProjectID: p.ID, Number: int32(number), PendingApproval: &approval, PendingByID: &merger.ID, PendingByName: &merger.Handle})
		}
	}
	_ = s.conv.RecordEvent(ctx, Subject(s.cp(ctx, p), number), convActor(merger), "proposal_merge_pending", map[string]any{"approval": approval})
	// Unida a mano mientras estaba pedida «cuando pase»: ya no hay nada que esperar. La pedida la quita RunAutoMerge, con aviso.
	if _, auto := autoRow(ctx); !auto {
		if pr, err := s.Get(ctx, p, number); err == nil {
			s.forgetAuto(ctx, pr.ID)
		}
	}
	res := MergeResult{Pending: true, Detail: approval}
	if lost != nil {
		slog.Error("propuestas: jig retuvo la unión y no se pudo anotar", "proyecto", p.Slug, "propuesta", number, "aprobacion", approval, "error", lost)
		return res, diTexto1(textos.RevisionUnionRetenidaSinAnotar, approval)
	}
	return res, nil
}

// mergeDirect une sin tronco corto: un `land` en principal con los archivos calculados sobre la punta y la autoría de quien propuso.
// Si principal avanzó mientras tanto, jig los une en tres vías.
func (s *Service) mergeDirect(ctx context.Context, p store.Project, base string, merger store.User, pr Proposal, tip uint64, m mergePlan, closes ...issues.Confirmado) (MergeResult, error) {
	number := pr.Number
	var ops []fileOp
	for _, it := range m.items {
		switch it.action {
		case actWrite:
			ops = append(ops, fileOp{path: it.change.Path, content: it.content, exec: it.exec})
			if it.change.Op == "rename" && it.change.OldPath != "" {
				ops = append(ops, fileOp{path: it.change.OldPath, del: true})
			}
		case actDelete:
			ops = append(ops, fileOp{path: it.change.Path, del: true})
		}
	}
	entra := s.entra(ctx, merger)
	for _, op := range ops {
		entra.Paths = append(entra.Paths, op.path)
	}
	mark, err := issues.Marcar(ctx, s.q, p.ID, merger.ID, pr.Number, closes, entra)
	if err != nil {
		return MergeResult{}, err
	}
	ctx, cancel := jigd.Uncut(ctx)
	defer cancel()
	landed, err := s.jig.Land(ctx, jigd.LandInput{
		Project: p.JigdProject, Base: tip, Files: landFiles(ops), Agent: merger.Handle, Task: fmt.Sprintf("Unir la propuesta #%d", number), // idioma: no (se guarda en jig)
		Motive: fmt.Sprintf("Unir %s (propuesta #%d de %s)", mark, number, mentionOf(pr.Author.Handle)), Author: pr.Author.Handle, Notes: s.landNotes(ctx, pr, merger, base), // idioma: no (se guarda en jig)
	})
	if err != nil {
		return MergeResult{}, cmp.Or(s.noRoom(ctx, err, p.OrgID, merger.ID), mapLandErr(err, tip, nil))
	}
	switch {
	case landed.NothingToLand:
		return MergeResult{}, diTexto(textos.RevisionUnionNadaQueEntrar)
	case landed.IsPending():
		s.held(ctx, p, mark, landed.Approval)
		return s.markPending(ctx, p, merger, number, landed.Approval)
	}
	if err := s.afterMerge(ctx, p, merger, pr, landed.Tx, nil); err != nil {
		return MergeResult{Tx: landed.Tx}, err
	}
	return MergeResult{Tx: landed.Tx, SinCheck: landed.CheckSkipped, Warnings: filtro.Warnings(landed.Warnings)}, nil
}

// afterMerge deja constancia en jighub de que la propuesta entró como @tx. extra se suma a los datos del evento de la conversación
// (por ejemplo, la aprobación de zona por la que entró).
func (s *Service) afterMerge(ctx context.Context, p store.Project, merger store.User, pr Proposal, tx uint64, extra map[string]any) error {
	t := int64(tx)
	authorship := "delegated"
	by := merger.Handle
	approval, _ := extra["approval"].(string)
	ev := mergeEvent(ctx, audit.ProposalMerged, p, merger, pr.Number, tx, approval)
	_, auto := autoRow(ctx)
	if auto {
		ev.Detail["automatica"] = true
	}
	arg := store.MergeProposalParams{ProjectID: p.ID, Number: int32(pr.Number), MergedTx: &t, MergedByID: &merger.ID, MergedByName: &by, Authorship: &authorship}
	// Lo que valía al unir queda con la unión y con su línea de auditoría.
	if rows, err := s.suggesterApprovals(ctx, p, pr); err != nil {
		slog.Warn("propuestas: no se pudo anotar quién la aprobó habiendo sugerido", "proyecto", p.Slug, "propuesta", pr.Number, "error", err)
	} else if len(rows) > 0 {
		who := make([]string, len(rows))
		for i, r := range rows {
			who[i], arg.BySuggester = r.Handle, append(arg.BySuggester, r.ReviewerID)
		}
		ev.Detail["aprobado_por_sugerencia"] = who
	}
	row, err := s.markMerged(ctx, p, arg, ev)
	if err != nil {
		s.auditUnmarked(ctx, p, merger, pr.Number, tx, approval, err) // en el tronco ya entró
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // otra petición la unió o la cerró a la vez
		}
		return err
	}
	var author uuid.UUID
	if row.AuthorID != nil {
		author = *row.AuthorID
	}
	s.recordAuthorship(ctx, p, "", tx, author, merger.ID)
	s.recordUndo(context.WithoutCancel(ctx), p, pr, tx)
	if approval != "" {
		if err := s.q.DeleteProposalHeldMerge(ctx, store.DeleteProposalHeldMergeParams{ProposalID: row.ID, Approval: approval}); err != nil {
			slog.Warn("propuestas: no se pudo borrar con qué se pulsó «Unir»", "proyecto", p.Slug, "propuesta", pr.Number, "error", err)
		}
	}
	sub := Subject(s.cp(ctx, p), pr.Number)
	data := map[string]any{"tx": tx, "authorship": authorship}
	for k, v := range extra {
		data[k] = v
	}
	if auto {
		data["auto"] = true
	} else {
		s.forgetAuto(ctx, pr.ID) // unida a mano: lo pedido «cuando pase» sobra
	}
	_ = s.conv.RecordEvent(ctx, sub, convActor(merger), "proposal_merged", data)
	// Con la autoría ya anotada: lo que se lleve a otro tronco la copia de aquí.
	s.KickBackports(context.WithoutCancel(ctx), p, row.ID, pr.Number)
	// Jig ya anota el injerto en la ficha del @N; aquí solo se cierra el tronco corto, con el tronco al que entró.
	s.closeTrunkOf(ctx, p, pr.ID, jigd.Principal, "unida como @"+fmt.Sprint(tx)) // idioma: no (se guarda)
	if s.community != nil && row.AuthorID != nil && *row.AuthorID != merger.ID {
		root := *row.AuthorID
		if row.ResponsibleID != nil {
			root = *row.ResponsibleID
		}
		_ = s.community.AddMark(ctx, root, "propuesta-unida", 5, &p.ID, fmt.Sprintf("#%d", pr.Number), pr.Title, &merger.ID) // idioma: no (clase de marca que se guarda)
	}
	var told []uuid.UUID
	if to, ok := recipientOf(row); ok && to != merger.ID {
		told = s.notifyAuthorIn(ctx, p, row, &merger.ID, "@"+merger.Handle, func(ctx context.Context) string { return textos.RevisionAvisoUnio.T(ctx, tx) }, "merged")
	}
	s.tellFollowers(ctx, p, pr.Number, convActor(merger), FollowMerged, told...)
	s.tellDependents(ctx, p, pr.Number, &merger.ID, "@"+merger.Handle, textos.RevisionAvisoUnioDependencia)
	return nil
}

// landNotes son las notas del land: quién propuso, quién unió y de dónde viene.
func (s *Service) landNotes(ctx context.Context, pr Proposal, merger store.User, base string) string {
	var sb strings.Builder
	// Sin el título: jig no se reescribe.
	fmt.Fprintf(&sb, "Propuesta #%d de jighub\n\n", pr.Number)                         // idioma: no (notas que se guardan en jig)
	who := mentionOf(pr.Author.Handle)                                                 // sin el nombre para mostrar: un «cierra #3» en él cerraría esa issue
	fmt.Fprintf(&sb, "- Autor original: %s.\n- Unido por: @%s.\n", who, merger.Handle) // idioma: no (notas que se guardan en jig)
	sb.WriteString(s.originNote(ctx, pr))
	fmt.Fprintf(&sb, "- Hecha sobre @%d, versión %d de la propuesta.\n", pr.BaseTx, pr.Rev) // idioma: no (notas que se guardan en jig)
	if base != "" {
		fmt.Fprintf(&sb, "- Conversación y diff: %s/propuestas/%d\n", strings.TrimRight(base, "/"), pr.Number) // idioma: no (notas que se guardan en jig)
	}
	sb.WriteString("\nAutoría delegada: el autor del land es quien propuso; quien lo unió consta como `merged_by`.\n") // idioma: no (notas que se guardan en jig)
	return sb.String()
}

// originNote es lo que las notas de una unión dicen del proyecto de origen. El historial de jig lo lee quien lee este proyecto,
// vea o no el de origen, y no se reescribe: solo se anota que viene de otro proyecto, sin el rango, y solo si el origen es público
// al pedir la unión (puede dejar de serlo mientras la unión espera a una zona). Si no lo es, o no se puede saber, no se dice nada
// de él; el dato queda en jighub, que comprueba el permiso cada vez que lo enseña.
func (s *Service) originNote(ctx context.Context, pr Proposal) string {
	if pr.Source == nil {
		return ""
	}
	src, err := s.q.GetProjectByID(rls.Maintenance(ctx, "propuestas: si el proyecto de origen es público, para las notas de la unión"), pr.Source.ProjectID) // idioma: no (motivo de RLS)
	if err != nil {
		slog.Warn("propuestas: no se pudo leer el proyecto de origen; la unión no lo menciona", "propuesta", pr.Number, "error", err)
		return ""
	}
	if src.Visibility != authz.VisPublic || src.JigdDoubtMs != nil { // una fila en duda se trata como privada (authz)
		return ""
	}
	return "- Viene de otro proyecto.\n" // idioma: no (notas que se guardan en jig)
}

// ---------- aprobación de zona ----------

// Reconcile mira las propuestas que esperan una aprobación de zona (`pending_approval`) y las resuelve según lo que decidió jig:
// si el cambio entró, la propuesta queda unida con su @N (injerto, aviso a la autora y reputación, como al unirla); si se rechazó o
// no pudo entrar, vuelve a quedar abierta con un evento en la conversación. Devuelve los números de las que cambiaron.
func (s *Service) Reconcile(ctx context.Context, p store.Project) ([]int, error) {
	changed, err := s.lostMerges(ctx, p) // union_perdida.go
	if err != nil {
		return nil, err
	}
	rows, err := s.q.ListPendingProposals(ctx, p.ID)
	if err != nil || len(rows) == 0 {
		return changed, err
	}
	var failed error
	for _, row := range rows {
		id := *row.PendingApproval
		a, err := s.jig.Approval(ctx, p.JigdProject, id)
		switch {
		case err != nil && jigd.IsNotFound(err):
			a = jigd.Approval{ID: id, State: "rejected", Decision: &jigd.ApprovalDecision{Reason: "jig ya no conoce esa aprobación"}} // idioma: no (se guarda)
		case err != nil:
			failed = errors.Join(failed, fmt.Errorf("aprobación %s: %w", id, err)) // idioma: no (va al registro)
			continue                                                               // jig no contesta ahora: quien llama lo repite
		}
		switch a.State {
		case "landed":
			if a.Tx == nil {
				// El tronco ya tenía lo mismo: no hay @N que anotar, así que vuelve a abierta para que alguien la cierre.
				if s.clearPending(ctx, p, row, id, "proposal_merge_blocked", map[string]any{"approval": id, "message": "el tronco ya tenía este contenido"}, says(textos.UnionZonaYaEstaba)) { // idioma: no (se guarda)
					changed = append(changed, int(row.Number))
				}
				continue
			}
			merger := store.User{Handle: derefStr(row.PendingByName)}
			if row.PendingByID != nil {
				if u, err := s.q.GetUser(ctx, *row.PendingByID); err == nil {
					merger = u
				} else {
					merger.ID = *row.PendingByID
				}
			}
			extra := map[string]any{"approval": id}
			if a.Decision != nil && a.Decision.By != "" {
				extra["approved_by"] = a.Decision.By
			}
			if err := s.afterMerge(s.actAs(ctx, p, merger, row.ID), p, merger, fromRow(row), *a.Tx, extra); err != nil {
				return changed, err
			}
			changed = append(changed, int(row.Number))
		case "rejected":
			if why, ok := approvals.RefusedWhy(a); ok { // se rechazó al aprobarla y no dio tiempo a anotarlo (aprobar.go)
				if s.refuseHeld(ctx, p, row, id, func(context.Context) string { return why }) { // lo guardó jig ya escrito
					changed = append(changed, int(row.Number))
				}
				continue
			}
			if err := s.q.VoidChangeMarks(ctx, store.VoidChangeMarksParams{ProjectID: p.ID, Proposal: row.Number}); err != nil {
				return changed, err
			}
			data, what := map[string]any{"approval": id}, says(textos.UnionZonaRechazada)
			if a.Decision != nil {
				data["by"], data["reason"] = a.Decision.By, a.Decision.Reason
			}
			if approvals.Withdrawn(a) {
				data["withdrawn"], what = true, says(textos.UnionZonaRetirada) // sin quién: authz.MembersOnly
			}
			if s.clearPending(ctx, p, row, id, "proposal_merge_rejected", data, what) {
				changed = append(changed, int(row.Number))
			}
		case "blocked":
			if err := s.q.VoidChangeMarks(ctx, store.VoidChangeMarksParams{ProjectID: p.ID, Proposal: row.Number}); err != nil {
				return changed, err
			}
			msg := a.ReportMessage()
			if s.clearPending(ctx, p, row, id, "proposal_merge_blocked", map[string]any{"approval": id, "message": msg}, says(textos.UnionZonaNoPudoEntrar)) {
				changed = append(changed, int(row.Number))
			}
		}
	}
	return changed, failed
}

func derefStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// clearPending devuelve la propuesta a «abierta» (sin aprobación pendiente), deja el evento y avisa a quien la unió y a la autora.
func (s *Service) clearPending(ctx context.Context, p store.Project, row store.Proposal, id, kind string, data map[string]any, what saying) bool {
	if _, err := s.q.ClearProposalPending(ctx, store.ClearProposalPendingParams{ProjectID: p.ID, Number: row.Number, PendingApproval: &id}); err != nil {
		return false
	}
	if err := s.q.DeleteProposalHeldMerge(ctx, store.DeleteProposalHeldMergeParams{ProposalID: row.ID, Approval: id}); err != nil {
		slog.Warn("propuestas: no se pudo borrar con qué se pulsó «Unir»", "proyecto", p.Slug, "propuesta", row.Number, "error", err)
	}
	_ = s.conv.RecordEvent(ctx, Subject(s.cp(ctx, p), int(row.Number)), conv.System, kind, data)
	var to []uuid.UUID
	if row.PendingByID != nil {
		to = append(to, *row.PendingByID)
	}
	if row.AuthorID != nil && (row.PendingByID == nil || *row.AuthorID != *row.PendingByID) {
		to = append(to, *row.AuthorID)
	}
	s.notifyUsers(ctx, p, row, to, func(c context.Context) string { return textos.UnionZonaAvisoPropuesta.T(c, row.Number, what(c)) }, "aprobacion-"+id)
	return true
}

// RefreshChecks vuelve a calcular la comprobación «aplica» de las propuestas abiertas (hasta 100) contra la punta de ahora y
// devuelve los números de las que cambiaron de resultado. Así los filtros «necesitan ponerse al día» y la franja de comprobaciones
// de cada página siguen al tronco sin que alguien abra la propuesta.
func (s *Service) RefreshChecks(ctx context.Context, p store.Project) ([]int, error) {
	ctx = tapado.ComoSistema(ctx) // lo que se guarda es de todos; se tapa al enseñarlo
	rows, err := s.q.ListOpenProposalsForChecks(ctx, store.ListOpenProposalsForChecksParams{ProjectID: p.ID, Limit: 100})
	if err != nil {
		return nil, err
	}
	var changed []int
	sinSitio := 0
	for _, r := range rows {
		before, _ := s.q.ListProposalChecks(ctx, store.ListProposalChecksParams{ProposalID: r.ID, Rev: r.Rev})
		prev := ""
		for _, c := range before {
			if c.Name == "aplica" {
				prev = c.State + "|" + c.Detail
			}
		}
		cs, err := s.Checks(ctx, p, fromRow(r))
		var busy *tope.MemoryError
		if errors.As(err, &busy) { // sin sitio para esta: las demás se recalculan igual
			// Cada «sin sitio» puede haber esperado minutos: a la tercera se deja para el próximo avance del tronco.
			if sinSitio++; sinSitio == 3 {
				break
			}
			continue
		}
		if err != nil {
			return changed, err
		}
		s.tellBroken(ctx, p, fromRow(r), cs)
		for _, c := range cs {
			if c.Name == "aplica" && c.State+"|"+c.Detail != prev {
				changed = append(changed, int(r.Number))
			}
		}
	}
	return changed, nil
}

// notifyUsers avisa a unas personas de un hecho de la propuesta.
func (s *Service) notifyUsers(ctx context.Context, p store.Project, row store.Proposal, to []uuid.UUID, title saying, kind string) {
	if s.hub == nil || len(to) == 0 {
		return
	}
	say := wordings(ctx, func(c context.Context) notify.Wording { return notify.Wording{Title: title(c)} })
	s.publish(ctx, row.AuthorID, notify.Event{
		Project: p, Kind: notify.KindProposal, Targets: to, Actor: row.AuthorName, Subject: subjectOf(row.Number),
		Title: say[idioma.ES].Title, Wordings: say, Href: s.Href(ctx, p, int(row.Number)), Key: fmt.Sprintf("propuesta:%s:%d:%s", p.ID, row.Number, kind),
		Data: map[string]any{"number": row.Number}, Mail: notify.CatMerge,
	})
}
