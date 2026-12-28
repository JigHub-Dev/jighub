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
	"slices"
	"strconv"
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
	"jighub/internal/campoerr"
	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/purgados"
	"jighub/internal/quota"
	"jighub/internal/rls"
	"jighub/internal/secretbox"
	"jighub/internal/store"
	"jighub/internal/textos"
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
	// TriggerAuto no es de ninguna ejecución: en la lista, las que salieron solas, sea cual sea lo que las lanzó.
	TriggerAuto = "auto"
)

// TriggerFilters son los valores por los que se filtra cómo salió, en el orden en que se ofrecen.
var TriggerFilters = []string{TriggerAuto, TriggerManual, TriggerRepeat, TriggerLand, TriggerGreen, TriggerRelease, TriggerSchedule}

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
func StateLabel(state string) string { return StateLabelIn(textos.EntregaAES(), state) }

// StateLabelIn es StateLabel en el idioma de ctx.
func StateLabelIn(ctx context.Context, state string) string {
	switch state {
	case RunQueued:
		return textos.EntregaFRunEsperando.T(ctx)
	case RunRunning:
		return textos.EntregaFRunEnMarcha.T(ctx)
	case RunOK:
		return textos.EntregaFRunBien.T(ctx)
	case RunFailed:
		return textos.EntregaFRunFallo.T(ctx)
	case RunCanceled:
		return textos.EntregaFRunCancelada.T(ctx)
	case RunExpired:
		return textos.EntregaFRunCaducada.T(ctx)
	case RunLost:
		return textos.EntregaFRunPerdida.T(ctx)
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
	DiffRange(ctx context.Context, project string, from, to uint64, path string, stat bool) (jigd.Diff, error)
	ProjectInfo(ctx context.Context, project string) (jigd.Info, error)
}

// RunnerScopes dice qué proyectos puede probar una máquina ahora y si sigue admitida (*runners.Service).
type RunnerScopes interface {
	Scopes(ctx context.Context, r store.Runner) ([]string, error)
	// Check dice si está revocada, en jighub o en jig; con error no se sabe.
	Check(ctx context.Context, r store.Runner) (bool, error)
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
	// Quota cuenta las ejecuciones del mes y aplica la cuota de la organización. nil: ni se cuenta ni se limita.
	Quota   *quota.Service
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

	// Lo que se cuenta a las personas (avisos.go); nil: no se cuenta.
	OnHold     func(ctx context.Context, p store.Project, d Definition, h Hold, asker *uuid.UUID)
	OnDecision func(ctx context.Context, p store.Project, task string, approved bool, by authz.Actor, askers []uuid.UUID)
	// OnEnd recibe la que acabó; streak: sale sola y la anterior que salió sola ya había fallado.
	OnEnd func(ctx context.Context, p store.Project, run store.TaskRun, streak bool)
}

// NewRuns crea el servicio.
func NewRuns(c RunsConfig) *Runs {
	c.BaseURL = strings.TrimRight(c.BaseURL, "/")
	return &Runs{RunsConfig: c, q: store.New(db.Joined{Pool: c.Pool}), uploads: map[uuid.UUID]int{}, loads: map[uuid.UUID]Defs{}}
}

func invalid(msg string) error   { return &accounts.Error{Kind: accounts.KindInvalid, Msg: msg} }
func forbidden(msg string) error { return &accounts.Error{Kind: accounts.KindForbidden, Msg: msg} }

// invalidF y forbiddenF son invalid y forbidden con la frase en los dos idiomas; Msg sigue en español.
func invalidF(f textos.EntregaAFrase) error   { return textos.EntregaFCon(invalid(f.ES()), f) }
func forbiddenF(f textos.EntregaAFrase) error { return textos.EntregaFCon(forbidden(f.ES()), f) }
func isInvalid(err error) bool                { return accounts.KindOf(err) == accounts.KindInvalid }
func noRun() error {
	return textos.EntregaFFijo(&accounts.Error{Kind: accounts.KindNotFound, Msg: textos.EntregaFRunNoExiste.En(idioma.ES)}, textos.EntregaFRunNoExiste)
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

// States son los estados de una ejecución, en el orden en que se ofrecen.
var States = []string{RunQueued, RunRunning, RunOK, RunFailed, RunCanceled, RunExpired, RunLost}

// Filter acota la lista de ejecuciones; un campo vacío no acota.
type Filter struct {
	Task  string
	State string
	By    string // nombre de la cuenta que la lanzó; las que salieron solas no tienen
	Tx    uint64
	// Trigger es cómo salió (TriggerFilters).
	Trigger string
}

// ParseTx lee un @N escrito como «12» o «@12»; vacío: 0.
func ParseTx(v string) (uint64, error) {
	v = strings.TrimPrefix(strings.TrimSpace(v), "@")
	if v == "" {
		return 0, nil
	}
	n, err := strconv.ParseUint(v, 10, 63)
	if err != nil || n == 0 {
		return 0, invalidF(textos.EntregaFRunTxNumero.T)
	}
	return n, nil
}

// List son las últimas ejecuciones del proyecto que cumplen el filtro.
func (s *Runs) List(ctx context.Context, p store.Project, f Filter) ([]store.TaskRun, error) {
	if f.State != "" && !slices.Contains(States, f.State) {
		return nil, campoerr.Con(invalidF(func(ctx context.Context) string { return textos.EntregaFRunEstados.T(ctx, strings.Join(States, ", ")) }), campoerr.Dato{Field: "state", Allowed: States})
	}
	if f.Trigger != "" && !slices.Contains(TriggerFilters, f.Trigger) {
		return nil, campoerr.Con(invalidF(func(ctx context.Context) string {
			return textos.EntregaFRunSalidas.T(ctx, strings.Join(TriggerFilters, ", "))
		}), campoerr.Dato{Field: "trigger", Allowed: TriggerFilters})
	}
	return s.q.ListTaskRuns(ctx, store.ListTaskRunsParams{ProjectID: p.ID, Task: f.Task, State: f.State, Kind: f.Trigger,
		ActorName: strings.TrimPrefix(f.By, "@"), Tx: int64(f.Tx), MaxRows: 100})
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
		out[r.Task] = LastRun{Label: StateLabelIn(ctx, r.State), Tx: uint64(r.Tx), At: r.CreatedAt.Time,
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
	// replaces es lo puesto en su entorno cuando una persona la lanzó sabiendo que ponía algo anterior.
	replaces *int64
	// supersedes dice a cuáles de las que esperan turno en su grupo puede sustituir, si la tarea lo pide.
	supersedes func(old store.TaskRun) bool
	// superseded anota, en la misma transacción, cada una que sustituye; nil: nada que anotar.
	superseded func(q *store.Queries, old store.TaskRun) error
}

// errNoNeed es que ya no hace falta crear la ejecución.
var errNoNeed = errors.New("ya no hace falta") // idioma: no, error interno

func (s *Runs) create(ctx context.Context, p store.Project, n newRun, after func(q *store.Queries, run store.TaskRun) error) (store.TaskRun, error) {
	var run store.TaskRun
	params, err := json.Marshal(n.values)
	if err != nil {
		return run, err
	}
	var replaced []store.TaskRun
	group := n.def.Group()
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
		if n.def.ReplaceWaiting && group != "" && n.supersedes != nil {
			if replaced, err = supersede(ctx, q, p, group, n); err != nil {
				return err
			}
		}
		waiting, err := q.CountWaitingTaskRuns(ctx, p.ID)
		if err != nil {
			return err
		}
		if waiting >= MaxWaitingRuns {
			return invalidF(func(ctx context.Context) string { return textos.EntregaFRunDemasiadas.T(ctx, MaxWaitingRuns) })
		}
		// Antes de crearla: si no cabe en la cuota del mes, la transacción se deshace entera.
		if err := s.Quota.CountRun(ctx, q, p.OrgID, time.Now()); err != nil {
			return err
		}
		run, err = q.CreateTaskRun(ctx, store.CreateTaskRunParams{ProjectID: p.ID, Task: n.def.Name, Tx: int64(n.tx),
			Fingerprint: n.def.Fingerprint(), Params: params, SecretNames: append([]string{}, n.def.Secrets...),
			TriggerKind: n.trigger, ActorID: n.actorID, ActorName: n.actorName, Environment: n.def.Environment, ReplacesTx: n.replaces,
			ConcurrencyGroup: group, Needs: n.def.Needs})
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
	if err == nil {
		for _, old := range replaced {
			s.ended(ctx, p, old.ID)
		}
	}
	return run, err
}

// supersede cancela las que esperaban turno en el grupo y la nueva puede sustituir. Con LockTaskRuns tomado.
func supersede(ctx context.Context, q *store.Queries, p store.Project, group string, n newRun) ([]store.TaskRun, error) {
	waiting, err := q.ListUnsentTaskRuns(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	var out []store.TaskRun
	for _, old := range waiting {
		if old.ConcurrencyGroup != group || !n.supersedes(old) {
			continue
		}
		k, err := q.SupersedeTaskRun(ctx, store.SupersedeTaskRunParams{ID: old.ID,
			Detail: fmt.Sprintf("La sustituyó una más nueva del grupo «%s», sobre @%d.", group, n.tx)}) // idioma: no (se guarda con la ejecución)
		if err != nil {
			return nil, err
		}
		if k == 0 {
			continue
		}
		if n.superseded != nil {
			if err := n.superseded(q, old); err != nil {
				return nil, err
			}
		}
		out = append(out, old)
	}
	return out, nil
}

// Need es una tarea que otra pide antes y todavía no salió bien en ese @N.
type Need struct {
	Task  string
	Ran   bool // tiene alguna ejecución en ese @N
	Alive bool // y alguna puede salir bien todavía
}

// Unmet son las de needs que no han salido bien en tx, en su orden.
func (s *Runs) Unmet(ctx context.Context, project uuid.UUID, needs []string, tx uint64) ([]Need, error) {
	if len(needs) == 0 {
		return nil, nil
	}
	rows, err := s.q.ListNeededTaskRuns(ctx, store.ListNeededTaskRunsParams{ProjectID: project, Tx: int64(tx), Tasks: needs})
	if err != nil {
		return nil, err
	}
	var out []Need
	for _, name := range needs {
		n, ok := Need{Task: name}, false
		for _, r := range rows {
			if r.Task == name {
				n.Ran, n.Alive, ok = true, r.Alive, r.Ok
			}
		}
		if !ok {
			out = append(out, n)
		}
	}
	return out, nil
}

// claim toma el turno de enviar la ejecución; falso: no le toca (otro la está enviando, falta lo que pide o su grupo está
// ocupado).
func (s *Runs) claim(ctx context.Context, p store.Project, run store.TaskRun) (bool, error) {
	var n int64
	err := s.inTx(ctx, func(q *store.Queries) error {
		if err := q.LockTaskRuns(ctx, p.ID); err != nil {
			return err
		}
		var err error
		n, err = q.ClaimTaskDispatch(ctx, store.ClaimTaskDispatchParams{ID: run.ID, Before: stamp(time.Now().Add(-dispatchRetry))})
		return err
	})
	return n > 0, err
}

// kick envía, sin esperar a la vuelta del reloj, las que esperaban a la que acaba de terminar: las de su grupo y las que la
// piden en ese @N.
func (s *Runs) kick(ctx context.Context, p store.Project, done store.TaskRun) {
	if p.ArchivedAt.Valid || p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil {
		return
	}
	ctx = authz.AsSystem(context.WithoutCancel(ctx))
	waiting, err := s.q.ListUnsentTaskRuns(ctx, p.ID)
	if err != nil {
		slog.WarnContext(ctx, "tareas: no se pudo mirar quién esperaba", "proyecto", p.Slug, "error", err)
		return
	}
	for _, run := range waiting {
		group := done.ConcurrencyGroup != "" && run.ConcurrencyGroup == done.ConcurrencyGroup
		if !group && (run.Tx != done.Tx || !slices.Contains(run.Needs, done.Task)) {
			continue
		}
		// Releída: enviar una puede haber cerrado otra de esta lista.
		run, err := s.q.GetTaskRun(ctx, run.ID)
		if err != nil || run.State != RunQueued || run.DispatchedAt.Valid {
			continue
		}
		if err := s.dispatch(ctx, p, run, nil); err != nil {
			slog.WarnContext(ctx, "tareas: la que esperaba no llegó a jig", "ejecución", run.ID, "error", err)
		}
	}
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
	// Retires es el @N puesto en el entorno que la persona vio que sustituía, si lanza algo anterior.
	Retires uint64
}

// Run lanza una tarea a mano.
func (s *Runs) Run(ctx context.Context, in Request) (store.TaskRun, error) {
	return s.request(ctx, in, TriggerManual)
}

// Repeat vuelve a lanzar una ejecución: mismo @N y parámetros; permisos, aceptación y secretos se miran de nuevo.
func (s *Runs) Repeat(ctx context.Context, p store.Project, actor authz.Actor, name, ip string, id uuid.UUID, retires uint64) (store.TaskRun, error) {
	old, err := s.Get(ctx, p, id)
	if err != nil {
		return store.TaskRun{}, err
	}
	return s.request(ctx, Request{Project: p, Actor: actor, Name: name, IP: ip, Task: old.Task, Tx: uint64(old.Tx), Params: Values(old), Retires: retires}, TriggerRepeat)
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
		return none, invalidF(textos.EntregaFRunArchivadoLectura.T)
	}
	tip, err := Load(ctx, s.Jig, p.JigdProject, 0)
	if errors.Is(err, ErrNoSupport) {
		return none, invalidF(textos.EntregaFRunSinTareas.T)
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
		return none, invalidF(func(ctx context.Context) string { return textos.EntregaFRunSinTarea.T(ctx, defs.Tx) })
	}
	if cause := d.Runnable(); cause != nil {
		return none, invalidF(func(ctx context.Context) string {
			return textos.EntregaFRunNoEjecutable.T(ctx, textos.EntregaAMensaje(ctx, cause))
		})
	}
	if !s.Secrets.CanRun(ctx, in.Actor, p, d) {
		if d.HasSecrets() {
			return none, forbiddenF(textos.EntregaFRunSecretos.T)
		}
		return none, forbiddenF(textos.EntregaFRunQuienEjecuta.T)
	}
	// Sin sesión web no se elige qué corre: solo lo que alguien que administra aceptó.
	if !person(in.Actor) {
		if ok, err := s.Secrets.Approved(ctx, p.ID, d.Name, d.Fingerprint()); err != nil {
			return none, err
		} else if !ok {
			if err := s.unaccepted(ctx, p, d, defs.Tx, &in.Actor.ID); err != nil {
				return none, err
			}
			return none, forbidden("Con un token solo se ejecuta una tarea cuya definición aceptó, tal como está, quien administra el proyecto: se acepta en la web, en Tareas.") // idioma: no (solo con token)
		}
	}
	if old && !s.Secrets.CanAdmin(ctx, in.Actor, p) {
		if now, ok := tip.Find(d.Name); !ok || now.Fingerprint() != d.Fingerprint() {
			return none, forbiddenF(func(ctx context.Context) string { return textos.EntregaFRunDefinicionVieja.T(ctx, defs.Tx) })
		}
	}
	if ok, err := s.Secrets.Accepted(ctx, p.ID, d); err != nil {
		return none, err
	} else if !ok {
		if err := s.unaccepted(ctx, p, d, defs.Tx, &in.Actor.ID); err != nil {
			return none, err
		}
		return none, invalidF(textos.EntregaFRunAceptarAntes.T)
	}
	// Donde hay secretos, además, el código tiene que ser el que una persona aprobó, lo lance quien lo lance.
	hold, err := s.Clearance(ctx, p, d, defs.Tx)
	if err != nil {
		return none, err
	}
	if hold.Waiting() {
		s.held(ctx, p, d, defs.Tx, hold, &in.Actor.ID)
		return none, forbiddenF(func(ctx context.Context) string { return textos.EntregaFRunEsperaAprobacion.T(ctx) + hold.TextIn(ctx) })
	}
	env, err := d.Env(in.Params)
	if err != nil {
		cause := err
		return none, invalidF(func(ctx context.Context) string {
			return textos.EntregaFRunParametros.T(ctx, textos.EntregaAMensaje(ctx, cause))
		})
	}
	// A mano no se deja esperando algo que nadie ha lanzado: lo que pide tiene que haber salido bien o estar en marcha.
	if len(d.Needs) > 0 {
		unmet, err := s.Unmet(ctx, p.ID, d.Needs, defs.Tx)
		if err != nil {
			return none, err
		}
		var missing []string
		for _, n := range unmet {
			if !n.Alive {
				missing = append(missing, "«"+n.Task+"»")
			}
		}
		if len(missing) > 0 {
			return none, invalidF(func(ctx context.Context) string {
				return textos.EntregaFRunPrimero.T(ctx, defs.Tx, strings.Join(missing, ", "))
			})
		}
	}
	if !person(in.Actor) {
		// Un texto libre que el guion evalúe sería cambiar lo aprobado: donde hay secretos, sin opciones solo el de por omisión.
		gated, err := s.gated(ctx, p, d)
		if err != nil {
			return none, err
		}
		for _, param := range d.Params {
			if gated && len(param.Options) == 0 && env[param.EnvName()] != param.Default {
				return none, forbidden(fmt.Sprintf("En un proyecto con secretos en sus máquinas, un token no elige el valor de «%s»: no declara `options`.", param.Name)) // idioma: no (solo con token)
			}
		}
	}
	values := map[string]string{}
	for _, param := range d.Params {
		values[param.Name] = env[param.EnvName()]
	}
	// Poner en un entorno algo anterior a lo que hay retira cambios: lo decide una persona.
	var replaces *int64
	if d.Environment != "" {
		why, err := s.barredEntregaB(ctx, p, d.Environment, in.Actor)
		if err == nil && why == nil {
			why, err = s.lockedEntregaB(ctx, p, d.Environment, defs.Tx)
		}
		if err != nil {
			return none, err
		}
		if why != nil {
			return none, forbiddenF(why)
		}
		floor, err := s.floor(ctx, p, d.Environment)
		if err != nil {
			return none, err
		}
		switch {
		case defs.Tx >= floor:
		case person(in.Actor):
			if in.Retires != floor {
				return none, forbiddenF(func(ctx context.Context) string {
					return textos.EntregaFRunRetira.T(ctx, d.Environment, floor, defs.Tx)
				})
			}
			f := int64(floor)
			replaces = &f
		default:
			if ok, err := s.retreatApproved(ctx, p, d.Environment, defs.Tx, floor); err != nil {
				return none, err
			} else if !ok {
				return none, forbidden("Espera aprobación. " + retreatText(d.Environment, defs.Tx, floor)) // idioma: no (solo con token)
			}
		}
	}
	actorID := in.Actor.ID
	run, err := s.create(ctx, p, newRun{def: d, tx: defs.Tx, values: values, trigger: trigger, actorID: &actorID, actorName: in.Name, replaces: replaces,
		supersedes: s.cancelable(ctx, p, in.Actor), // sustituir es cancelar: solo las que podría cancelar a mano
		superseded: func(q *store.Queries, old store.TaskRun) error {
			return audit.Write(ctx, q, runEvent(p, in.Actor, audit.TaskRunCanceled, old, in.IP))
		}},
		func(q *store.Queries, run store.TaskRun) error {
			return audit.Write(ctx, q, runEvent(p, in.Actor, audit.TaskRunRequested, run, in.IP))
		})
	if err != nil {
		err = accounts.AsQuotaError(err)
		accounts.QuotaRejected(ctx, s.q, err, audit.Event{IP: in.IP}.By(in.Actor))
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
func (s *Runs) outboxToken(run uuid.UUID) string { return outboxTokenWith(s.Secrets.master, run) }

func outboxTokenWith(key []byte, run uuid.UUID) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte("task-outbox:" + run.String()))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// CheckToken dice si token es el del buzón de esa ejecución.
func (s *Runs) CheckToken(run uuid.UUID, token string) bool {
	for _, key := range secretbox.Claves(s.Secrets.master) { // una tarea en marcha no se corta al rotar
		if hmac.Equal([]byte(token), []byte(outboxTokenWith(key, run))) {
			return true
		}
	}
	return false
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
			return s.finish(ctx, p, run, outcome{state: RunFailed, detail: "La definición de la tarea ya no se puede leer como se pidió."}) // idioma: no (se guarda con la ejecución)
		}
	}
	if _, err := d.Env(Values(run)); err != nil {
		return s.finish(ctx, p, run, outcome{state: RunFailed, detail: "Los parámetros ya no encajan con la tarea."}) // idioma: no (se guarda con la ejecución)
	}
	if !run.DispatchedAt.Valid && len(run.Needs) > 0 {
		unmet, err := s.Unmet(ctx, p.ID, run.Needs, uint64(run.Tx))
		if err != nil {
			return err
		}
		for _, n := range unmet {
			if n.Ran && !n.Alive { // ya no va a salir bien en ese @N: no se deja esperando
				return s.finish(ctx, p, run, outcome{state: RunCanceled, detail: fmt.Sprintf("«%s» no salió bien en @%d.", n.Task, run.Tx)}) // idioma: no (se guarda con la ejecución)
			}
		}
		if len(unmet) > 0 {
			return nil
		}
	}
	if ok, err := s.claim(ctx, p, run); err != nil || !ok {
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
	n, err := s.q.SetTaskRunJob(ctx, store.SetTaskRunJobParams{JobID: job, ID: run.ID})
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
	why, err := s.revokedAccess(ctx, p, run)
	if err != nil || why != "" {
		return why, err
	}
	if why, err = s.retreating(ctx, p, run); err != nil || why != "" {
		return why, err
	}
	if why, err = s.locked(ctx, p, run.Environment, uint64(run.Tx)); err != nil || why != "" {
		return why, err
	}
	return s.unapproved(ctx, p, run)
}

// revokedAccess es la parte de revoked que mira quién la pidió y qué definición está aceptada.
func (s *Runs) revokedAccess(ctx context.Context, p store.Project, run store.TaskRun) (string, error) {
	if p.ArchivedAt.Valid {
		return "El proyecto está archivado.", nil // idioma: no (se guarda con la ejecución)
	}
	if run.TriggerKind != TriggerManual && run.TriggerKind != TriggerRepeat {
		ok, err := s.Secrets.Approved(ctx, p.ID, run.Task, run.Fingerprint)
		if err != nil || ok {
			return "", err
		}
		return "Nadie que administre tiene aceptada esta definición: no corre sola.", nil // idioma: no (se guarda con la ejecución)
	}
	const gone = "Quien la lanzó ya no puede ejecutarla." // idioma: no (se guarda con la ejecución)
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
	// Un agente nunca tiene en marcha una tarea con secretos, y la suya sigue solo mientras la definición siga aceptada.
	if !decision.Allowed || !person(actor) && len(run.SecretNames) > 0 {
		return gone, nil
	}
	if why, err := s.barred(ctx, p, run.Environment, actor); err != nil || why != "" {
		return why, err
	}
	if !person(actor) {
		ok, err := s.Secrets.Approved(ctx, p.ID, run.Task, run.Fingerprint)
		if err != nil {
			return "", err
		}
		if !ok {
			return "Nadie que administre tiene aceptada esta definición: un agente no la ejecuta.", nil // idioma: no (se guarda con la ejecución)
		}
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
		return "La definición cambió en la punta: la anterior solo la ejecuta quien administra el proyecto.", nil // idioma: no (se guarda con la ejecución)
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
		return "El jig de esta instalación todavía no sabe ejecutar tareas.", true // idioma: no (se guarda con la ejecución)
	case "NotFound":
		return "jig no encuentra esa tarea en ese @N.", true // idioma: no (se guarda con la ejecución)
	case "InvalidArgument":
		return "jig rechazó la tarea: " + e.Message, true // idioma: no (se guarda con la ejecución)
	case "Forbidden":
		return "jig no permitió encolar la tarea.", true // idioma: no (se guarda con la ejecución)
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
	n, err := s.q.FinishTaskRun(ctx, store.FinishTaskRunParams{ID: run.ID, State: o.state, ExitCode: exit, TimedOut: o.timedOut,
		DurationMs: o.duration, Output: o.output, Detail: o.detail, Stops: accounts.StoppedRunDetails()})
	if err == nil && n > 0 && o.state == RunOK && run.Environment != "" {
		err = s.q.SetDeployMark(ctx, store.SetDeployMarkParams{ProjectID: p.ID, Task: run.Task, Environment: run.Environment, Tx: run.Tx})
	}
	if err == nil && n > 0 {
		s.ended(ctx, p, run.ID)
		s.kick(ctx, p, run)
		if o.state == RunOK {
			s.chain(ctx, p, run)
		}
	}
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
		if err := s.q.SetTaskRunDetail(ctx, store.SetTaskRunDetailParams{ID: run.ID, Detail: "El proyecto está archivado."}); err != nil { // idioma: no (se guarda con la ejecución)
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
			why := "Pasaron 24 horas sin que ninguna máquina la tomara." // idioma: no (se guarda con la ejecución)
			if !run.DispatchedAt.Valid {
				why = "Pasaron 24 horas sin que le llegara el turno de salir." // idioma: no (se guarda con la ejecución)
			}
			return s.finish(ctx, p, run, outcome{state: RunExpired, detail: why})
		}
		return s.dispatch(sys, p, run, nil)
	}
	st, err := s.Jig.JobStatus(sys, p.JigdProject, run.JobID)
	if jigd.IsMissing(err) {
		if run.CancelAt.Valid {
			return s.finish(ctx, p, run, outcome{state: RunCanceled})
		}
		return s.finish(ctx, p, run, outcome{state: RunLost, detail: "jig ya no conoce el trabajo. No se repite solo: revisa qué quedó hecho antes de lanzarlo otra vez."}) // idioma: no (se guarda con la ejecución)
	}
	if err != nil {
		return err
	}
	if !run.CancelAt.Valid && (st.State == jigd.JobClaimed || st.State == jigd.JobLost) {
		revoked, err := s.takenAway(ctx, run, st)
		if err != nil {
			return err
		}
		if revoked {
			return s.requeue(sys, p, run, st.State == jigd.JobClaimed)
		}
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
			return s.finish(ctx, p, run, outcome{state: RunExpired, detail: "Pasaron 24 horas sin que ninguna máquina la tomara."}) // idioma: no (se guarda con la ejecución)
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
			o.detail = "Se pasó del tiempo que la tarea tiene." // idioma: no (se guarda con la ejecución)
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
		// Al desactivar una cuenta también se van sus máquinas: el trabajo perdido en una de ellas es el que se paró.
		if run.CancelAt.Valid && slices.Contains(accounts.StoppedRunDetails(), run.Detail) {
			if gone, err := s.takenAway(ctx, run, st); err != nil {
				return err
			} else if gone {
				return s.finish(ctx, p, run, outcome{state: RunCanceled})
			}
		}
		return s.finish(ctx, p, run, outcome{state: RunLost, detail: "La máquina dejó de responder. No se repite sola: revisa qué quedó hecho antes de lanzarla otra vez."}) // idioma: no (se guarda con la ejecución)
	case jigd.JobCanceled:
		o := outcome{state: RunCanceled}
		if !run.CancelAt.Valid { // nadie lo pidió aquí: el proyecto cambió de organización o se volvió a crear
			o.detail = "jig canceló el trabajo: el proyecto cambió en jig mientras esperaba." // idioma: no (se guarda con la ejecución)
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

// MayCancel dice si puede cancelar: quien la lanzó o quien administra (con su sesión). Con un token solo lo propio, y pide
// poder entrar cambios.
func (s *Runs) MayCancel(ctx context.Context, p store.Project, actor authz.Actor, run store.TaskRun) bool {
	return s.cancelable(ctx, p, actor)(run)
}

// cancelable resuelve los permisos de actor una vez y dice, ejecución por ejecución, si la puede cancelar.
func (s *Runs) cancelable(ctx context.Context, p store.Project, actor authz.Actor) func(store.TaskRun) bool {
	need := authz.ProjectLand
	if person(actor) {
		need = authz.ProjectRead
	}
	own := s.Authz.Can(ctx, actor, need, authz.ProjectRes(p))
	admin := s.Secrets.CanAdmin(ctx, actor, p)
	return func(run store.TaskRun) bool {
		return admin || own && run.ActorID != nil && *run.ActorID == actor.ID
	}
}

// Cancel pide parar una ejecución.
func (s *Runs) Cancel(ctx context.Context, p store.Project, actor authz.Actor, ip string, id uuid.UUID) error {
	run, err := s.Get(ctx, p, id)
	if err != nil {
		return err
	}
	if !s.MayCancel(ctx, p, actor, run) {
		return forbiddenF(textos.EntregaFRunQuienCancela.T)
	}
	if !Active(run.State) {
		return invalidF(textos.EntregaFRunTerminada.T)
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
	// Quién puede pedirlo ya lo comprobó jighub: cortar en jig es cosa suya.
	return s.stop(authz.AsSystem(ctx), p, run, "")
}

// StopRequested corta ya las ejecuciones a las que un corte de cuentas pidió cancelar (accounts.Service.OnRunsStopped), por el
// mismo camino que «Cancelar». La que no se pueda cortar ahora la cierra el reloj.
func (s *Runs) StopRequested(ctx context.Context, ids []uuid.UUID) {
	for _, id := range ids {
		if err := s.stopRequested(ctx, id); err != nil {
			slog.WarnContext(ctx, "tareas: no se pudo parar una ejecución; lo repite el reloj", "ejecución", id, "error", err)
		}
	}
}

func (s *Runs) stopRequested(ctx context.Context, id uuid.UUID) error {
	run, err := s.q.GetTaskRun(rls.Maintenance(ctx, "tareas: saber de qué proyecto es una ejecución parada"), id) // idioma: no (registro)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !run.CancelAt.Valid {
		return nil
	}
	if err != nil {
		return err
	}
	ctx, p, err := s.inOrg(ctx, run.ProjectID)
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
	// También con un token de una persona (la API, «jh»): lo que no vale es un agente.
	if !actor.IsHuman() || !s.Authz.Can(ctx, actor, authz.ProjectSettings, authz.ProjectRes(p)) {
		return forbiddenF(textos.EntregaFRunQuienBorra.T)
	}
	alive := textos.EntregaFRunAntesDeBorrar.T
	if Active(run.State) {
		return invalidF(alive)
	}
	err = s.inTx(ctx, func(q *store.Queries) error {
		n, err := q.DeleteTaskRun(ctx, store.DeleteTaskRunParams{ID: run.ID, ProjectID: p.ID})
		if err != nil {
			return err
		}
		if n == 0 {
			return invalidF(alive)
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
