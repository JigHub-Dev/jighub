package migrate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issueimport"
	"jighub/internal/motivo"
	"jighub/internal/onboarding"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// failure es un fallo con un texto para la persona. permanent es que reintentar no lo arregla.
type failure struct {
	code      string
	msg       string
	permanent bool
}

func (f *failure) Error() string { return f.msg }

var errCanceled = errors.New("migración cancelada") // idioma: no (error interno o quién migró, no se pinta)

const (
	// minWait y maxWait acotan lo que se espera cuando el origen pide esperar.
	minWait     = 5 * time.Second
	maxWait     = 2 * time.Hour
	unknownWait = 10 * time.Minute
	// maxAge es el plazo total de una migración.
	maxAge = 7 * 24 * time.Hour
)

func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 300 {
		s = string(r[:300]) + "…"
	}
	return s
}

type logLine struct {
	T    time.Time `json:"t"`
	Text string    `json:"x"`
}

func (s *Service) note(ctx context.Context, id uuid.UUID, format string, a ...any) {
	b, _ := json.Marshal([]logLine{{T: s.now().UTC(), Text: motivo.Limpio(fmt.Sprintf(format, a...))}})
	if err := s.Q.AppendMigrationLog(ctx, store.AppendMigrationLogParams{ID: id, Line: b}); err != nil {
		slog.Warn("migrar: no se pudo anotar en la bitácora", "migración", id, "error", err)
	}
}

// Run hace (o continúa) una migración. Cada pieza queda anotada en la base y es idempotente: tras un reinicio, un reintento o una
// reanudación sigue donde se quedó y lo ya traído no se duplica. Devuelve una espera mayor que cero cuando hay que volver a llamarla
// más tarde sin gastar un intento (el origen pidió esperar), y un error cuando conviene reintentar.
// `final` es el último intento que concede la cola.
func (s *Service) Run(ctx context.Context, id uuid.UUID, final bool) (time.Duration, error) {
	m, err := s.Q.GetMigration(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if !Live(m.State) {
		return 0, nil
	}
	if m.CancelRequested {
		s.finish(ctx, m, StCanceled, "Migración cancelada.", "canceled", "") // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
		return 0, nil
	}
	if s.Off { // lo que quedó en la cola se cierra; se puede reanudar cuando se abra
		s.finish(ctx, m, StFailed, Soon, "cerrado", Soon)
		return 0, nil
	}
	if authz.DiskFull() {
		return time.Minute, nil // la cola la pospone y sigue sola
	}
	// Lo que escribe en jig va por quien pidió migrar (authz.MayReachJigd).
	var by authz.Actor
	if m.RequestedBy != nil {
		by = authz.Actor{ID: *m.RequestedBy}
		u, uerr := s.Q.GetUser(ctx, *m.RequestedBy)
		if uerr == nil {
			by = authz.ActorOf(u)
		} else if !errors.Is(uerr, pgx.ErrNoRows) {
			err = uerr
		}
	}
	reach := false
	if err == nil {
		reach, err = authz.CheckReachJigd(ctx, by)
	}
	if err != nil {
		if !final {
			return 0, err // no pude comprobarlo: la cola lo reintenta
		}
		s.finish(ctx, m, StFailed, "No se pudo comprobar tu permiso. Reanúdala en un momento.", "inesperado", "No se pudo comprobar tu permiso.") // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
		return 0, nil
	}
	if !reach {
		s.finish(ctx, m, StFailed, onboarding.CreationClosedMessage, "cerrado", onboarding.CreationClosedMessage)
		return 0, nil
	}
	ctx = authz.WithActor(ctx, func() authz.Actor { return by })
	// El permiso se vuelve a mirar en cada reanudación (reinicio, reintento, espera o botón), y después mientras corre.
	if err := s.recheck(ctx, m); err != nil {
		if errors.Is(err, authz.ErrRevoked) {
			s.revoked(ctx, m, err)
			return 0, nil
		}
		if !final {
			return 0, err
		}
		s.finish(ctx, m, StFailed, "No se pudo comprobar tu permiso. Reanúdala en un momento.", "inesperado", "No se pudo comprobar tu permiso.") // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
		return 0, nil
	}
	// Un turno para toda la migración (la de issues de dentro no toma otro). Si no llega, sigue «en cola» y la cola la repite.
	var who uuid.UUID
	if m.RequestedBy != nil {
		who = *m.RequestedBy
	}
	turn := s.TurnWait
	if turn == 0 {
		turn = time.Minute
	}
	ctx, release, herr := issueimport.ReserveMigration(ctx, who, turn)
	if herr != nil {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		return time.Minute, nil // la cola la pospone y sigue sola
	}
	defer release()
	r := &runner{s: s, m: m, final: final}
	wait, err := r.work(ctx)
	// En el último intento, pasar del plazo del trabajo la cierra: si no, quedaría «en marcha» para siempre.
	if err != nil && final && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		msg := "La migración pasó de su plazo. Lo traído hasta aquí ya está en el proyecto." // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
		s.finish(context.WithoutCancel(ctx), m, StFailed, msg, "plazo", msg)
		return 0, nil
	}
	switch {
	case err == nil:
		return wait, nil
	case errors.Is(err, errCanceled):
		s.finish(ctx, m, StCanceled, "Migración cancelada.", "canceled", "") // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
		return 0, nil
	case errors.Is(err, authz.ErrRevoked):
		s.revoked(ctx, m, err)
		return 0, nil
	}
	// Si el origen no contesta se insiste un par de horas; lo demás, pocas veces.
	transient := errors.Is(err, issueimport.ErrUnreachable)
	var f *failure
	if !errors.As(err, &f) {
		if ctx.Err() != nil { // el servidor se está apagando: la cola lo reintenta al volver
			return 0, ctx.Err()
		}
		f = &failure{code: "inesperado", msg: "Fallo inesperado: " + oneLine(issueimport.Reason(err))} // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
		if transient {
			f = &failure{code: "origen", msg: oneLine(issueimport.Reason(err))}
		}
	}
	final = final || !transient && attempt(ctx) >= plainAttempts
	if f.permanent || final {
		s.finish(ctx, m, StFailed, f.msg, f.code, f.msg)
		return 0, nil
	}
	s.note(ctx, id, "Falló un intento: %s", f.msg)                                                                                       // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	_ = s.Q.SetMigrationDetail(ctx, store.SetMigrationDetailParams{ID: id, Detail: "Se reintenta sola: " + f.msg, Requests: m.Requests}) // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	return 0, err
}

func (s *Service) finish(ctx context.Context, m store.Migration, state, detail, code, errMsg string) {
	detail, errMsg = motivo.Limpio(detail), motivo.Limpio(errMsg)
	done, err := s.Q.FinishMigration(ctx, store.FinishMigrationParams{ID: m.ID, State: state, Detail: detail, ErrorCode: code, Error: errMsg})
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			slog.Error("migrar: no se pudo cerrar", "migración", m.ID, "error", err)
		}
		return
	}
	s.note(ctx, m.ID, "%s", detail)
	act, result := ActFinished, audit.OK
	switch state {
	case StFailed:
		act, result = ActFailed, audit.Failed
	case StCanceled:
		act, result = ActCanceled, audit.OK
	}
	_ = audit.Record(ctx, s.Q, audit.Event{OrgID: &done.OrgID, Action: act, ResourceKind: "migration", ResourceID: m.ID.String(), Result: result,
		Detail: map[string]any{"código": code, "origen": m.Source}}) // idioma: no (auditoría: claves)
}

type runner struct {
	s      *Service
	m      store.Migration
	prov   Provider
	by     string
	user   *uuid.UUID
	proj   store.Project
	cp     conv.Project
	loaded bool
	ix     *CommitIndex
	tipSHA string            // el commit de origen más nuevo que está en el tronco (pieces.go, place)
	walked bool              // ya se leyó la historia del origen
	token  string            // el del origen, en claro y solo mientras corre
	final  bool              // es el último intento: lo que no llegue queda anotado
	tally  issueimport.Tally // archivos copiados fuera de la pieza de issues (copiar.go)

	labelCache map[string]uuid.UUID // etiquetas del proyecto por nombre en minúsculas
}

func (r *runner) work(ctx context.Context) (time.Duration, error) {
	inc := int32(0)
	if r.m.State == StQueued {
		inc = 1
	}
	cur, err := r.s.Q.SetMigrationRunning(ctx, store.SetMigrationRunningParams{ID: r.m.ID, Attempts: inc})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	r.m = cur
	token := ""
	if cur.TokenSealed != nil {
		if token, err = r.s.open(cur.ID, cur.TokenSealed); err != nil {
			return 0, &failure{code: CodeAuth, permanent: true, msg: "No se pudo leer el token guardado. Reanuda con un token nuevo."} // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
		}
	}
	r.token = token
	if r.prov, err = r.s.openProvider(cur.Provider, cur.Repo, token); err != nil {
		return 0, &failure{code: CodeInvalid, permanent: true, msg: oneLine(motivo.De(err, "El origen de la migración no es válido."))} // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	}
	if c, ok := r.assetClient(); ok && r.s.IssueMgr != nil {
		r.s.IssueMgr.Prepare(c)
	}
	if err := r.s.checkServer(ctx, r.prov); err != nil {
		return 0, &failure{code: CodeInvalid, permanent: true, msg: oneLine(motivo.De(err, "No se pudo comprobar el servidor de origen."))} // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	}
	r.by = "migración" // idioma: no (error interno o quién migró, no se pinta)
	if cur.RequestedBy != nil {
		r.user = cur.RequestedBy
		if u, err := r.s.Q.GetUser(ctx, *cur.RequestedBy); err == nil && u.Handle != "" {
			r.by = u.Handle
		}
	}
	for i, p := range cur.Pieces {
		if err := r.s.Q.EnsureMigrationStep(ctx, store.EnsureMigrationStepParams{MigrationID: cur.ID, Piece: p, Position: int32(i)}); err != nil {
			return 0, err
		}
	}
	if cur.ProjectID != nil {
		if err := r.loadProject(ctx, *cur.ProjectID); err != nil {
			return 0, err
		}
		r.presentation(ctx)
	}
	for _, piece := range cur.Pieces {
		step, err := r.s.Q.GetMigrationStep(ctx, store.GetMigrationStepParams{MigrationID: cur.ID, Piece: piece})
		if err != nil {
			return 0, err
		}
		if step.State == StepDone || step.State == StepSkipped {
			continue
		}
		if err := r.canceled(ctx); err != nil {
			return 0, err
		}
		if err := r.s.Q.StartMigrationStep(ctx, store.StartMigrationStepParams{MigrationID: cur.ID, Piece: piece}); err != nil {
			return 0, err
		}
		pr := &progress{r: r, piece: piece, before: int(step.Created)}
		skipped := r.oversized()
		wait, err := r.runPiece(ctx, piece, pr)
		if n := r.oversized() - skipped; n > 0 && piece != PieceIssues { // los de issues ya los dice su importación
			r.addNote(ctx, piece, "", fmt.Sprintf("Quedó fuera: elementos demasiado grandes, que se saltaron: %d", n), "", "") // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
		}
		if errors.Is(err, authz.ErrRevoked) {
			_ = r.s.Q.SetMigrationStepState(context.WithoutCancel(ctx), store.SetMigrationStepStateParams{MigrationID: cur.ID, Piece: piece, State: StepFailed, Error: err.Error()})
			return 0, err
		}
		// Quedarse sin memoria es pasajero: la migración vuelve a la cola y la pieza se repite.
		if errors.As(err, new(*tope.MemoryError)) {
			pr.flush(ctx, true)
			if r.s.now().Sub(since(ctx, r.m)) > maxAge { // con el mismo plazo que las demás esperas
				msg := "El servidor lleva una semana sin memoria para esta pieza. Lo traído hasta aquí ya está en el proyecto." // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
				_ = r.s.Q.SetMigrationStepState(context.WithoutCancel(ctx), store.SetMigrationStepStateParams{MigrationID: cur.ID, Piece: piece, State: StepFailed, Error: msg})
				return 0, &failure{code: "plazo", permanent: true, msg: msg}
			}
			return time.Minute, nil
		}
		// Con el disco lleno (al guardar un adjunto) la pieza espera y se repite, como con la memoria.
		if errors.Is(err, authz.ErrDiskFull) {
			pr.flush(ctx, true)
			if r.s.now().Sub(since(ctx, r.m)) > maxAge {
				msg := "El servidor lleva una semana sin sitio en disco para esta pieza. Lo traído hasta aquí ya está en el proyecto." // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
				_ = r.s.Q.SetMigrationStepState(context.WithoutCancel(ctx), store.SetMigrationStepStateParams{MigrationID: cur.ID, Piece: piece, State: StepFailed, Error: msg})
				return 0, &failure{code: "plazo", permanent: true, msg: msg}
			}
			return time.Minute, nil
		}
		// El tope de todo lo descargado no deja la pieza «hecha» y vacía: falla, y al reanudar sigue donde se quedó.
		if errors.Is(err, issueimport.ErrBudget) {
			msg := oneLine(err.Error()) + ". Lo traído hasta aquí ya está en el proyecto: reanuda la migración para seguir." // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
			_ = r.s.Q.SetMigrationStepState(context.WithoutCancel(ctx), store.SetMigrationStepStateParams{MigrationID: cur.ID, Piece: piece, State: StepFailed, Error: msg})
			return 0, &failure{code: "tope", permanent: true, msg: msg}
		}
		if errors.Is(err, issueimport.ErrLimit) {
			if err := r.leftOut(ctx, piece, pr, err); err != nil {
				return 0, err
			}
			continue
		}
		if err != nil {
			if r.skipWithoutToken(ctx, piece, err) {
				continue
			}
			return r.handle(ctx, piece, pr, err)
		}
		if wait > 0 {
			pr.flush(ctx, true)
			return wait, nil
		}
		pr.flush(ctx, true)
		detail := pr.summary()
		if err := r.s.Q.SetMigrationStepState(ctx, store.SetMigrationStepStateParams{MigrationID: cur.ID, Piece: piece, State: StepDone, Detail: detail}); err != nil {
			return 0, err
		}
		r.s.note(ctx, cur.ID, "%s: %s", PieceTitleFor(r.m.Provider, piece), detail)
	}
	// Al final: sus peticiones no le quitan cupo del origen a las piezas.
	if r.loaded {
		r.codeLeft(ctx)
	}
	r.relink(ctx)
	r.s.finish(ctx, cur, StDone, "Migración lista", "", "") // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	return 0, nil
}

// handle decide qué hacer con el fallo de una pieza: esperar, rendirse o reintentar.
func (r *runner) handle(ctx context.Context, piece string, pr *progress, err error) (time.Duration, error) {
	var we *WaitError
	var pe *PermanentError
	var f *failure
	step := func(state, detail, errText string) {
		_ = r.s.Q.SetMigrationStepState(context.WithoutCancel(ctx), store.SetMigrationStepStateParams{MigrationID: r.m.ID, Piece: piece, State: state, Detail: detail, Error: errText})
	}
	switch {
	case errors.Is(err, errCanceled), ctx.Err() != nil:
		return 0, err
	case errors.As(err, &we):
		pr.flush(ctx, true)
		if r.s.now().Sub(since(ctx, r.m)) > maxAge { // un origen que siempre pide esperar no la tiene viva para siempre
			msg := "El origen sigue pidiendo esperar después de una semana. Lo traído hasta aquí ya está en el proyecto." // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
			step(StepFailed, "", msg)
			return 0, &failure{code: "plazo", permanent: true, msg: msg}
		}
		d := time.Until(we.Until)
		if we.Until.IsZero() {
			d = unknownWait
		}
		if d < minWait {
			d = minWait
		}
		if d > maxWait {
			d = maxWait
		}
		detail := fmt.Sprintf("Se llegó al límite de peticiones (sin token, GitHub da 60 por hora). Sigue sola en %d min, a las %s UTC.", // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
			int(d.Round(time.Minute)/time.Minute), r.s.now().Add(d).UTC().Format("15:04"))
		if r.m.TokenSealed != nil || r.m.Provider != "github" {
			detail = fmt.Sprintf("Se llegó al límite de peticiones del origen. Sigue sola en %d min, a las %s UTC.", int(d.Round(time.Minute)/time.Minute), r.s.now().Add(d).UTC().Format("15:04")) // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
		}
		step(StepWaiting, detail, "")
		_ = r.s.Q.SetMigrationWaiting(ctx, store.SetMigrationWaitingParams{ID: r.m.ID, Detail: detail, WaitUntil: pgtype.Timestamptz{Time: r.s.now().Add(d), Valid: true}})
		r.s.note(ctx, r.m.ID, "%s: %s", PieceTitleFor(r.m.Provider, piece), oneLine(we.Message))
		return d, nil
	case errors.As(err, &pe):
		step(StepFailed, "", pe.Msg)
		return 0, &failure{code: pe.Code, permanent: true, msg: pe.Msg}
	case errors.As(err, &f):
		if f.permanent {
			step(StepFailed, "", f.msg)
		}
		return 0, f
	}
	step(StepRunning, "Reintentando", oneLine(issueimport.Reason(err)))
	return 0, err
}

// skipWithoutToken omite la pieza que el origen no deja leer sin token y sigue con las demás.
func (r *runner) skipWithoutToken(ctx context.Context, piece string, err error) bool {
	var pe *PermanentError
	if r.m.TokenSealed != nil || !errors.As(err, &pe) || pe.Code != CodeAuth {
		return false
	}
	detail := "Se omitió: el origen pide un token para leerlo. Para traerlo, repite la migración hacia este proyecto con un token de solo lectura." // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	if err := r.s.Q.SetMigrationStepState(context.WithoutCancel(ctx), store.SetMigrationStepStateParams{MigrationID: r.m.ID, Piece: piece, State: StepSkipped, Detail: detail}); err != nil {
		return false
	}
	r.s.note(ctx, r.m.ID, "%s: %s", PieceTitleFor(r.m.Provider, piece), detail)
	return true
}

func (r *runner) canceled(ctx context.Context) error {
	cur, err := r.s.Q.GetMigration(ctx, r.m.ID)
	if err != nil {
		return err
	}
	if cur.CancelRequested || !Live(cur.State) {
		return errCanceled
	}
	return r.s.recheck(ctx, cur)
}

func (r *runner) loadProject(ctx context.Context, id uuid.UUID) error {
	p, err := r.s.Q.GetProjectByID(ctx, id)
	if err != nil {
		return err
	}
	org, err := r.s.Q.GetOrg(ctx, p.OrgID)
	if err != nil {
		return err
	}
	r.proj, r.loaded = p, true
	r.cp = conv.Project{ID: p.ID, OrgID: p.OrgID, OrgSlug: org.Slug, Slug: p.Slug}
	return nil
}

func (r *runner) runPiece(ctx context.Context, piece string, pr *progress) (time.Duration, error) {
	if !r.loaded {
		return 0, &failure{code: "sin-proyecto", permanent: true, msg: "La migración no tiene proyecto de destino todavía."} // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	}
	switch piece {
	case PieceLabels:
		return 0, r.labelsPiece(ctx, pr)
	case PieceMilestones:
		return 0, r.milestonesPiece(ctx, pr)
	case PieceIssues:
		return 0, r.issuesPiece(ctx, pr)
	case PieceReleases:
		return 0, r.releasesPiece(ctx, pr)
	case PiecePulls:
		return 0, r.pullsPiece(ctx, pr)
	case PieceWiki:
		return 0, r.wikiPiece(ctx, pr)
	case PieceDiscussions:
		return 0, r.discussionsPiece(ctx, pr)
	}
	return 0, &failure{code: "pieza", permanent: true, msg: "Esta migración traía «" + piece + "», que ya no se trae. Empieza otra migración hacia el proyecto."} // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
}

// progress lleva la cuenta de una pieza y la guarda en la base cada poco.
type progress struct {
	r        *runner
	piece    string
	before   int // lo que esta migración ya había creado de la pieza antes de repetirla (corte, cupo, reinicio)
	total    int
	created  int
	existing int
	unlinked int
	failed   int
	detail   string
	n        int
	last     time.Time
}

func (p *progress) flush(ctx context.Context, force bool) {
	if !force && time.Since(p.last) < 800*time.Millisecond {
		return
	}
	p.last = time.Now()
	c := context.WithoutCancel(ctx)
	created, existing := p.counts()
	// Mientras se repite, lo ya creado no baja de lo que se sabía.
	_ = p.r.s.Q.SetMigrationStepProgress(c, store.SetMigrationStepProgressParams{MigrationID: p.r.m.ID, Piece: p.piece, Total: int32(p.total), Created: int32(max(created, p.before)),
		Existing: int32(existing), Unlinked: int32(p.unlinked), Failed: int32(p.failed), Detail: p.detail})
	if p.r.prov != nil {
		_ = p.r.s.Q.SetMigrationDetail(c, store.SetMigrationDetailParams{ID: p.r.m.ID, Detail: PieceTitle(p.piece), Requests: int32(p.r.prov.Requests())})
	}
}

// tick cuenta un elemento mirado: guarda el avance cada poco y, cada veinte, mira si pidieron cancelar.
func (p *progress) tick(ctx context.Context) error {
	p.n++
	if p.n%20 == 0 {
		if err := p.r.canceled(ctx); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	p.flush(ctx, false)
	return nil
}

// counts reparte lo mirado entre lo nuevo y lo que ya estaba: lo que creó un intento anterior de esta migración se ve ahora
// como «ya estaba», pero es nuevo.
func (p *progress) counts() (created, existing int) {
	again := min(p.before, p.existing)
	return p.created + again, p.existing - again
}

func (p *progress) summary() string {
	var parts []string
	add := func(n int, one, many string) {
		if n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, pluralWord(n, one, many)))
		}
	}
	created, existing := p.counts()
	add(created, "nuevo", "nuevos")
	add(existing, "ya estaba", "ya estaban")      // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	add(p.unlinked, "sin enlazar", "sin enlazar") // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	add(p.failed, "falló", "fallaron")            // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	if len(parts) == 0 {
		if p.detail != "" {
			return p.detail
		}
		parts = append(parts, "nada que traer") // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	}
	s := strings.Join(parts, ", ")
	if p.detail != "" {
		s = p.detail + " (" + s + ")"
	}
	return s
}

func pluralWord(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
