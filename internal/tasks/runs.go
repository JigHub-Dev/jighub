package tasks

// Las ejecuciones: crearlas, ponerlas en la cola de jigd, seguirlas hasta que acaban y cancelarlas. jighub no ejecuta nada.

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/jigd"
	"jighub/internal/purgados"
	"jighub/internal/store"
)

// Estados de una ejecución.
const (
	RunQueued   = "queued"
	RunRunning  = "running"
	RunOK       = "ok"
	RunFailed   = "failed"
	RunCanceled = "canceled"
	RunExpired  = "expired"
	RunLost     = "lost"
)

// Quién la lanzó.
const (
	TriggerManual   = "manual"
	TriggerRepeat   = "repeat"
	TriggerLand     = "land"
	TriggerGreen    = "green"
	TriggerRelease  = "release"
	TriggerSchedule = "schedule"
)

// Topes de las ejecuciones (docs/diseno/TAREAS-EN-RUNNERS.md).
const (
	MaxWaitingRuns = 20
	maxWait        = 24 * time.Hour
	maxOutput      = 64 << 10
	// secretsTag es la etiqueta que anuncia `jig runner --secrets`.
	secretsTag = "jig-secrets"
	// dispatchRetry es cuánto se espera para volver a intentar un envío a jigd que no llegó.
	dispatchRetry = time.Minute
)

// StateLabel es el estado en palabras.
func StateLabel(state string) string {
	switch state {
	case RunQueued:
		return "esperando máquina"
	case RunRunning:
		return "en marcha"
	case RunOK:
		return "bien"
	case RunFailed:
		return "falló"
	case RunCanceled:
		return "cancelada"
	case RunExpired:
		return "caducó sin máquina"
	case RunLost:
		return "se perdió la máquina"
	}
	return state
}

// Active dice si la ejecución todavía puede cambiar.
func Active(state string) bool { return state == RunQueued || state == RunRunning }

// RunJig es lo que las ejecuciones piden a jig; *jigd.Client lo cumple.
type RunJig interface {
	Jig
	JobSubmit(ctx context.Context, project string, in jigd.JobRequest) (string, error)
	JobStatus(ctx context.Context, project, id string) (jigd.JobState, error)
	JobCancel(ctx context.Context, project, id string) error
	Log(ctx context.Context, project string, from, to uint64, limit int) (jigd.LogResult, error)
	Trunks(ctx context.Context, project string) (jigd.TrunksResult, error)
	ProjectInfo(ctx context.Context, project string) (jigd.Info, error)
}

// RunnerScopes dice qué proyectos puede probar una máquina ahora (*runners.Service).
type RunnerScopes interface {
	Scopes(ctx context.Context, r store.Runner) ([]string, error)
}

// Space aparta sitio en el espacio de una organización (*espacio.Service).
type Space interface {
	Reserve(ctx context.Context, org uuid.UUID, bytes int64) (release func(), err error)
}

// RunsConfig es lo que necesitan las ejecuciones.
type RunsConfig struct {
	Pool    *pgxpool.Pool
	Authz   *authz.Authorizer
	Jig     RunJig
	Secrets *Secrets
	Runners RunnerScopes
	Space   Space // nil: sin tope
	BaseURL string
	DataDir string
}

// Runs lleva las ejecuciones.
type Runs struct {
	RunsConfig
	q *store.Queries

	mu        sync.Mutex
	loads     map[uuid.UUID]Defs // las definiciones del último @N mirado por los disparadores
	Purged    *purgados.List     // nil: no se anota lo borrado
	uploads   map[uuid.UUID]int  // archivos que se están recibiendo, por organización
	uploading int                // y en toda la instalación
}

// NewRuns crea el servicio.
func NewRuns(c RunsConfig) *Runs {
	c.BaseURL = strings.TrimRight(c.BaseURL, "/")
	return &Runs{RunsConfig: c, q: store.New(db.Joined{Pool: c.Pool}), uploads: map[uuid.UUID]int{}, loads: map[uuid.UUID]Defs{}}
}

func invalid(msg string) error   { return &accounts.Error{Kind: accounts.KindInvalid, Msg: msg} }
func forbidden(msg string) error { return &accounts.Error{Kind: accounts.KindForbidden, Msg: msg} }
func isInvalid(err error) bool   { return accounts.KindOf(err) == accounts.KindInvalid }
func noRun() error {
	return &accounts.Error{Kind: accounts.KindNotFound, Msg: "Esa ejecución no existe."}
}

func (s *Runs) inTx(ctx context.Context, fn func(q *store.Queries) error) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := fn(store.New(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func stamp(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

// Get lee una ejecución del proyecto. Quien llama comprueba que la persona es miembro.
func (s *Runs) Get(ctx context.Context, p store.Project, id uuid.UUID) (store.TaskRun, error) {
	run, err := s.q.GetTaskRun(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && run.ProjectID != p.ID {
		return store.TaskRun{}, noRun()
	}
	return run, err
}

// List son las últimas ejecuciones del proyecto; task vacío: de todas las tareas.
func (s *Runs) List(ctx context.Context, p store.Project, task string) ([]store.TaskRun, error) {
	return s.q.ListTaskRuns(ctx, store.ListTaskRunsParams{ProjectID: p.ID, Task: task, MaxRows: 100})
}

// Latest cumple RunViews: la última de cada tarea. Las ejecuciones son de los miembros, también en un proyecto público.
func (s *Runs) Latest(ctx context.Context, p store.Project) (map[string]LastRun, error) {
	out := map[string]LastRun{}
	actor, ok := authz.ActorFrom(ctx)
	if !ok || !s.Authz.Member(ctx, actor, authz.ProjectRes(p)) {
		return out, nil
	}
	rows, err := s.q.LatestTaskRuns(ctx, p.ID)
	if err != nil || len(rows) == 0 {
		return out, err
	}
	org, err := s.q.GetOrg(ctx, p.OrgID)
	if err != nil {
		return out, err
	}
	for _, r := range rows {
		out[r.Task] = LastRun{Label: StateLabel(r.State), Tx: uint64(r.Tx), At: r.CreatedAt.Time,
			URL: "/" + org.Slug + "/" + p.Slug + "/tareas/ejecuciones/" + r.ID.String()}
	}
	return out, nil
}

// newRun es una ejecución por crear.
type newRun struct {
	def       Definition
	tx        uint64
	values    map[string]string // por nombre de parámetro
	trigger   string
	actorID   *uuid.UUID
	actorName string
	// still se mira con el turno del proyecto tomado; false: otro ya la creó y no se crea nada.
	still func(q *store.Queries) (bool, error)
}

// errNoNeed es que ya no hace falta crear la ejecución.
var errNoNeed = errors.New("ya no hace falta")

func (s *Runs) create(ctx context.Context, p store.Project, n newRun, after func(q *store.Queries, run store.TaskRun) error) (store.TaskRun, error) {
	var run store.TaskRun
	params, err := json.Marshal(n.values)
	if err != nil {
		return run, err
	}
	err = s.inTx(ctx, func(q *store.Queries) error {
		if err := q.LockTaskRuns(ctx, p.ID); err != nil {
			return err
		}
		if n.still != nil {
			if ok, err := n.still(q); err != nil {
				return err
			} else if !ok {
				return errNoNeed
			}
		}
		waiting, err := q.CountWaitingTaskRuns(ctx, p.ID)
		if err != nil {
			return err
		}
		if waiting >= MaxWaitingRuns {
			return invalid(fmt.Sprintf("Ya hay %d ejecuciones esperando máquina. Cancela alguna o espera.", MaxWaitingRuns))
		}
		run, err = q.CreateTaskRun(ctx, store.CreateTaskRunParams{ProjectID: p.ID, Task: n.def.Name, Tx: int64(n.tx),
			Fingerprint: n.def.Fingerprint(), Params: params, SecretNames: append([]string{}, n.def.Secrets...),
			TriggerKind: n.trigger, ActorID: n.actorID, ActorName: n.actorName})
		if err != nil {
			return err
		}
		if kind := markKind(n.trigger, n.tx); kind != "" {
			if err := q.SetTaskMark(ctx, store.SetTaskMarkParams{ProjectID: p.ID, Task: n.def.Name, Kind: kind, Tx: int64(n.tx)}); err != nil {
				return err
			}
		}
		if after != nil {
			return after(q, run)
		}
		return nil
	})
	return run, err
}

// Request es pedir a mano una tarea.
type Request struct {
	Project store.Project
	Actor   authz.Actor
	Name    string // de la cuenta, para la pantalla
	IP      string
	Task    string
	Tx      uint64            // el @N que la persona vio
	Params  map[string]string // por nombre
}

// Run lanza una tarea a mano.
func (s *Runs) Run(ctx context.Context, in Request) (store.TaskRun, error) {
	return s.request(ctx, in, TriggerManual)
}

// Repeat vuelve a lanzar una ejecución: mismo @N y parámetros; permisos, aceptación y secretos se miran de nuevo.
func (s *Runs) Repeat(ctx context.Context, p store.Project, actor authz.Actor, name, ip string, id uuid.UUID) (store.TaskRun, error) {
	old, err := s.Get(ctx, p, id)
	if err != nil {
		return store.TaskRun{}, err
	}
	return s.request(ctx, Request{Project: p, Actor: actor, Name: name, IP: ip, Task: old.Task, Tx: uint64(old.Tx), Params: Values(old)}, TriggerRepeat)
}

// Values son los parámetros de una ejecución, por nombre.
func Values(run store.TaskRun) map[string]string {
	out := map[string]string{}
	_ = json.Unmarshal(run.Params, &out)
	return out
}

func (s *Runs) request(ctx context.Context, in Request, trigger string) (store.TaskRun, error) {
	var none store.TaskRun
	p := in.Project
	if p.ArchivedAt.Valid {
		return none, invalid("El proyecto está archivado: es de solo lectura.")
	}
	tip, err := Load(ctx, s.Jig, p.JigdProject, 0)
	if errors.Is(err, ErrNoSupport) {
		return none, invalid("El jig de esta instalación todavía no sabe de tareas.")
	}
	if err != nil {
		return none, err
	}
	defs, old := tip, in.Tx > 0 && in.Tx != tip.Tx
	if old {
		if defs, err = Load(ctx, s.Jig, p.JigdProject, in.Tx); err != nil {
			return none, err
		}
	}
	d, ok := defs.Find(in.Task)
	if !ok {
		return none, invalid(fmt.Sprintf("En @%d no hay ninguna tarea con ese nombre.", defs.Tx))
	}
	if err := d.Runnable(); err != nil {
		return none, invalid("La tarea no se puede ejecutar: " + err.Error() + ".")
	}
	if !s.Secrets.CanRun(ctx, in.Actor, p, d) {
		if d.HasSecrets() {
			return none, forbidden("Una tarea con secretos la ejecuta una persona que administra el proyecto.")
		}
		return none, forbidden("Ejecuta una tarea una persona que puede entrar cambios en el proyecto.")
	}
	if old && !s.Secrets.CanAdmin(ctx, in.Actor, p) {
		if now, ok := tip.Find(d.Name); !ok || now.Fingerprint() != d.Fingerprint() {
			return none, forbidden(fmt.Sprintf("La definición de @%d ya no es la de la punta: sobre un @N anterior solo la ejecuta quien administra el proyecto.", defs.Tx))
		}
	}
	if ok, err := s.Secrets.Accepted(ctx, p.ID, d); err != nil {
		return none, err
	} else if !ok {
		return none, invalid("Antes de ejecutarla, alguien que administre el proyecto tiene que aceptar la tarea tal como está definida.")
	}
	env, err := d.Env(in.Params)
	if err != nil {
		return none, invalid("Parámetros: " + err.Error() + ".")
	}
	values := map[string]string{}
	for _, param := range d.Params {
		values[param.Name] = env[param.EnvName()]
	}
	actorID := in.Actor.ID
	run, err := s.create(ctx, p, newRun{def: d, tx: defs.Tx, values: values, trigger: trigger, actorID: &actorID, actorName: in.Name},
		func(q *store.Queries, run store.TaskRun) error {
			return audit.Write(ctx, q, runEvent(p, in.Actor, audit.TaskRunRequested, run, in.IP))
		})
	if err != nil {
		return none, err
	}
	if err := s.dispatch(ctx, p, run, &d); err != nil {
		// La ejecución queda anotada: la página dice por qué no salió o sigue esperando el envío.
		slog.WarnContext(ctx, "tareas: la ejecución no llegó a jig", "proyecto", p.Slug, "tarea", d.Name, "error", err)
	}
	return run, nil
}

func runEvent(p store.Project, actor authz.Actor, action string, run store.TaskRun, ip string) audit.Event {
	org := p.OrgID
	return audit.Event{OrgID: &org, Action: action, ResourceKind: "task_run", ResourceID: run.ID.String(), IP: ip,
		Detail: map[string]any{"project": p.Slug, "task": run.Task, "tx": run.Tx}}.By(actor)
}

// outboxToken es el token del buzón de una ejecución. Sale de la clave de la instalación: repetir un envío lleva el mismo y en
// la base no queda nada que robar.
func (s *Runs) outboxToken(run uuid.UUID) string {
	m := hmac.New(sha256.New, s.Secrets.master)
	m.Write([]byte("task-outbox:" + run.String()))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// CheckToken dice si token es el del buzón de esa ejecución.
func (s *Runs) CheckToken(run uuid.UUID, token string) bool {
	return hmac.Equal([]byte(token), []byte(s.outboxToken(run)))
}

// dispatch pone una ejecución en la cola de jigd. d nil: se vuelve a leer la definición de su @N. No hace nada si ya está, si
// otro la está enviando o si es automática y otra de la misma tarea está en marcha. La que ya no puede correr se cancela.
func (s *Runs) dispatch(ctx context.Context, p store.Project, run store.TaskRun, d *Definition) error {
	why, err := s.revoked(ctx, p, run)
	if err != nil {
		return err
	}
	if why != "" {
		return s.revoke(ctx, p, run, why)
	}
	if run.TriggerKind == TriggerLand || run.TriggerKind == TriggerGreen {
		others, err := s.q.ListAutoTaskRuns(ctx, store.ListAutoTaskRunsParams{ProjectID: p.ID, Task: run.Task})
		if err != nil {
			return err
		}
		for _, o := range others {
			if o.ID != run.ID && o.State == RunRunning {
				return nil
			}
		}
	}
	if d == nil {
		if d, err = s.definitionOf(ctx, p, run); err != nil {
			return err
		}
		if d == nil {
			return s.finish(ctx, p, run, outcome{state: RunFailed, detail: "La definición de la tarea ya no se puede leer como se pidió."})
		}
	}
	if _, err := d.Env(Values(run)); err != nil {
		return s.finish(ctx, p, run, outcome{state: RunFailed, detail: "Los parámetros ya no encajan con la tarea."})
	}
	n, err := s.q.ClaimTaskDispatch(ctx, store.ClaimTaskDispatchParams{ID: run.ID, Before: stamp(time.Now().Add(-dispatchRetry))})
	if err != nil || n == 0 {
		return err
	}
	job, err := s.submit(ctx, p, run, d)
	if jigd.QueueFull(err) { // sigue esperando: el reloj la vuelve a enviar pasado dispatchRetry
		slog.InfoContext(ctx, "tareas: la cola de jig está llena; se reintenta", "ejecución", run.ID)
		return nil
	}
	if err != nil {
		if why, final := refused(err); final {
			if ferr := s.finish(ctx, p, run, outcome{state: RunFailed, detail: why}); ferr != nil {
				return ferr
			}
		}
		return err
	}
	// Ya está en jig: anotarlo no depende de que quien lo pidió siga esperando.
	ctx = context.WithoutCancel(ctx)
	n, err = s.q.SetTaskRunJob(ctx, store.SetTaskRunJobParams{JobID: job, ID: run.ID})
	if err != nil {
		return err
	}
	if n > 0 {
		now, err := s.q.GetTaskRun(ctx, run.ID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err == nil && !now.CancelAt.Valid {
			return nil
		}
	}
	return s.cancelJob(ctx, p, job) // se canceló, terminó o se borró mientras se enviaba
}

// definitionOf es la definición con la que se pidió la ejecución; nil si en su @N ya no se lee igual.
func (s *Runs) definitionOf(ctx context.Context, p store.Project, run store.TaskRun) (*Definition, error) {
	defs, err := Load(ctx, s.Jig, p.JigdProject, uint64(run.Tx))
	if jigd.IsMissing(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	d, ok := defs.Find(run.Task)
	if !ok || d.Runnable() != nil || d.Fingerprint() != run.Fingerprint {
		return nil, nil
	}
	return &d, nil
}

// withdrawnTag, con la ejecución detrás, es una etiqueta que ningún runner anuncia. jig admite hasta 64 bytes sin controles.
const withdrawnTag = "jighub-retirada-"

// submit envía la ejecución a jig. La clave es la ejecución: repetirlo no crea otro trabajo. extra son etiquetas de más.
func (s *Runs) submit(ctx context.Context, p store.Project, run store.TaskRun, d *Definition, extra ...string) (string, error) {
	env, err := d.Env(Values(run))
	if err != nil {
		return "", err
	}
	req := jigd.JobRequest{Tx: uint64(run.Tx), Task: run.Task, Key: run.ID.String(), Env: env,
		Box: jigd.JobOutbox{URL: s.BaseURL + OutboxPrefix + run.ID.String(), Token: s.outboxToken(run.ID)}}
	if d.HasSecrets() {
		req.Needs, req.Fresh = []string{secretsTag}, true
	}
	req.Needs = append(req.Needs, extra...)
	// Quién puede pedirlo ya lo comprobó jighub (CanRun, o la aceptación en lo automático): se encola como tarea suya, no con los
	// límites de la petición que la trajo hasta aquí.
	return s.Jig.JobSubmit(authz.AsSystem(ctx), p.JigdProject, req)
}

func (s *Runs) cancelJob(ctx context.Context, p store.Project, job string) error {
	err := s.Jig.JobCancel(authz.AsSystem(ctx), p.JigdProject, job)
	if jigd.IsMissing(err) {
		return nil
	}
	return err
}

// withdraw corta un trabajo que se envió y cuyo id no consta (se cortó la respuesta, o todavía viaja): lo reenvía con la misma
// clave y lo cancela. El reenvío lleva una etiqueta que ningún runner anuncia: si jig no lo tenía, nace sin quien lo tome y no
// corre nada entre el envío y la cancelación. Sin error, en jig no queda nada vivo de esta ejecución.
func (s *Runs) withdraw(ctx context.Context, p store.Project, run store.TaskRun) error {
	d, err := s.definitionOf(ctx, p, run)
	if errors.Is(err, ErrNoSupport) || err == nil && d == nil {
		return nil
	}
	if err != nil {
		return err
	}
	job, err := s.submit(ctx, p, run, d, withdrawnTag+run.ID.String())
	if keyReused(err) { // jig ya lo tenía y compara la petición: reenviada tal cual da su id
		job, err = s.submit(ctx, p, run, d)
	}
	if err != nil {
		if _, final := refused(err); final || jigd.QueueFull(err) { // jig no lo tiene
			return nil
		}
		return err
	}
	if _, err := s.q.SetTaskRunJob(ctx, store.SetTaskRunJobParams{JobID: job, ID: run.ID}); err != nil {
		return err
	}
	return s.cancelJob(ctx, p, job)
}

// keyReused dice si jig contestó que esa clave ya es de una petición distinta.
func keyReused(err error) bool {
	var e *jigd.Error
	return errors.As(err, &e) && e.Code == "Conflict"
}

// revoked dice por qué una ejecución que todavía no corre ya no puede hacerlo; vacío: puede. Se mira lo de ahora, no lo de
// cuando se pidió: proyecto archivado, aceptación retirada, quien la lanzó sin permiso o, si no administra, una definición que
// ya no es la de la punta.
func (s *Runs) revoked(ctx context.Context, p store.Project, run store.TaskRun) (string, error) {
	if p.ArchivedAt.Valid {
		return "El proyecto está archivado.", nil
	}
	if run.TriggerKind != TriggerManual && run.TriggerKind != TriggerRepeat {
		ok, err := s.Secrets.Approved(ctx, p.ID, run.Task, run.Fingerprint)
		if err != nil || ok {
			return "", err
		}
		return "Nadie que administre tiene aceptada esta definición: no corre sola.", nil
	}
	const gone = "Quien la lanzó ya no puede ejecutarla."
	if run.ActorID == nil {
		return gone, nil
	}
	u, err := s.q.GetUser(ctx, *run.ActorID)
	if errors.Is(err, pgx.ErrNoRows) {
		return gone, nil
	}
	if err != nil {
		return "", err
	}
	action := authz.ProjectLand
	if len(run.SecretNames) > 0 {
		action = authz.ProjectSettings
	}
	actor := authz.ActorOf(u)
	decision, err := s.Authz.Decide(ctx, actor, action, authz.ProjectRes(p))
	if err != nil {
		return "", err
	}
	if !person(actor) || !decision.Allowed {
		return gone, nil
	}
	if s.Secrets.CanAdmin(ctx, actor, p) {
		return "", nil
	}
	tip, err := Load(ctx, s.Jig, p.JigdProject, 0)
	if errors.Is(err, ErrNoSupport) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if d, ok := tip.Find(run.Task); !ok || d.Fingerprint() != run.Fingerprint {
		return "La definición cambió en la punta: la anterior solo la ejecuta quien administra el proyecto.", nil
	}
	return "", nil
}

// revoke anota por qué y corta.
func (s *Runs) revoke(ctx context.Context, p store.Project, run store.TaskRun, why string) error {
	if err := s.q.SetTaskRunDetail(ctx, store.SetTaskRunDetailParams{ID: run.ID, Detail: why}); err != nil {
		return err
	}
	if _, err := s.q.RequestTaskCancel(ctx, run.ID); err != nil {
		return err
	}
	return s.stop(ctx, p, run, why)
}

// refused dice si jig rechazó el envío de una forma que repetirlo no arregla.
func refused(err error) (string, bool) {
	var e *jigd.Error
	if !errors.As(err, &e) {
		return "", false
	}
	switch e.Code {
	case jigd.CodeOutdated, "Unsupported":
		return "El jig de esta instalación todavía no sabe ejecutar tareas.", true
	case "NotFound":
		return "jig no encuentra esa tarea en ese @N.", true
	case "InvalidArgument":
		return "jig rechazó la tarea: " + e.Message, true
	case "Forbidden":
		return "jig no permitió encolar la tarea.", true
	}
	return "", false
}

// outcome es cómo acaba una ejecución.
type outcome struct {
	state    string
	detail   string
	exit     *int
	timedOut bool
	duration *int64
	output   string
}

func (s *Runs) finish(ctx context.Context, p store.Project, run store.TaskRun, o outcome) error {
	var exit *int32
	if o.exit != nil {
		v := int32(*o.exit)
		exit = &v
	}
	_, err := s.q.FinishTaskRun(ctx, store.FinishTaskRunParams{ID: run.ID, State: o.state, ExitCode: exit, TimedOut: o.timedOut,
		DurationMs: o.duration, Output: o.output, Detail: o.detail})
	return err
}

// runnerID saca el id del `sub` con que jig nombra a un runner.
func runnerID(sub string) (uuid.UUID, bool) {
	id, err := uuid.Parse(strings.TrimPrefix(sub, "runner:"))
	return id, err == nil
}

// bind anota qué máquina tiene el trabajo.
func (s *Runs) bind(ctx context.Context, run store.TaskRun, sub string) error {
	var id *uuid.UUID
	name := ""
	if rid, ok := runnerID(sub); ok {
		r, err := s.q.GetRunner(ctx, rid)
		if err == nil {
			id, name = &r.ID, r.Name
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
	}
	_, err := s.q.StartTaskRun(ctx, store.StartTaskRunParams{ID: run.ID, RunnerID: id, RunnerName: name})
	return err
}

// Refresh pregunta a jigd cómo va la ejecución, como mucho una vez cada every, y devuelve lo anotado.
func (s *Runs) Refresh(ctx context.Context, p store.Project, run store.TaskRun, every time.Duration) (store.TaskRun, error) {
	if !Active(run.State) {
		return run, nil
	}
	n, err := s.q.ClaimTaskRunCheck(ctx, store.ClaimTaskRunCheckParams{ID: run.ID, Before: stamp(time.Now().Add(-every))})
	if err != nil || n == 0 {
		return run, err
	}
	if err := s.follow(ctx, p, run); err != nil {
		return run, err
	}
	return s.q.GetTaskRun(ctx, run.ID)
}

// follow pone al día una ejecución viva con lo que dice jigd.
func (s *Runs) follow(ctx context.Context, p store.Project, run store.TaskRun) error {
	// Preguntar y cortar es cosa de jighub: quién puede pedirlo ya lo decidió él.
	sys := authz.AsSystem(ctx)
	if p.ArchivedAt.Valid && !run.CancelAt.Valid { // archivado es de solo lectura: tampoco corre lo que ya estaba pedido
		if err := s.q.SetTaskRunDetail(ctx, store.SetTaskRunDetailParams{ID: run.ID, Detail: "El proyecto está archivado."}); err != nil {
			return err
		}
		if _, err := s.q.RequestTaskCancel(ctx, run.ID); err != nil {
			return err
		}
		fresh, err := s.q.GetTaskRun(ctx, run.ID)
		if err != nil {
			return err
		}
		run = fresh
	}
	expired := run.State == RunQueued && time.Since(run.CreatedAt.Time) > maxWait
	if run.JobID == "" {
		switch {
		case run.CancelAt.Valid:
			return s.stop(ctx, p, run, "")
		case expired:
			// Antes de darla por caducada, que jig no se quede con un envío que no contestó.
			if _, err := s.q.RequestTaskCancel(ctx, run.ID); err != nil {
				return err
			}
			if run.DispatchedAt.Valid {
				if err := s.withdraw(sys, p, run); err != nil {
					return err
				}
			}
			return s.finish(ctx, p, run, outcome{state: RunExpired, detail: "Pasaron 24 horas sin que ninguna máquina la tomara."})
		}
		return s.dispatch(sys, p, run, nil)
	}
	st, err := s.Jig.JobStatus(sys, p.JigdProject, run.JobID)
	if jigd.IsMissing(err) {
		if run.CancelAt.Valid {
			return s.finish(ctx, p, run, outcome{state: RunCanceled})
		}
		return s.finish(ctx, p, run, outcome{state: RunLost, detail: "jig ya no conoce el trabajo. No se repite solo: revisa qué quedó hecho antes de lanzarlo otra vez."})
	}
	if err != nil {
		return err
	}
	switch st.State {
	case jigd.JobQueued:
		if !run.CancelAt.Valid && !expired {
			why, err := s.revoked(ctx, p, run)
			if err != nil {
				return err
			}
			if why != "" {
				return s.revoke(ctx, p, run, why)
			}
		}
		if run.CancelAt.Valid || expired {
			if err := s.Jig.JobCancel(sys, p.JigdProject, run.JobID); err != nil && !jigd.IsMissing(err) {
				return err
			}
			if run.CancelAt.Valid {
				return s.finish(ctx, p, run, outcome{state: RunCanceled})
			}
			return s.finish(ctx, p, run, outcome{state: RunExpired, detail: "Pasaron 24 horas sin que ninguna máquina la tomara."})
		}
	case jigd.JobClaimed:
		if run.State == RunQueued {
			if err := s.bind(ctx, run, st.Runner); err != nil {
				return err
			}
		}
		if run.CancelAt.Valid { // repetirlo no da error
			return s.Jig.JobCancel(sys, p.JigdProject, run.JobID)
		}
	case jigd.JobDone:
		if err := s.bind(ctx, run, st.Runner); err != nil {
			return err
		}
		o := outcome{state: RunFailed, exit: st.ExitCode, timedOut: st.TimedOut, duration: st.DurationMs}
		if st.ExitCode != nil && *st.ExitCode == 0 && !st.TimedOut {
			o.state = RunOK
		}
		if st.TimedOut {
			o.detail = "Se pasó del tiempo que la tarea tiene."
		}
		if run, err = s.q.GetTaskRun(ctx, run.ID); err != nil { // con lo que se entregó
			return err
		}
		masker, err := s.Secrets.Masker(ctx, run)
		if err != nil { // sin poder tapar, la salida no se guarda
			slog.WarnContext(ctx, "tareas: no se pudo tapar la salida", "ejecución", run.ID, "error", err)
		} else {
			o.output = tail(masker.MaskString(st.Output), maxOutput)
		}
		return s.finish(ctx, p, run, o)
	case jigd.JobLost:
		return s.finish(ctx, p, run, outcome{state: RunLost, detail: "La máquina dejó de responder. No se repite sola: revisa qué quedó hecho antes de lanzarla otra vez."})
	case jigd.JobCanceled:
		o := outcome{state: RunCanceled}
		if !run.CancelAt.Valid { // nadie lo pidió aquí: el proyecto cambió de organización o se volvió a crear
			o.detail = "jig canceló el trabajo: el proyecto cambió en jig mientras esperaba."
		}
		return s.finish(ctx, p, run, o)
	}
	return nil
}

// tail son los últimos max bytes de v como texto válido.
func tail(v string, max int) string {
	if len(v) > max {
		v = v[len(v)-max:]
	}
	return clean(v)
}

// clean deja un texto que la base admite: UTF-8 válido y sin bytes cero.
func clean(v string) string { return strings.ReplaceAll(strings.ToValidUTF8(v, "�"), "\x00", "") }

// MayCancel dice si puede cancelar: quien la lanzó (con su sesión) o quien administra.
func (s *Runs) MayCancel(ctx context.Context, p store.Project, actor authz.Actor, run store.TaskRun) bool {
	if run.ActorID != nil && *run.ActorID == actor.ID && person(actor) && s.Authz.Can(ctx, actor, authz.ProjectRead, authz.ProjectRes(p)) {
		return true
	}
	return s.Secrets.CanAdmin(ctx, actor, p)
}

// Cancel pide parar una ejecución.
func (s *Runs) Cancel(ctx context.Context, p store.Project, actor authz.Actor, ip string, id uuid.UUID) error {
	run, err := s.Get(ctx, p, id)
	if err != nil {
		return err
	}
	if !s.MayCancel(ctx, p, actor, run) {
		return forbidden("Cancela una ejecución quien la lanzó o quien administra el proyecto.")
	}
	if !Active(run.State) {
		return invalid("Esa ejecución ya terminó.")
	}
	err = s.inTx(ctx, func(q *store.Queries) error {
		n, err := q.RequestTaskCancel(ctx, run.ID)
		if err != nil || n == 0 {
			return err
		}
		return audit.Write(ctx, q, runEvent(p, actor, audit.TaskRunCanceled, run, ip))
	})
	if err != nil {
		return err
	}
	return s.stop(ctx, p, run, "")
}

// stop corta en jig una ejecución a la que ya se le pidió cancelar. La que solo esperaba queda cancelada al momento; la que
// está en marcha, cuando jig lo confirme. Si jig no contesta queda abierta y el reloj lo repite.
func (s *Runs) stop(ctx context.Context, p store.Project, run store.TaskRun, detail string) error {
	run, err := s.q.GetTaskRun(ctx, run.ID) // releída: pudo enviarse entretanto
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil || !Active(run.State) {
		return err
	}
	switch {
	case run.JobID != "":
		err = s.cancelJob(ctx, p, run.JobID)
	case run.DispatchedAt.Valid:
		err = s.withdraw(ctx, p, run)
	}
	if err != nil {
		slog.WarnContext(ctx, "tareas: jig no recibió la cancelación; se repetirá", "ejecución", run.ID, "error", err)
		return nil
	}
	if run.State != RunQueued {
		return nil
	}
	return s.finish(ctx, p, run, outcome{state: RunCanceled, detail: detail})
}

// Delete borra una ejecución terminada, con su registro y sus archivos: es lo que quita de jighub lo que una orden dejó escrito.
func (s *Runs) Delete(ctx context.Context, p store.Project, actor authz.Actor, ip string, id uuid.UUID) error {
	run, err := s.Get(ctx, p, id)
	if err != nil {
		return err
	}
	if !s.Secrets.CanAdmin(ctx, actor, p) {
		return forbidden("Borra una ejecución quien administra el proyecto.")
	}
	const alive = "Antes de borrarla tiene que terminar: cancélala y espera."
	if Active(run.State) {
		return invalid(alive)
	}
	err = s.inTx(ctx, func(q *store.Queries) error {
		n, err := q.DeleteTaskRun(ctx, store.DeleteTaskRunParams{ID: run.ID, ProjectID: p.ID})
		if err != nil {
			return err
		}
		if n == 0 {
			return invalid(alive)
		}
		if err := audit.Write(ctx, q, runEvent(p, actor, audit.TaskRunDeleted, run, ip)); err != nil {
			return err
		}
		return s.Purged.Record(ctx, q, purgados.NewRow(purgados.Run, p.ID, run.ID)) // lo último antes de confirmar
	})
	if err != nil || s.DataDir == "" {
		return err
	}
	if err := os.RemoveAll(s.runDir(p.ID, run.ID)); err != nil { // lo que quede lo recoge el barrido
		slog.WarnContext(ctx, "tareas: no se pudo borrar la carpeta de una ejecución", "ejecución", run.ID, "error", err)
	}
	return nil
}
