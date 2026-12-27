package proposals

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/filtro"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/obs"
	"jighub/internal/rls"
	"jighub/internal/runners"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
)

// Propuestas en troncos cortos (P3, opción B). Una propuesta abierta y lista vive en un tronco de jig, `propuesta/N`, que nace
// de `principal@<base>`: cada versión que sube su autora es un `land` en ese tronco (con la autoría delegada de P3.1), de modo que
// el tronco tiene su propia verificación previa, su verde y su cola sin tocar `principal`. Unir es injertar el tronco entero en
// `principal` (`graft --squash`) y cerrarlo. Jig no reabre un tronco cerrado: reabrir una propuesta crea el siguiente
// (`propuesta/N-r2`).
//
// El contenido de la propuesta sigue guardado en jighub (`proposal_changes`): es lo que se ve y se comenta. El tronco es una copia
// que jighub mantiene en jig, siempre nacida de la base de la versión actual: si la base cambia (porque `principal` avanzó y la
// propuesta se puso al día), se abre el siguiente tronco desde ella, porque un injerto desde un origen viejo choca en líneas
// vecinas aunque la propuesta ya esté al día. Si no puede haber tronco (cupo `[trunks] max`), la versión queda en jighub y «Unir»
// entra sus archivos en principal. Lo que pasó queda en «Verificación previa».

// trunkDetail lee un tronco de la lista de jig. `NotFound` si jig no lo conoce.
func (s *Service) trunkDetail(ctx context.Context, project, name string) (jigd.TrunkInfo, error) {
	res, err := s.jig.Trunks(ctx, project)
	if err != nil {
		return jigd.TrunkInfo{}, err
	}
	t, ok := res.Find(name)
	if !ok {
		return jigd.TrunkInfo{}, &jigd.Error{Op: "trunks", Code: "NotFound", Message: "el tronco " + name + " no existe"} // idioma: no (fallo con la forma de los de jig)
	}
	return t, nil
}

// shortState es el estado en memoria de los troncos cortos de un Service.
type shortState struct {
	mu       sync.Mutex
	locks    map[uuid.UUID]*cerrojoPropuesta // un cerrojo por propuesta: dos subidas al mismo tronco no se mezclan (cerrojo.go)
	inline   bool                            // las pruebas lo encienden para que la subida corra en la misma goroutine
	onChange func(p store.Project, number int)
	pending  sync.WaitGroup // subidas en segundo plano
	kicks    kicks          // y las que esperan turno (colas.go)
	leftOpen sync.Map       // uuid del proyecto -> time.Time del último repaso de troncos que jig conserva abiertos
}

// Wait espera las subidas a troncos que están en marcha (al apagarse).
func (s *Service) Wait() { s.short.pending.Wait() }

// SetOnChange conecta el aviso de que el tronco de una propuesta cambió (para refrescar su página en vivo).
func (s *Service) SetOnChange(f func(p store.Project, number int)) { s.short.onChange = f }

// SetTrunkSyncInline hace que subir una propuesta a su tronco corra dentro de la llamada que la provoca, no en una goroutine.
// Solo lo usan las pruebas.
func (s *Service) SetTrunkSyncInline(v bool) { s.short.inline = v }

func (s *Service) changed(p store.Project, number int) {
	if s.short.onChange != nil {
		s.short.onChange(p, number)
	}
}

// TrunkName es el nombre del tronco de una propuesta: `propuesta/N` y, si se reabrió, `propuesta/N-r2`, `-r3`…
func TrunkName(number, gen int) string {
	if gen <= 1 {
		return fmt.Sprintf("propuesta/%d", number)
	}
	return fmt.Sprintf("propuesta/%d-r%d", number, gen)
}

const checkSync = "tronco-sync" // registro del último intento de subir una versión al tronco (no se muestra tal cual)

// mayRun dice si el código de esta versión puede subir al tronco de la propuesta y probarse en el servidor sin más: si un miembro
// aprobó correr las pruebas de esta versión (`ChecksOK` se borra con cada versión nueva), o si quien la propone puede entrar
// cambios en el proyecto. Es el punto común: lo cumplen todas las subidas menos «Unir», que es la aprobación misma.
func (s *Service) mayRun(ctx context.Context, p store.Project, pr Proposal) bool {
	// La aprobación deja de valer si desde entonces el proyecto lo prueba la máquina de otra persona (maquinas.go).
	if pr.ChecksOK != "" {
		if owners, err := s.RunnerOwners(ctx, p); err == nil && RunnerVeto(owners, pr.ChecksOK) == "" {
			return true
		}
	}
	// El código que viene de un proyecto de otra organización pide aprobación aunque lo traiga alguien con permiso, y lo sigue
	// pidiendo en las versiones siguientes. Una fuente que no se ve desde aquí es de fuera.
	if outside, err := s.q.ProposalFromOutside(ctx, store.ProposalFromOutsideParams{ProposalID: pr.ID, OrgID: p.OrgID}); err != nil || outside {
		return false
	}
	if s.access == nil {
		return false
	}
	// Llegó con un token que no deja entrar cambios (insertRevision). Si no se puede leer, pide aprobación.
	if limited, err := s.q.ProposalRunLimited(ctx, pr.ID); err != nil || limited {
		return false
	}
	u, err := s.q.GetUser(ctx, pr.Author.ID)
	if err != nil || u.DisabledAt.Valid {
		return false
	}
	role, err := s.access.ProjectRole(ctx, authz.ActorOf(u), authz.ProjectRes(p))
	return err == nil && role.AtLeast(authz.RoleContributor)
}

// NeedsRunApproval dice si la propuesta abierta espera que un miembro apruebe correr las pruebas de su versión actual.
func (s *Service) NeedsRunApproval(ctx context.Context, p store.Project, pr Proposal) bool {
	return pr.State == StateOpen && !s.mayRun(ctx, p, pr)
}

// kickTrunk sube la versión actual de la propuesta a su tronco sin hacer esperar a quien la provoca: un `land` en el tronco corre
// el `check` del proyecto y puede tardar minutos. wait=false (el Watcher) se salta la propuesta si ya hay una subida en curso.
func (s *Service) kickTrunk(req context.Context, p store.Project, actor store.User, number int, wait bool) {
	// Del contexto de quien la provoca solo se conserva quién es, con los límites de su token.
	who, asked := authz.ActorFrom(req)
	run := func() {
		ctx, cancel := context.WithTimeout(rls.WithOrg(context.Background(), p.OrgID), 15*time.Minute)
		defer cancel()
		if s.short.inline { // corre dentro de la llamada: vale lo que ella apartó, o se esperaría a sí misma
			ctx = tope.Carry(req, ctx)
		}
		var within time.Duration // cuánto se espera el cerrojo con la memoria ya apartada
		if wait {
			within = kickLockWait
		}
		// La memoria se pide antes del cerrojo y antes de decir quién actúa: es del fondo, que espera y no quita sitio a
		// ninguna cuenta. Sin ella no se anota el intento y ReconcileTrunks la vuelve a lanzar.
		attempt := func() (busy bool) {
			ctx, release, err := s.reserveChangeOf(ctx, p, number)
			if err != nil {
				slog.Debug("propuestas: sin sitio para subir la versión al tronco", "proyecto", p.Slug, "propuesta", number, "error", err)
				return false
			}
			defer release()
			if asked {
				ctx = authz.WithActor(ctx, func() authz.Actor { return who })
			}
			synced, busy := s.syncTrunk(ctx, p, actor, number, within)
			if synced {
				s.changed(p, number)
			}
			s.kickAutoMerge(ctx, p, number) // si al subirla se supo que no tendrá verificación, la unión pedida se quita
			return busy
		}
		for attempt() && wait {
			// Otro tiene la propuesta (una unión larga): se la espera sin retener memoria.
			select {
			case <-ctx.Done():
				return
			case <-time.After(kickLockWait):
			}
		}
	}
	if s.short.inline {
		run()
		return
	}
	key := kickKey(p, number)
	if !s.short.kicks.add(key, payerOf(p, actor).key(), run) {
		return
	}
	s.short.pending.Add(1)
	go func() {
		defer s.short.pending.Done()
		defer obs.Rescue("proposals.subida")
		s.short.kicks.drain(key)
	}()
}

// kickLockWait es lo que una subida en segundo plano espera el cerrojo con la memoria apartada, y lo que descansa antes de
// volver a pedirlos.
const kickLockWait = 2 * time.Second

func kickKey(p store.Project, number int) string { return fmt.Sprintf("%s#%d", p.ID, number) }

// trunkRowOf es el último tronco de la propuesta (el vivo, o el último cerrado); ok=false si nunca tuvo.
func (s *Service) trunkRowOf(ctx context.Context, proposalID uuid.UUID) (store.ProposalTrunk, bool, error) {
	row, err := s.q.LatestProposalTrunk(ctx, proposalID)
	if errors.Is(err, pgx.ErrNoRows) {
		return store.ProposalTrunk{}, false, nil
	}
	return row, err == nil, err
}

func (s *Service) recordSync(ctx context.Context, pr Proposal, state, detail string) {
	_ = s.q.UpsertProposalCheck(ctx, store.UpsertProposalCheckParams{ProposalID: pr.ID, Rev: int32(pr.Rev), Name: checkSync, State: state, Detail: detail})
}

// syncTrunk deja el tronco de la propuesta con su versión actual: lo crea si no existe (o si el anterior está cerrado) y entra la
// versión como un `land`. synced=false si no hizo nada (sin tronco en jig o la propuesta no está para subir); busy=true si otro
// tiene la propuesta y no la soltó en within: quien llama no sigue esperando con memoria apartada.
func (s *Service) syncTrunk(ctx context.Context, p store.Project, actor store.User, number int, within time.Duration) (synced, busy bool) {
	pr, err := s.Get(ctx, p, number)
	if err != nil || pr.State != StateOpen || pr.Draft || pr.PendingApproval != "" {
		return false, false
	}
	ctx = s.actAs(ctx, p, actor, pr.ID)
	mu := s.lockFor(pr.ID)
	if !mu.LockWithin(within) {
		return false, true
	}
	defer mu.Unlock()
	_, _, synced = s.syncLocked(ctx, p, actor, number, false)
	return synced, false
}

// syncLocked es la subida al tronco con el cerrojo de la propuesta ya tomado. Devuelve el tronco (ID vacío si no hay), el porqué
// no está listo («» si lo está) y ok=false si no hizo nada. force salta la espera de la aprobación (`mayRun`): solo la usa
// «Unir», y quien une acepta correr sus pruebas.
func (s *Service) syncLocked(ctx context.Context, p store.Project, actor store.User, number int, force bool) (store.ProposalTrunk, string, bool) {
	// Con el cerrojo en la mano se vuelve a leer: otra subida pudo adelantarse.
	pr, err := s.Get(ctx, p, number)
	if err != nil || pr.State != StateOpen || pr.Draft || pr.PendingApproval != "" {
		return store.ProposalTrunk{}, "", false
	}
	// Encadenada con lo de abajo sin entrar: probarla sobre principal no diría nada de cómo va a quedar (cadena.go).
	if s.inOrder(ctx, pr) != nil {
		return store.ProposalTrunk{}, "", false
	}
	// Con el código cerrado (authz/codigo.go), lo que propuso alguien de fuera no llega a jig ni empujado por la administración:
	// llevarlo es una decisión suya, al unir (force).
	if !force {
		reach, err := authz.CheckReachJigd(ctx, authz.Actor{ID: pr.Author.ID})
		if err != nil { // no pude comprobarlo: no se anota nada y se vuelve a intentar
			slog.Warn("propuestas: no se pudo comprobar quién propone", "propuesta", pr.ID, "error", err)
			return store.ProposalTrunk{}, "", false
		}
		if !reach {
			return store.ProposalTrunk{}, authz.CodeClosed, true
		}
	}
	for attempt := 0; attempt < 3; attempt++ {
		row, note, retry := s.syncOnce(ctx, p, actor, pr, force)
		if retry {
			continue
		}
		return row, note, true
	}
	return store.ProposalTrunk{}, "jig siguió cerrando el tronco de la propuesta mientras se subía.", true // idioma: no (solo va al registro)
}

// syncOnce es un intento de syncTrunk; retry=true dice que el tronco estaba cerrado en jig y hay que crear el siguiente.
func (s *Service) syncOnce(ctx context.Context, p store.Project, actor store.User, pr Proposal, force bool) (row store.ProposalTrunk, note string, retry bool) {
	row, have, err := s.trunkRowOf(ctx, pr.ID)
	if err != nil {
		return store.ProposalTrunk{}, s.failSync(ctx, pr, "No se pudo leer la copia de prueba de la propuesta. "+jigd.Plain(err), true), false // idioma: no (solo va al registro)
	}
	// Sin `act_as` no se puede subir nada con su autora: no se abre un tronco que quedaría vacío. No se anota como intento, así
	// que se sube solo en cuanto la instalación tenga el permiso.
	if (!have || row.ClosedAt.Valid || int(row.Rev) != pr.Rev) && !s.DelegatesAuthor(ctx, p) {
		return store.ProposalTrunk{}, ActAsMessage, false
	}
	allowed := force || s.mayRun(ctx, p, pr)
	gen := 1
	if have {
		gen = int(row.Gen) + 1
	}
	// La versión actual está hecha sobre otra base que el origen del tronco: se abre el siguiente desde ella (ver la cabecera).
	if have && !row.ClosedAt.Valid && int(row.Rev) != pr.Rev && uint64(row.OriginTx) != pr.BaseTx && allowed {
		s.retireTrunk(ctx, p, row, fmt.Sprintf("la propuesta se puso al día sobre @%d", pr.BaseTx)) // idioma: no (queda en la historia de jig)
		have = false
	}
	if !have || row.ClosedAt.Valid {
		row, note = s.createTrunk(ctx, p, pr, gen)
		if row.ID == uuid.Nil {
			return row, note, false
		}
	}
	if int(row.Rev) == pr.Rev {
		return row, "", false
	}
	if !allowed {
		note = "Viene de alguien sin permiso para entrar cambios o de otra organización: hasta que quien mantiene el proyecto apruebe correr las pruebas de esta versión («Aprobar correr las pruebas»), el código no se sube al tronco ni se prueba." // idioma: no (se guarda; se traduce al pintar, storedSaid)
		s.recordSync(ctx, pr, "info", note)
		return row, note, false
	}
	row, note, closedByJig := s.landRevision(ctx, p, actor, pr, row)
	return row, note, closedByJig
}

// createTrunk abre en jig el tronco de la generación gen y lo anota. Si no se puede devuelve un tronco vacío y el porqué.
func (s *Service) createTrunk(ctx context.Context, p store.Project, pr Proposal, gen int) (store.ProposalTrunk, string) {
	name := TrunkName(pr.Number, gen)
	in := jigd.TrunkCreateInput{
		Name:    name,
		Purpose: fmt.Sprintf("Propuesta #%d", pr.Number), // sin el título: jig no se reescribe
		Origin:  fmt.Sprintf("principal@%d", pr.BaseTx),
		Keep:    true, // la cierra jighub (30+14 días sin movimiento, unir o cerrar), no el cierre por inactividad de jig
	}
	err := s.jig.TrunkCreate(ctx, p.JigdProject, in)
	var je *jigd.Error
	if errors.As(err, &je) && je.Code == "Conflict" {
		// El nombre ya existe en jig. Solo se aprovecha si es el nacimiento intacto de esta versión (se creó y no se alcanzó a
		// anotar); cerrado, con cambios o de otra base, se pasa al siguiente.
		if det, derr := s.trunkDetail(ctx, p.JigdProject, name); derr == nil {
			if !det.IsClosed() && det.Tip == 1 && det.Origin != nil && det.Origin.Tx == pr.BaseTx {
				err = nil
			} else if gen < 100 {
				return s.createTrunk(ctx, p, pr, gen+1)
			}
		}
	}
	if refusedByRole(err) {
		s.recordSync(ctx, pr, "info", noTrunkRole) // no es un fallo: se une escribiendo en principal
		return store.ProposalTrunk{}, noTrunkRole
	}
	if err != nil {
		return store.ProposalTrunk{}, s.failSync(ctx, pr, trunkCreateWhy(err), errors.Is(err, jigd.ErrUnavailable))
	}
	row, err := s.q.InsertProposalTrunk(ctx, store.InsertProposalTrunkParams{ProposalID: pr.ID, Gen: int32(gen), Name: name, OriginTx: int64(pr.BaseTx)})
	if err != nil {
		if last, ok, e2 := s.trunkRowOf(ctx, pr.ID); e2 == nil && ok && !last.ClosedAt.Valid {
			return last, "" // otra petición lo anotó a la vez
		}
		return store.ProposalTrunk{}, s.failSync(ctx, pr, "No se pudo guardar la copia de prueba de la propuesta. "+jigd.Plain(err), true) // idioma: no (solo va al registro)
	}
	return row, ""
}

func trunkCreateWhy(err error) string {
	var je *jigd.Error
	if errors.As(err, &je) && je.Code == "TrunkLimit" {
		slog.Warn("propuestas: jig no abre más troncos ([trunks] max en jig.toml)", "error", err)
		return "El proyecto tiene demasiadas propuestas abiertas para preparar otra copia de prueba. La propuesta sigue guardada y se puede unir igual; la copia se preparará cuando haya sitio y subas una versión nueva." // idioma: no (se guarda; se traduce al pintar, storedSaid)
	}
	return "No se pudo preparar la copia de prueba de la propuesta. " + jigd.Plain(err) // idioma: no (se guarda; se traduce al pintar, storedSaid)
}

// failSync anota que el intento falló y devuelve el texto. transient: no se anota como intento hecho (se vuelve a probar solo).
func (s *Service) failSync(ctx context.Context, pr Proposal, why string, transient bool) string {
	if !transient {
		s.recordSync(ctx, pr, "fail", why)
	}
	slog.Debug("propuestas: tronco corto", "propuesta", pr.Number, "motivo", why)
	return why
}

// publicRefusal es la negativa tal como se anota en la propuesta, que la ve quien la ve a ella: lo retenido por una clave no
// dice de qué tipo es ni dónde está.
func publicRefusal(err error) (string, bool) {
	msg, ok := filtro.Refusal(err)
	var je *jigd.Error
	if ok && errors.As(err, &je) && je.Code == jigd.CodeSecretHeld {
		msg = "La versión no entró en la copia de prueba: el proyecto la retuvo al revisarla. Quien mantiene el proyecto ve el motivo en Claves." // idioma: no (se guarda; se traduce al pintar, storedSaid)
	}
	return msg, ok
}

// fileOp es lo que hay que dejar en un tronco: un archivo con su contenido o su borrado.
type fileOp struct {
	path    string
	content []byte
	exec    bool
	del     bool
}

// errTrunkHeavy: devolver al tronco lo que ya no toca la versión cuesta más de lo que se retiene por propuesta.
var errTrunkHeavy = errors.New("propuestas: el tronco arrastra demasiado de versiones anteriores") // idioma: no (solo va al registro)

// revisionOps calcula lo que el tronco necesita para quedar con la versión actual: los archivos de la versión y, de lo que
// versiones anteriores tocaron y esta ya no, el contenido de su origen. Devuelve también las rutas que el tronco ya tocó.
func (s *Service) revisionOps(ctx context.Context, p store.Project, pr Proposal, row store.ProposalTrunk) ([]fileOp, []string, error) {
	changes, err := s.changesFull(ctx, pr)
	if err != nil {
		return nil, nil, err
	}
	touched := map[string]bool{}
	var ops []fileOp
	for _, c := range changes {
		touched[c.Path] = true
		switch c.Op {
		case "delete":
			ops = append(ops, fileOp{path: c.Path, del: true})
		case "rename":
			touched[c.OldPath] = true
			ops = append(ops, fileOp{path: c.Path, content: c.content, exec: c.Executable}, fileOp{path: c.OldPath, del: true})
		default:
			ops = append(ops, fileOp{path: c.Path, content: c.content, exec: c.Executable})
		}
	}
	if len(row.Paths) > 4*CurrentLimits().Files { // dos versiones enteras, con sus renombres
		return nil, nil, errTrunkHeavy
	}
	restored := 0
	for _, path := range row.Paths {
		if touched[path] {
			continue
		}
		cur, exec, exists, err := s.readBase(ctx, p.JigdProject, uint64(row.OriginTx), path)
		if err != nil {
			return nil, nil, err
		}
		if restored += len(cur); restored > CurrentLimits().Total {
			return nil, nil, errTrunkHeavy
		}
		if exists {
			ops = append(ops, fileOp{path: path, content: cur, exec: exec})
		} else {
			ops = append(ops, fileOp{path: path, del: true})
		}
	}
	all := map[string]bool{}
	for _, path := range row.Paths {
		all[path] = true
	}
	for path := range touched {
		all[path] = true
	}
	paths := make([]string, 0, len(all))
	for path := range all {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	return ops, paths, nil
}

// landFiles son los archivos de un `land`, uno por ruta: si una se escribe y se borra, manda la escritura.
func landFiles(ops []fileOp) []jigd.LandFile {
	at := map[string]int{}
	var out []jigd.LandFile
	for _, op := range ops {
		f := jigd.LandFile{Path: op.path, Content: op.content, Exec: op.exec, Delete: op.del}
		i, seen := at[op.path]
		switch {
		case !seen:
			at[op.path] = len(out)
			out = append(out, f)
		case !op.del:
			out[i] = f
		}
	}
	return out
}

// landRevision entra la versión actual de la propuesta como un `land` en su tronco. closed=true dice que jig tenía el tronco
// cerrado (ya se anotó): quien llama crea el siguiente.
func (s *Service) landRevision(ctx context.Context, p store.Project, actor store.User, pr Proposal, row store.ProposalTrunk) (store.ProposalTrunk, string, bool) {
	ops, paths, err := s.revisionOps(ctx, p, pr, row)
	if errors.Is(err, errTrunkHeavy) { // se parte de un tronco nuevo, que no arrastra nada
		s.retireTrunk(ctx, p, row, "arrastraba demasiado de versiones anteriores") // idioma: no (queda en la historia de jig)
		return row, "", true
	}
	if err != nil {
		return row, s.failSync(ctx, pr, "No se pudieron preparar los archivos de la versión. "+jigd.Plain(err), errors.Is(err, jigd.ErrUnavailable)), false // idioma: no (se guarda; se traduce al pintar, storedSaid)
	}
	tctx := jigd.WithTrunk(ctx, row.Name)
	last, err := s.jig.Log(tctx, p.JigdProject, 0, 0, 1)
	if err != nil {
		return row, s.failSync(ctx, pr, "No se pudo leer la copia de prueba. "+jigd.Plain(err), errors.Is(err, jigd.ErrUnavailable)), false // idioma: no (se guarda; se traduce al pintar, storedSaid)
	}
	// jig no borra lo que no está: lo que una versión anterior ya quitó del tronco no se vuelve a pedir.
	var needed []fileOp
	for _, op := range ops {
		if op.del {
			_, _, exists, err := s.readBase(tctx, p.JigdProject, last.Tip, op.path)
			if err != nil {
				return row, s.failSync(ctx, pr, "No se pudo leer "+op.path+". "+jigd.Plain(err), errors.Is(err, jigd.ErrUnavailable)), false // idioma: no (se guarda; se traduce al pintar, storedSaid)
			}
			if !exists {
				continue
			}
		}
		needed = append(needed, op)
	}
	landed := jigd.Landed{NothingToLand: true}
	if len(needed) > 0 {
		mark, merr := issues.Marcar(ctx, s.q, p.ID, actor.ID, pr.Number, nil, issues.Entra{}) // una copia de prueba no cierra nada, ni si se injerta a mano
		if merr != nil {
			return row, s.failSync(ctx, pr, "No se pudo preparar la copia de prueba.", true), false // idioma: no (solo va al registro)
		}
		in := jigd.LandInput{
			Project: p.JigdProject, Trunk: row.Name, Base: last.Tip, Files: landFiles(needed), Agent: actor.Handle, Notes: s.revisionNotes(pr),
			Task:   fmt.Sprintf("Propuesta #%d, versión %d", pr.Number, pr.Rev),                            // idioma: no (queda en la historia de jig)
			Motive: fmt.Sprintf("Copia de prueba %s (propuesta #%d, versión %d)", mark, pr.Number, pr.Rev), // idioma: no (queda en la historia de jig)
		}
		if pr.Author.Handle != actor.Handle {
			in.Author = pr.Author.Handle // autoría delegada (P3.1): necesita `act_as` en jig
		}
		landed, err = s.jig.Land(ctx, in)
	}
	if err != nil {
		if msg, ok := publicRefusal(err); ok {
			return row, s.failSync(ctx, pr, msg, false), false
		}
		var je *jigd.Error
		if errors.As(err, &je) {
			switch je.Code {
			case "Closed":
				s.markTrunkClosed(ctx, row, "cerrado en jig") // idioma: no (queda en la historia de jig)
				return row, "", true
			case "Forbidden":
				return row, s.failSync(ctx, pr, forbidden(je).Error(), false), false
			case "CheckFailed":
				why := s.failSync(ctx, pr, "La versión no entró en la copia de prueba. "+jigd.Plain(err), false) // idioma: no (se guarda; se traduce al pintar, storedSaid)
				s.tellBroken(ctx, p, pr, []Check{{Name: "verde", State: "fail", Title: titleVerifyFailed, Detail: why}})
				return row, why, false
			}
		}
		return row, s.failSync(ctx, pr, "La versión no entró en la copia de prueba. "+jigd.Plain(err), errors.Is(err, jigd.ErrUnavailable)), false // idioma: no (se guarda; se traduce al pintar, storedSaid)
	}
	if landed.IsPending() {
		note := "Una zona protegida retuvo la versión en el tronco de la propuesta, así que no tiene verificación previa. No hace falta nada ahora: al unirla se pide la aprobación en «Aprobaciones»." // idioma: no (se guarda; se traduce al pintar, storedSaid)
		s.recordSync(ctx, pr, "info", note)                                                                                                                                                             // no es un fallo: la propuesta se une escribiendo en principal
		return row, note, false
	}
	if !landed.NothingToLand {
		// El @N es del tronco de la propuesta: lo escribió su autora y lo subió quien actúa.
		s.recordAuthorship(ctx, p, row.Name, landed.Tx, pr.Author.ID, actor.ID)
	}
	tip := landed.Tx
	if landed.NothingToLand || tip == 0 {
		tip = max(uint64(row.Tip), last.Tip)
	}
	if err := s.q.SetProposalTrunkLanded(ctx, store.SetProposalTrunkLandedParams{ID: row.ID, Rev: int32(pr.Rev), Tip: int64(tip), Paths: paths}); err != nil {
		return row, s.failSync(ctx, pr, "La versión entró pero no se pudo guardar el resultado. "+jigd.Plain(err), true), false // idioma: no (solo va al registro)
	}
	row.Rev, row.Tip, row.Paths = int32(pr.Rev), int64(tip), paths
	s.recordSync(ctx, pr, "ok", fmt.Sprintf("Versión %d entrada en %s como @%d.", pr.Rev, row.Name, tip)) // idioma: no (registro del intento, no se enseña)
	return row, "", false
}

// revisionNotes son las notas de la copia de prueba. No dicen nada de un proyecto de origen: se escriben antes de unir, cuando
// aún no se sabe si será público entonces, y lo lee quien lee este proyecto (originNote).
func (s *Service) revisionNotes(pr Proposal) string {
	var sb strings.Builder
	// Sin el título: jig no se reescribe.
	fmt.Fprintf(&sb, "Propuesta #%d de jighub\n\n", pr.Number)                                                       // idioma: no (queda en la historia de jig)
	who := "@" + pr.Author.Handle                                                                                    // como en landNotes
	fmt.Fprintf(&sb, "- Autor original: %s.\n- Versión %d, hecha sobre @%d de principal.\n", who, pr.Rev, pr.BaseTx) // idioma: no (queda en la historia de jig)
	return sb.String()
}

// markTrunkClosed anota en jighub que el tronco ya está cerrado (en jig o por nosotros).
func (s *Service) markTrunkClosed(ctx context.Context, row store.ProposalTrunk, why string) {
	_, _ = s.q.CloseProposalTrunk(ctx, store.CloseProposalTrunkParams{ID: row.ID, CloseReason: why})
}

// retireTrunk cierra un tronco de propuesta en jighub y en jig. Los fallos de jig no se propagan: el tronco cerrado en jighub ya
// no cuenta y, si jig lo conserva abierto, closeLeftOpen lo vuelve a intentar.
func (s *Service) retireTrunk(ctx context.Context, p store.Project, row store.ProposalTrunk, reason string) {
	if _, err := s.q.CloseProposalTrunk(ctx, store.CloseProposalTrunkParams{ID: row.ID, CloseReason: reason}); err != nil {
		return
	}
	s.closeInJig(ctx, p, jigd.TrunkCloseInput{Name: row.Name, Reason: reason})
}

// closeInJig cierra en jig un tronco que jighub ya retiró, firmado por quien hace la petición. Por red esa persona puede no poder
// escribir (cierra su propuesta desde fuera) o no haber nadie (el vigilante): entonces lo cierra jighub, sin firmar por nadie.
func (s *Service) closeInJig(ctx context.Context, p store.Project, in jigd.TrunkCloseInput) {
	err := s.jig.TrunkClose(asRequester(ctx), p.JigdProject, in)
	// Cualquier negativa de permiso vale (el emisor, la puerta de jighub o jigd): el respaldo no puede más que cerrar este tronco.
	var je *jigd.Error
	if errors.As(err, &je) && je.Code == "Forbidden" {
		s.closeByJighub(ctx, p, in)
		return
	}
	logCloseFailure(p, in.Name, err)
}

// closeByJighub cierra con la identidad de jighub un tronco ya retirado.
func (s *Service) closeByJighub(ctx context.Context, p store.Project, in jigd.TrunkCloseInput) {
	// La misma regla que el emisor, que por el socket local no está: si ese nombre tiene una fila viva en ese proyecto de jigd
	// (que la base solo exige único dentro de cada organización), no se toca.
	retired, err := s.q.ProposalTrunkRetired(rls.Maintenance(ctx, "propuestas: un nombre de tronco no puede estar vivo"), // idioma: no (solo va al registro)
		store.ProposalTrunkRetiredParams{JigdProject: p.JigdProject, Name: in.Name})
	if err != nil || !retired {
		return
	}
	logCloseFailure(p, in.Name, s.jig.CloseRetiredTrunk(ctx, p.JigdProject, in))
}

func logCloseFailure(p store.Project, trunk string, err error) {
	if err != nil && !jigd.IsNotFound(err) && !jigd.IsClosedTrunk(err) {
		slog.Warn("propuestas: no se pudo cerrar el tronco en jig", "proyecto", p.Slug, "tronco", trunk, "error", err)
	}
}

// leftOpenEvery es cada cuánto, como máximo, se mira si jig conserva abiertos troncos que jighub ya retiró.
const leftOpenEvery = time.Hour

// closeLeftOpen cierra esos troncos: un cierre que falló o que nadie pudo firmar en su momento.
func (s *Service) closeLeftOpen(ctx context.Context, p store.Project) {
	now := s.now()
	if last, ok := s.short.leftOpen.Load(p.ID); ok && now.Sub(last.(time.Time)) < leftOpenEvery {
		return
	}
	s.short.leftOpen.Store(p.ID, now)
	res, err := s.jig.Trunks(ctx, p.JigdProject)
	if err != nil {
		slog.Debug("propuestas: no se pudieron leer los troncos sin cerrar", "proyecto", p.Slug, "error", err)
		return
	}
	var open []string
	for _, t := range res.Trunks {
		if !t.IsClosed() && t.Name != jigd.Principal {
			open = append(open, t.Name)
		}
	}
	if len(open) == 0 {
		return
	}
	rows, err := s.q.ListRetiredProposalTrunks(ctx, store.ListRetiredProposalTrunksParams{ProjectID: p.ID, Names: open})
	if err != nil {
		return
	}
	for _, r := range rows {
		s.closeByJighub(ctx, p, jigd.TrunkCloseInput{Name: r.Name, Reason: r.CloseReason})
	}
}

// closeTrunkOf cierra el tronco vivo de la propuesta (si lo hay), en jighub y en jig, a petición de alguien.
func (s *Service) closeTrunkOf(ctx context.Context, p store.Project, proposalID uuid.UUID, graftedTo, reason string) {
	if name, ok := s.retireTrunkOf(ctx, proposalID, reason); ok {
		s.closeInJig(ctx, p, jigd.TrunkCloseInput{Name: name, GraftedTo: graftedTo, Reason: reason})
	}
}

// retireTrunkOf da por cerrado en jighub el tronco vivo de la propuesta y devuelve su nombre; false si no tenía.
func (s *Service) retireTrunkOf(ctx context.Context, proposalID uuid.UUID, reason string) (string, bool) {
	row, have, err := s.trunkRowOf(ctx, proposalID)
	if err != nil || !have || row.ClosedAt.Valid {
		return "", false
	}
	if _, err := s.q.CloseProposalTrunk(ctx, store.CloseProposalTrunkParams{ID: row.ID, CloseReason: reason}); err != nil {
		return "", false
	}
	return row.Name, true
}

// ---------- lo que ve la página: verificación previa ----------

// trunkChecks son las comprobaciones que salen del tronco de la propuesta: «Verificación previa» (verde del tronco) y, si hay
// tronco, cuánto avanzó `principal` desde que nació. principalTip es la punta de ahora de `principal` (0 si no se pudo leer).
func (s *Service) trunkChecks(ctx context.Context, p store.Project, pr Proposal, principalTip uint64) []Check {
	row, have, err := s.trunkRowOf(ctx, pr.ID)
	if err != nil {
		return []Check{trunkCheck("verde", "pending", textos.RevisionTroncoVerificacionPrevia, saysPlain(textos.RevisionTroncoCopiaNoSeLeyo, err))}
	}
	attempt := s.lastCheck(ctx, pr, checkSync)
	if (!have || row.ClosedAt.Valid || int(row.Rev) != pr.Rev) && !pr.Draft && !s.DelegatesAuthor(ctx, p) {
		return []Check{trunkCheck("verde", "info", textos.RevisionTroncoVerificacionPrevia, says(textos.RevisionTroncoSinPermisoAutoria))}
	}
	if !have || row.ClosedAt.Valid {
		why := says(textos.RevisionTroncoSinTroncoTodavia)
		switch {
		case pr.Draft:
			why = says1(textos.RevisionTroncoTroncoDeBorrador, TrunkName(pr.Number, 1))
		case attempt != nil:
			why = storedSaid(attempt.Detail)
		case have:
			why = says1(textos.RevisionTroncoTroncoCerradoSiguiente, row.Name)
		}
		quien, state := s.quienPrueba(ctx, p, ""), "pending"
		// Recién abierta o en borrador, sin quien pruebe no hay resultado que esperar: como con el tronco ya creado.
		if attempt == nil && (quien == jigd.PruebasNadie || quien == jigd.PruebasAMano || quien == jigd.PruebasAlConectar) {
			state = "info"
		}
		return []Check{trunkCheck("verde", state, textos.RevisionTroncoVerificacionPrevia, followedBy(why, alUnir(quien)))}
	}
	var out []Check
	det, err := s.trunkDetail(ctx, p.JigdProject, row.Name)
	switch {
	case err != nil && jigd.IsNotFound(err):
		out = append(out, trunkCheck("verde", "pending", textos.RevisionTroncoVerificacionPrevia, says(textos.RevisionTroncoCopiaYaNoExiste)))
	case err != nil:
		out = append(out, trunkCheck("verde", "pending", textos.RevisionTroncoVerificacionPrevia, saysPlain(textos.RevisionTroncoCopiaNoSeLeyo, err)))
	case int(row.Rev) < pr.Rev:
		detail := says2(textos.RevisionTroncoSubiendoVersion, pr.Rev, row.Name)
		state := "pending"
		if attempt != nil && attempt.State != "ok" {
			detail = storedSaid(attempt.Detail)
			if attempt.State == "fail" || attempt.State == "info" {
				state = attempt.State
			}
		}
		out = append(out, trunkCheck("verde", state, textos.RevisionTroncoVerificacionPrevia, detail))
	case det.HasIncident():
		out = append(out, trunkCheck("verde", "fail", textos.RevisionTroncoVerificacionFallo, says2(textos.RevisionTroncoIncidenteEnTronco, row.Name, any(det.Tip))))
	case verified(det, row):
		out = append(out, trunkCheck("verde", "ok", textos.RevisionTroncoVerificacionVerde, says2(textos.RevisionTroncoPasoVerificacion, row.Name, any(row.Tip))))
	default:
		last := says(textos.RevisionTroncoVerdeNinguno)
		if det.Green != nil {
			at := fmt.Sprintf("@%d", *det.Green)
			last = func(context.Context) string { return at }
		}
		state := "pending"
		detail := saying(func(ctx context.Context) string {
			return textos.RevisionTroncoProbandoTronco.T(ctx, row.Name, row.Tip, last(ctx))
		})
		v, verr := s.jig.VerifyStatus(jigd.WithTrunk(ctx, row.Name), p.JigdProject)
		if running := verr == nil && len(v.Running) > 0 && string(v.Running) != "null"; !running {
			switch jigd.QuienPrueba(ctx, v, verr, runners.TestersOf(s.q), p.ID) {
			case jigd.PruebasAMano:
				state, detail = "info", says2(textos.RevisionTroncoSinProbarAMano, row.Name, any(row.Tip))
			case jigd.PruebasNadie:
				state, detail = "info", says2(textos.RevisionTroncoSinProbarNadie, row.Name, any(row.Tip))
			case jigd.PruebasAlConectar:
				state, detail = "info", says2(textos.RevisionTroncoSinProbarAlConectar, row.Name, any(row.Tip))
			case jigd.PruebasNoSeSabe:
				detail = func(ctx context.Context) string {
					return textos.RevisionTroncoTodaviaSinVerde.T(ctx, row.Name, row.Tip, last(ctx))
				}
			}
		}
		out = append(out, trunkCheck("verde", state, textos.RevisionTroncoVerificacionPrevia, detail))
	}
	detail := says2(textos.RevisionTroncoViveEnTronco, row.Name, any(row.OriginTx))
	if principalTip > uint64(row.OriginTx) {
		ahead := changesN(principalTip - uint64(row.OriginTx))
		detail = followedBy(detail, func(ctx context.Context) string {
			return textos.RevisionTroncoPrincipalAvanzo.T(ctx, ahead(ctx), principalTip)
		})
	}
	if pending := det.PendingCount(); err == nil && pending > 0 {
		n := changesN(pending)
		detail = followedBy(detail, func(ctx context.Context) string { return textos.RevisionTroncoSinInjertarEnPrincipal.T(ctx, n(ctx)) })
	}
	out = append(out, trunkCheck("tronco", "info", textos.RevisionTroncoTroncoCortoTitulo, detail))
	return out
}

// ---------- en cada paso del Watcher ----------

// ReconcileTrunks pone al día las propuestas con lo que jig sabe de sus troncos: avisa de los cambios de punta, verde o incidente,
// recrea el tronco que alguien cerró en jig y reintenta subir las versiones que aún no se intentaron. Devuelve los números de las propuestas que cambiaron.
func (s *Service) ReconcileTrunks(ctx context.Context, p store.Project) ([]int, error) {
	s.closeLeftOpen(ctx, p)
	var changed []int
	rows, err := s.q.ListOpenProposalTrunks(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	if len(rows) > 0 {
		res, err := s.jig.Trunks(ctx, p.JigdProject)
		if err != nil {
			return nil, err
		}
		byName := map[string]jigd.TrunkInfo{}
		for _, t := range res.Trunks {
			byName[t.Name] = t
		}
		for _, r := range rows {
			info, found := byName[r.Name]
			if !found {
				continue
			}
			if info.IsClosed() {
				if s.trunkClosedInJig(ctx, p, r, info) {
					changed = append(changed, int(r.ProposalNumber))
				}
				continue
			}
			green := "-"
			if info.Green != nil {
				green = fmt.Sprint(*info.Green)
			}
			key := fmt.Sprintf("%d/%s/%t", info.Tip, green, info.HasIncident())
			if key != r.Seen {
				_ = s.q.SetProposalTrunkSeen(ctx, store.SetProposalTrunkSeenParams{ID: r.ID, Seen: key})
				if r.Seen != "" {
					changed = append(changed, int(r.ProposalNumber))
				}
				s.recheck(ctx, p, int(r.ProposalNumber))
			}
		}
	}
	// Se miran más de las que se lanzan: las que ya esperan hueco no tapan a las de otras cuentas.
	pending, err := s.q.ListProposalsWithoutTrunkTry(ctx, store.ListProposalsWithoutTrunkTryParams{ProjectID: p.ID, Limit: 200})
	if err != nil {
		return changed, err
	}
	launched := 0
	for _, n := range pending {
		if launched == 3 {
			break
		}
		if s.short.kicks.queued(kickKey(p, int(n))) {
			continue
		}
		pr, err := s.Get(ctx, p, int(n))
		if err != nil {
			continue
		}
		author, err := s.q.GetUser(ctx, pr.Author.ID)
		if err != nil {
			continue
		}
		s.kickTrunk(ctx, p, author, pr.Number, false)
		launched++
	}
	return changed, nil
}

// trunkClosedInJig trata un tronco que alguien cerró en jig: la propuesta sigue abierta y se le crea el siguiente. jig no cierra
// estos troncos por inactividad (se crean con `keep`): el único cierre por falta de movimiento es CloseStale.
func (s *Service) trunkClosedInJig(ctx context.Context, p store.Project, r store.ListOpenProposalTrunksRow, info jigd.TrunkInfo) bool {
	if _, err := s.q.CloseProposalTrunk(ctx, store.CloseProposalTrunkParams{ID: r.ID, CloseReason: "jig: " + info.ClosedReason}); err != nil {
		return false // otra petición lo cerró a la vez
	}
	pr, err := s.Get(ctx, p, int(r.ProposalNumber))
	if err != nil {
		return true
	}
	if author, err := s.q.GetUser(ctx, pr.Author.ID); err == nil {
		s.kickTrunk(ctx, p, author, pr.Number, false)
	}
	return true
}

func changesN(n uint64) saying {
	return func(ctx context.Context) string { return textos.RevisionTroncoNCambios.T(ctx, int(n)) }
}

// trunkCheck es una comprobación que sale del tronco: Title y Detail en español, que es lo que leen la API y MCP y lo que
// compara el dominio, y con ellos cómo se dicen en la web (Check.In).
func trunkCheck(name, state string, title idioma.Texto, detail saying) Check {
	return Check{Name: name, State: state, Title: title.En(idioma.ES), Detail: detail.es(),
		say: func(ctx context.Context) (string, string) { return title.T(ctx), detail(ctx) }}
}

// In es la comprobación como la lee quien mira la web. Solo cambia lo que nadie reescribió después.
func (c Check) In(ctx context.Context) Check {
	if c.say == nil {
		return c
	}
	title, detail := c.say(idioma.Con(context.Background(), "es"))
	theirTitle, theirDetail := c.say(ctx)
	if c.Title == title {
		c.Title = theirTitle
	}
	if c.Detail == detail {
		c.Detail = theirDetail
	}
	return c
}

func followedBy(a, b saying) saying {
	return func(ctx context.Context) string { return a(ctx) + b(ctx) }
}

// saysPlain es t seguido de lo que jig dijo del fallo.
func saysPlain(t idioma.Texto, err error) saying {
	return func(ctx context.Context) string { return t.T(ctx) + jigd.Plain(err) }
}

// storedSaid es un motivo ya guardado (recordSync, en español) en el idioma de ctx, si es de los que se escriben aquí.
func storedSaid(detail string) saying {
	return func(ctx context.Context) string {
		for _, t := range []idioma.Texto{textos.RevisionTroncoCopiaRetenida, textos.RevisionTroncoCopiaDemasiadas, textos.RevisionTroncoCopiaDeFuera, textos.RevisionTroncoCopiaSinPermiso, textos.RevisionTroncoCopiaEnZona} {
			if t.En(idioma.ES) == detail {
				return t.T(ctx)
			}
		}
		// Los de delante de lo que dijo jig; el más corto, al final.
		for _, t := range []idioma.Texto{textos.RevisionTroncoCopiaPropuestaNoSeLeyo, textos.RevisionTroncoCopiaNoSeLeyo, textos.RevisionTroncoCopiaNoSePreparo, textos.RevisionTroncoCopiaArchivosNoSePrepararon,
			textos.RevisionTroncoCopiaNoEntro, textos.RevisionTroncoCopiaNoSeLeyoArchivo} {
			if rest, ok := strings.CutPrefix(detail, t.En(idioma.ES)); ok {
				return t.T(ctx) + rest
			}
		}
		return detail
	}
}

// quienPrueba dice quién va a probar lo que entre en ese tronco («» es principal).
func (s *Service) quienPrueba(ctx context.Context, p store.Project, trunk string) jigd.Pruebas {
	v, err := s.jig.VerifyStatus(jigd.WithTrunk(ctx, trunk), p.JigdProject)
	return jigd.QuienPrueba(ctx, v, err, runners.TestersOf(s.q), p.ID)
}

// alUnir es lo que se puede decir sobre las pruebas de una propuesta que todavía no entró.
func alUnir(quien jigd.Pruebas) saying {
	switch quien {
	case jigd.PruebasSolas:
		return says(textos.RevisionTroncoAlUnirSePrueba)
	case jigd.PruebasAMano:
		return says(textos.RevisionTroncoAlUnirAMano)
	case jigd.PruebasAlConectar:
		return func(ctx context.Context) string { return " " + textos.RevisionTroncoProbaraAlConectar.T(ctx) }
	case jigd.PruebasNadie:
		return func(ctx context.Context) string { return " " + textos.RevisionTroncoNadiePrueba.T(ctx) }
	}
	return func(context.Context) string { return "" }
}

// yaUnida es lo mismo para una que ya entró como @tx.
func yaUnida(quien jigd.Pruebas, tx uint64) saying {
	switch quien {
	case jigd.PruebasSolas:
		return says1(textos.RevisionTroncoYaEntroSePrueba, tx)
	case jigd.PruebasAMano:
		return says1(textos.RevisionTroncoYaEntroAMano, tx)
	case jigd.PruebasAlConectar:
		return func(ctx context.Context) string {
			return textos.RevisionTroncoYaEntroMiraSiSeProbo.T(ctx, textos.RevisionTroncoProbaraAlConectar.T(ctx), tx)
		}
	case jigd.PruebasNadie:
		return says(textos.RevisionTroncoNadiePrueba)
	}
	return says1(textos.RevisionTroncoYaEntroMiraElEstado, tx)
}

// mergedGreen es el verde de una propuesta que ya entró como @tx.
func (s *Service) mergedGreen(ctx context.Context, p store.Project, tx uint64) Check {
	return trunkCheck("verde", "info", textos.RevisionTroncoVerdeDelTronco, yaUnida(s.quienPrueba(ctx, p, ""), tx))
}
