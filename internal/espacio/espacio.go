// Package espacio mide y reparte el tope de almacenamiento de cada dueño: código e historia de todos sus proyectos más los
// adjuntos de sus versiones (docs/CUENTAS-Y-PERMISOS.md, «Espacio por dueño»).
//
// El dueño de una organización en un plan base (gratis, o el propio de la instalación) es quien la creó: su espacio personal y sus
// organizaciones gratis suman contra el mismo tope. Una de pago, o con un límite de espacio puesto a mano, tiene el suyo.
//
// jig no suma por persona, solo tiene un tope por proyecto (`project_quota`). jighub reparte el hueco libre del dueño entre los
// topes de sus proyectos, con un invariante: lo que cada proyecto puede llegar a ocupar, más los adjuntos, no pasa del tope del
// dueño. Así dos subidas a la vez no lo pasan, y jighub no tiene que estar en el camino de un `land`. Por encima de los dueños
// hay un tope para la instalación entera (instalacion.go).
package espacio

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/quota"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Jig es lo que hace falta de jigd (*jigd.Client).
type Jig interface {
	Usage(ctx context.Context, project string) (jigd.ProjectUsage, error)
	SetProjectQuota(ctx context.Context, project string, bytes int64) error
}

// Mailer es el envío de correo de la instalación (*notify.Mailer): cuenta contra el cupo del día.
type Mailer interface {
	Deliver(ctx context.Context, class notify.Class, to, subject, body string) error
}

// ErrUnmeasured es no poder saber cuánto ocupa un dueño porque jig no contesta.
var ErrUnmeasured = idioma.NuevoError(textos.ProyectoBaseAEspSinMedir)

// errNoQuotas es que jig no deja a jighub poner topes (su token no alcanza `project_quota`): el tope se sigue comprobando en lo
// que pasa por jighub, pero un `land` no tiene freno.
var errNoQuotas = errors.New("jig no deja poner topes por proyecto") // idioma: no

// Service es el tope de espacio.
type Service struct {
	// Incremental hace que Sweep reparta solo a quien le cambió algo (ListOrgsToSweep) en vez de a todos en cada vuelta.
	Incremental bool
	pool        *pgxpool.Pool
	jig         Jig
	quota       *quota.Service
	// CanRead dice si una persona puede ver un proyecto, para no nombrarle en un aviso los que no. nil: no se nombra ninguno.
	CanRead func(ctx context.Context, user uuid.UUID, p store.Project) bool
	// Mail nil: los avisos solo van a la web.
	Mail    Mailer
	BaseURL string
	Now     func() time.Time
	// PlanWait acorta planWait en las pruebas; cero, planWait.
	PlanWait time.Duration
	// Total es el tope de todo el contenido de la instalación, en bytes (0: sin él; instalacion.go). Se fija antes de usarlo.
	Total int64
	// ProjectQuota es el tope con el que nace un proyecto en jig, en bytes: al dejar de repartir vuelve a ese (0: sin tope).
	ProjectQuota int64

	mu      sync.Mutex
	gates   map[Owner]*gate // turno.go
	global  chan struct{}   // con Total, el turno de la instalación (instalacion.go)
	pledges map[Owner]int64 // hueco que un reparto en marcha va a poner en jig y aún no anotó; con mu
	// committing: confirmaciones en marcha de algo prometido; commits: las que ya terminaron. Con mu (loadInstallation).
	committing int
	commits    uint64
	spread     atomic.Bool // este proceso ya repasó a todos dos veces (Sweep)
	// lowered: este proceso ya repasó a todos al menos una vez, así que los topes anotados ya obedecen a Total. spreading: el
	// turno de ese repaso cuando lo pide un rechazo (catchUp).
	lowered   atomic.Bool
	spreading chan struct{}

	// SmallRoom es la holgura que conserva en jig cada proyecto al que no le queda sitio (por su dueño, por la instalación o por
	// el disco casi lleno), para que un arreglo pequeño entre igual (holgura.go). 0: ninguna.
	SmallRoom int64
	// DiskUsed da el porcentaje ocupado del disco, para avisar a quien administra. nil: no se mira.
	DiskUsed func() (int, error)
	// DiskPolicy es lo que la administración eligió para ese aviso (internal/salud): a quién (vacío: a quien administra), si
	// sale por correo y si está silenciado. nil: como siempre.
	DiskPolicy func(ctx context.Context) (only []uuid.UUID, mail, muted bool, err error)
	// MaxProjects es cuántos proyectos admite jigd a la identidad de jighub. 0: no se avisa.
	MaxProjects int
	floors      map[uuid.UUID]int64   // con mu: hasta dónde llega cada proyecto sin sitio
	uploading   map[uuid.UUID]*upload // con mu: las subidas en marcha (en_marcha.go)
	told        map[string]bool       // con mu: proyectos de jig con aviso de subida sin atender
	wake        chan struct{}         // hay algo en told
	diskWasFull atomic.Bool
}

// New crea el servicio y lo conecta a las cuotas, para que «Plan y facturación» enseñe el total del dueño.
func New(pool *pgxpool.Pool, jig Jig, q *quota.Service) *Service {
	s := &Service{pool: pool, jig: jig, quota: q, gates: map[Owner]*gate{}, global: make(chan struct{}, 1), pledges: map[Owner]int64{},
		spreading: make(chan struct{}, 1), wake: make(chan struct{}, 1)}
	q.StorageUsed = s.usedByOwnerOf
	return s
}

// Enforced dice si el espacio tiene tope en esta instalación: por dueño o para toda ella.
func (s *Service) Enforced() bool { return s != nil && (s.quota.StorageEnforced() || s.Total > 0) }

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Owner es de quién es un tope: una persona (con sus organizaciones de plan base) o una organización sola.
type Owner struct {
	Person bool
	ID     uuid.UUID
}

// Kind es `persona` u `org`.
func (o Owner) Kind() string {
	if o.Person {
		return "persona"
	}
	return "org"
}

func (o Owner) key() string { return o.Kind() + ":" + o.ID.String() }

// Person es el dueño que es la persona.
func Person(id uuid.UUID) Owner { return Owner{Person: true, ID: id} }

// Project es un proyecto con lo que ocupa (lo que cuenta contra el tope) y el tope que tiene en jig.
type Project struct {
	ID, OrgID           uuid.UUID
	OrgSlug, Slug, Name string
	JigdProject         string
	Bytes               int64
	Quota               int64 // en jig; 0: sin tope
	// Uploading es lo subido que ningún `land` ha tomado (`usage.upload_bytes`). Solo se sabe al medir: no se anota en la base.
	Uploading int64
	// Mirror es cuánto de Bytes es la copia para `git clone`. Como Uploading, solo se sabe al medir.
	Mirror int64

	engine int64 // lo que jig cuenta ya como ocupado (`usage.used_bytes`): un tope menor no dejaría entrar nada

	saved     int64 // el tope que jighub dejó anotado (0: ninguno)
	held      int64 // apartado para sus `land` en marcha; ya va en State.Held
	deleting  bool  // se pidió borrarlo y jig no lo confirmó
	gone      bool  // jig ya no lo tiene: no lleva tope
	tip       int64
	changedAt pgtype.Timestamptz
	measured  bool
}

// Uploads es lo subido que todavía no entró y jighub no tiene ya apartado: un `land` en marcha sube lo mismo que apartó.
func (p Project) Uploads() int64 { return max(p.Uploading-p.held, 0) }

// occupied es lo que el proyecto gasta del tope del dueño.
func (p Project) occupied() int64 { return p.Bytes + p.Uploads() }

// Files es lo que jighub guarda fuera de jig y de las versiones.
type Files struct {
	Proposals, Covers, Logos, Photos, Checks int64
	// Texts es la conversación, los issues, las notas de incidente y las de versión.
	Texts int64
	// TaskFiles son los archivos, registros y salidas que dejaron las tareas en runners.
	TaskFiles int64
	// Merged son los archivos que entraron con las propuestas unidas, y Exempt cuánto de ellos no está en Proposals.
	Merged, Exempt int64
	Images         int64 // imágenes pegadas en issues por esta persona, en cualquier proyecto
}

// State es el espacio de un dueño.
type State struct {
	Owner       Owner
	Orgs        []uuid.UUID
	Limit       *int64 // nil: sin tope
	Projects    []Project
	Attachments int64 // adjuntos y descargables de versiones
	Other       Files
	Held        int64 // apartado por importaciones que jig está escribiendo
	Backups     int64 // copias de proyectos borrados que jig aún guarda
	ExemptMax   int64 // cuánto de lo unido puede dejar de contar este dueño (JIGHUB_MERGED_FREE_MB)
	// WithoutRepos: el jigd instalado no sabe medir, así que los proyectos no cuentan.
	WithoutRepos bool
	// Stale: jig no contestó y las cifras de los proyectos son las de la última vez.
	Stale bool

	global *installation // nil: sin tope de instalación (instalacion.go)
	live   bool          // jig acaba de contestar: la copia para `git clone` se sabe aparte
}

// fixed es lo que cuenta sin ser de un proyecto medido: no entra en ningún tope de jig.
func (st State) fixed() int64 {
	return st.Attachments + st.Other.Proposals + st.Other.Covers + st.Other.Logos + st.Other.Photos + st.Other.Checks + st.Other.Texts + st.Other.TaskFiles + st.Other.Images + st.Held + st.Backups
}

// Used es lo que cuenta contra el tope.
func (st State) Used() int64 {
	n := st.fixed()
	for _, p := range st.Projects {
		n += p.occupied()
	}
	return n
}

// Uploads es cuánto de Used son subidas que todavía no entraron.
func (st State) Uploads() (n int64) {
	for _, p := range st.Projects {
		n += p.Uploads()
	}
	return n
}

// Percent es cuánto del tope está usado (0 sin tope).
func (st State) Percent() int {
	if st.Limit == nil {
		return 0
	}
	if *st.Limit <= 0 {
		return 100
	}
	return int(st.Used() * 100 / *st.Limit)
}

func cross(ctx context.Context) context.Context {
	return rls.Maintenance(ctx, "espacio: el total de un dueño suma varias organizaciones") // idioma: no
}

// OwnerOf dice de quién es el espacio que gasta una organización.
func (s *Service) OwnerOf(ctx context.Context, org uuid.UUID) (Owner, error) {
	return s.ownerOf(cross(ctx), store.New(s.pool), org)
}

// OwnersOf es OwnerOf de varias organizaciones, preguntando a la vez (db.Juntas). Llamar sin transacción abierta.
func (s *Service) OwnersOf(ctx context.Context, orgs []uuid.UUID) ([]Owner, error) {
	ctx = cross(ctx)
	q := store.New(db.Joined{Pool: s.pool})
	out := make([]Owner, len(orgs))
	reads := make([]func(context.Context) error, len(orgs))
	for i, org := range orgs {
		reads[i] = func(ctx context.Context) (err error) { out[i], err = s.ownerOf(ctx, q, org); return err }
	}
	return out, db.Juntas(ctx, reads...)
}

func (s *Service) ownerOf(ctx context.Context, q *store.Queries, org uuid.UUID) (Owner, error) {
	l, err := s.quota.Limits(ctx, q, org)
	if err != nil {
		return Owner{}, err
	}
	if l.Manual[quota.StorageMB] || !slices.Contains(s.quota.BasePlans(), l.Plan.Key) {
		return Owner{ID: org}, nil
	}
	creator, err := q.GetOrgCreator(ctx, org)
	if errors.Is(err, pgx.ErrNoRows) {
		return Owner{ID: org}, nil
	}
	if err != nil {
		return Owner{}, err
	}
	return Person(creator), nil
}

// account son las organizaciones que gastan el espacio de un dueño y su tope en bytes.
func (s *Service) account(ctx context.Context, q *store.Queries, o Owner) ([]uuid.UUID, *int64, error) {
	var orgs []uuid.UUID
	var limitMB *int
	if o.Person {
		var err error
		orgs, err = q.ListOrgsSharingStorage(ctx, store.ListOrgsSharingStorageParams{CreatedBy: o.ID, DefaultPlan: s.quota.DefaultPlan(), BasePlans: s.quota.BasePlans()})
		if err != nil {
			return nil, nil, err
		}
		if base := s.quota.StorageBaseMB; base > 0 {
			n := int(base)
			grant, err := q.GetStorageGrant(ctx, o.ID)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return nil, nil, err
			}
			if err == nil {
				n = int(grant)
			}
			limitMB = &n
		}
	} else {
		l, err := s.quota.Limits(ctx, q, o.ID)
		if err != nil {
			return nil, nil, err
		}
		orgs, limitMB = []uuid.UUID{o.ID}, l.Limit[quota.StorageMB]
	}
	if limitMB == nil || !s.Enforced() {
		return orgs, nil, nil
	}
	n := int64(*limitMB) << 20
	return orgs, &n, nil
}

// read es el estado anotado en la base, sin preguntar a jig.
func (s *Service) read(ctx context.Context, q *store.Queries, o Owner) (State, error) {
	orgs, limit, err := s.account(ctx, q, o)
	if err != nil {
		return State{}, err
	}
	st := State{Owner: o, Orgs: orgs, Limit: limit}
	rows, err := q.ListStorageProjects(ctx, orgs)
	if err != nil {
		return State{}, err
	}
	for _, r := range rows {
		st.Projects = append(st.Projects, Project{ID: r.ID, OrgID: r.OrgID, OrgSlug: r.OrgSlug, Slug: r.Slug, Name: r.Name, JigdProject: r.JigdProject,
			Bytes: r.Bytes, Quota: r.QuotaBytes, saved: r.QuotaBytes, tip: r.Tip, changedAt: r.ChangedAt, measured: r.Measured,
			deleting: r.Deleting})
	}
	files := store.SumStoredFileBytesParams{OrgIds: orgs}
	if o.Person {
		files.PersonID = &o.ID
	}
	sum, err := q.SumStoredFileBytes(ctx, files)
	if err != nil {
		return State{}, err
	}
	st.Attachments = sum.Releases
	// Lo que entró ya está en el tronco: no cuenta hasta el máximo del dueño. Se deriva del estado, sin saldo que restar.
	st.ExemptMax = s.quota.MergedFreeMB << 20
	exempt := min(sum.Merged, st.ExemptMax)
	st.Other = Files{Proposals: sum.Proposals - exempt, Covers: sum.Covers, Logos: sum.Logos, Photos: sum.Photos, Checks: sum.Checks, Texts: sum.Texts, TaskFiles: sum.TaskFiles, Images: sum.IssueImages,
		Merged: sum.Merged, Exempt: exempt}
	if st.Backups, err = q.SumDeletedBackups(ctx, store.SumDeletedBackupsParams{OwnerKind: o.Kind(), OwnerID: o.ID, OrgIds: orgs, NowMs: s.now().UnixMilli()}); err != nil {
		return State{}, err
	}
	holds, err := q.ListStorageHolds(ctx, orgs)
	if err != nil {
		return State{}, err
	}
	for _, h := range holds {
		st.Held += h.Bytes
		if i := slices.IndexFunc(st.Projects, func(p Project) bool { return p.ID == h.ProjectID }); i >= 0 {
			st.Projects[i].held = h.Bytes
		}
	}
	if err := s.loadInstallation(ctx, q, &st); err != nil {
		return State{}, err
	}
	return st, nil
}

// planWait es lo más que «Plan y facturación» espera a que jig conteste antes de enseñar lo anotado.
const planWait = 5 * time.Second

// usedByOwnerOf es lo que cuenta contra el límite de una organización, para «Plan y facturación» (web y API). Pregunta a jig sin
// repartir ni apartar: las subidas que todavía no entraron no se anotan en la base. Si jig no contesta a tiempo, lo último
// anotado, sin ellas.
func (s *Service) usedByOwnerOf(ctx context.Context, org uuid.UUID) (int64, error) {
	ctx = cross(ctx)
	o, err := s.OwnerOf(ctx, org)
	if err != nil {
		return 0, err
	}
	asking, cancel := context.WithTimeout(ctx, cmp.Or(s.PlanWait, planWait))
	defer cancel()
	st, err := s.Measure(asking, o)
	if err != nil {
		slog.WarnContext(ctx, "espacio: el plan enseña las cifras anteriores", "error", err)
		st, err = s.read(ctx, store.New(s.pool), o)
	}
	return st.Used(), err
}

// Fits dice si al dueño de la organización le caben add bytes más con lo último medido, sin preguntar a jig ni apartar nada: es
// la puerta de las escrituras pequeñas y frecuentes (los estados de CI), que se cuentan por sus filas. Devuelve *quota.Exceeded si
// no caben. Sin tope en la instalación no consulta nada. Llamar sin transacción abierta.
func (s *Service) Fits(ctx context.Context, org uuid.UUID, add int64) error {
	if !s.Enforced() {
		return nil
	}
	ctx = cross(ctx)
	o, err := s.OwnerOf(ctx, org)
	if err != nil {
		return err
	}
	q := store.New(s.pool)
	st, err := s.read(ctx, q, o)
	if err != nil {
		return err
	}
	if st.Limit != nil && st.Used()+add > *st.Limit {
		full := s.exceeded(ctx, q, st, add)
		s.forViewer(ctx, full, st)
		return full
	}
	return nil
}

// measure pregunta a jig cuánto ocupa cada proyecto y qué tope tiene.
func (s *Service) measure(ctx context.Context, st *State) error {
	for i := range st.Projects {
		p := &st.Projects[i]
		u, err := s.jig.Usage(ctx, p.JigdProject)
		var je *jigd.Error
		switch {
		case errors.As(err, &je) && je.Code == jigd.CodeOutdated:
			st.WithoutRepos = true
			for j := range st.Projects {
				st.Projects[j].Bytes, st.Projects[j].Quota, st.Projects[j].Uploading = 0, 0, 0
				st.Projects[j].Mirror, st.Projects[j].engine = 0, 0
			}
			return nil
		case jigd.IsNotFound(err): // registrado en jighub y ya no está en jig: no ocupa, salvo la copia de un borrado sin confirmar
			if !p.deleting {
				p.Bytes = 0
			}
			p.Quota, p.saved, p.gone = 0, 0, true // sin proyecto no hay tope que anotar: su hueco viejo no cuenta
			continue
		case err != nil:
			return fmt.Errorf("%w: %s: %w", ErrUnmeasured, p.JigdProject, err)
		}
		bytes, tip := u.Billable(), int64(u.Changes)
		if !p.measured || tip != p.tip || bytes != p.Bytes {
			p.changedAt = pgtype.Timestamptz{Time: s.now(), Valid: true}
		}
		p.Bytes, p.tip, p.Quota, p.Uploading, p.measured = bytes, tip, u.Quota(), u.UploadBytes, true
		p.Mirror, p.engine = u.MirrorBytes, u.UsedBytes
	}
	st.live = true
	return nil
}

// Measure es lo que ocupa un dueño ahora, preguntando a jig: no reparte topes, no toma el cerrojo del dueño ni deja una
// transacción abierta mientras jig contesta. Es para mirar antes de escribir («Unir»); no aparta nada.
func (s *Service) Measure(ctx context.Context, o Owner) (State, error) {
	ctx = cross(ctx)
	st, err := s.read(ctx, store.New(s.pool), o)
	if err != nil {
		return State{}, err
	}
	return st, s.measure(ctx, &st)
}

// Balance mide lo que ocupa un dueño y reparte su hueco entre los topes de sus proyectos, de uno en uno por dueño.
//
// Con add > 0 antes aparta esos bytes: si no caben devuelve *quota.Exceeded; si caben, corre then (el alta del adjunto) dentro de
// la misma transacción, con el dueño aún bloqueado. Sin add ni then es una lectura y puede compartir el cálculo (turno.go).
//
// No se llama con una transacción abierta: espera el turno del dueño y pide sus propias conexiones.
func (s *Service) Balance(ctx context.Context, o Owner, add int64, then func(context.Context, store.Querier) error) (State, error) {
	if add <= 0 && then == nil {
		return s.shared(ctx, o)
	}
	return s.reserve(ctx, o, add, uuid.Nil, then)
}

// reserve es Balance cuando aparta. to: el proyecto en el que jig contará lo apartado (uuid.Nil: en ninguno, se resta del
// hueco). Un rechazo de la instalación antes del primer repaso se vuelve a decidir después de hacerlo (catchUp); then no corrió.
func (s *Service) reserve(ctx context.Context, o Owner, add int64, to uuid.UUID, then func(context.Context, store.Querier) error) (State, error) {
	stale := s.stale()
	st, err := s.reserveOnce(ctx, o, add, to, then)
	var full *quota.Exceeded
	if stale && errors.As(err, &full) && full.Installation && s.catchUp(ctx) {
		st, err = s.reserveOnce(ctx, o, add, to, then)
	}
	if errors.As(err, &full) {
		s.forViewer(ctx, full, st) // ya sin turno ni transacción: mirar permisos consulta la base
	}
	return st, err
}

// reserveOnce espera el turno del dueño y decide.
func (s *Service) reserveOnce(ctx context.Context, o Owner, add int64, to uuid.UUID, then func(context.Context, store.Querier) error) (State, error) {
	ctx = cross(ctx)
	leave, err := s.enter(ctx, o)
	if err != nil {
		return State{}, err
	}
	defer leave()
	return s.balance(ctx, o, add, to, then)
}

// errMoved es que lo apuntado en la base cambió mientras se preguntaba a jig y hay que volver a repartir.
var errMoved = errors.New("el espacio cambió mientras se medía") // idioma: no

// balance es Balance con el turno tomado: primero jig, sin transacción ni conexión tomada, y después la base en una sola.
func (s *Service) balance(ctx context.Context, o Owner, add int64, to uuid.UUID, then func(context.Context, store.Querier) error) (State, error) {
	defer s.unpledge(o)
	for try := 0; ; try++ {
		w, err := s.weigh(ctx, o, add, to)
		if err != nil {
			s.noteQuotas(ctx, w.st)
			return w.st, err
		}
		st, err := s.settle(ctx, o, add, then, w, try < 2)
		if err != nil {
			s.noteQuotas(ctx, w.st)
		}
		if !errors.Is(err, errMoved) {
			return st, err
		}
	}
}

// weighed es lo que se sacó de jig.
type weighed struct {
	st        State
	before    map[uuid.UUID]int64 // los topes anotados antes de preguntar: si cambian, repartió otro proceso
	committed int64               // lo más que pueden llegar a ocupar los proyectos con los topes puestos
	shared    bool                // se repartieron topes
	full      bool                // ya no cabía antes de repartir
	noRoom    bool                // ya no cabía en la instalación antes de repartir
	// Una subida a un dueño sin tope, y sin topes que quitar, no necesita preguntar a jig.
	idle bool
}

// weigh mide cada proyecto y pone los topes en jig, dejando libres add bytes. Cada consulta toma y suelta su conexión.
func (s *Service) weigh(ctx context.Context, o Owner, add int64, to uuid.UUID) (weighed, error) {
	st, err := s.read(ctx, store.New(s.pool), o)
	if err != nil {
		return weighed{}, err
	}
	w := weighed{st: st, before: map[uuid.UUID]int64{}}
	for _, p := range st.Projects {
		w.before[p.ID] = p.saved
	}
	w.idle = st.Limit == nil && st.global == nil && add > 0 && !slices.ContainsFunc(st.Projects, func(p Project) bool { return p.saved > 0 })
	if w.idle {
		return w, nil
	}
	if err := s.measure(ctx, &w.st); err != nil {
		return w, err
	}
	w.full = w.st.Limit != nil && add > 0 && w.st.Used()+add > *w.st.Limit
	w.noRoom = add > 0 && w.st.InstallationFull(add)
	if w.full || w.noRoom {
		return w, nil
	}
	if w.st.WithoutRepos {
		return w, nil
	}
	w.committed, err = s.share(ctx, &w.st, add, to)
	if errors.Is(err, errNoRoom) { // no se tocó ningún tope; settle lo rechaza
		w.noRoom = true
		return w, nil
	}
	if errors.Is(err, errNoQuotas) {
		slog.ErrorContext(ctx, "espacio: los `land` no tienen tope; falta el permiso de project_quota en jig", "error", err)
		w.committed, err = w.st.Used()-w.st.fixed(), nil
	}
	w.shared = err == nil
	return w, err
}

// settle decide y anota en una sola transacción, con el dueño bloqueado y lo de la base leído de nuevo: la reserva es atómica.
func (s *Service) settle(ctx context.Context, o Owner, add int64, then func(context.Context, store.Querier) error, w weighed, retry bool) (State, error) {
	// Comprobar que cabe en la instalación y prometerlo es atómico: de uno en uno, solo con la base.
	turn, err := s.enterInstallation(ctx)
	if err != nil {
		return State{}, err
	}
	leave := sync.OnceFunc(turn)
	defer leave()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return State{}, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	ctx, end := db.WithTx(ctx, tx) // lo que consulta then va por esta conexión
	defer end()
	q := store.New(tx)
	if err := q.LockStorageOwner(ctx, o.key()); err != nil {
		return State{}, err
	}
	st, err := s.read(ctx, q, o)
	if err != nil {
		return State{}, err
	}
	// Los topes que hay en jig pueden ser los que puso otro proceso sin contar lo de este.
	other := slices.ContainsFunc(st.Projects, func(p Project) bool { saved, ok := w.before[p.ID]; return ok && saved != p.saved })
	written := st.reach() // lo que la base ya dice de estos proyectos
	st.adopt(w.st)
	moved := st.fixed() != w.st.fixed() || (st.Limit == nil) != (w.st.Limit == nil) || st.Limit != nil && *st.Limit != *w.st.Limit
	// Un proyecto pudo crecer mientras se bajaban los topes, o apartarse sitio mientras se repartían.
	squeezed := w.shared && !st.WithoutRepos && st.Limit != nil && st.fixed()+add+w.committed > *st.Limit
	over := add > 0 && st.Limit != nil && (w.full || squeezed || st.Used()+add > *st.Limit)
	noRoom := add > 0 && st.global != nil && (w.noRoom || st.InstallationFull(add))
	if retry && (other || moved && (over || squeezed || w.idle && st.Limit != nil)) {
		return State{}, errMoved
	}
	if over || noRoom {
		// Deja anotado lo medido (y los topes ya puestos) antes de rechazar, para que la pantalla lo enseñe. Manda el tope del
		// dueño: es lo que puede arreglar quien lo lee.
		var full *quota.Exceeded
		if over {
			full = s.exceeded(ctx, q, st, add)
		} else {
			full = s.installationExceeded(ctx, q, st, add)
		}
		if err := save(ctx, tx, st); err != nil {
			return st, err
		}
		if err := s.commitPledged(ctx, tx, o); err != nil {
			return st, err
		}
		return st, full
	}
	// Lo que esto va a dejar en la base queda prometido y el turno se suelta antes de then: uno lento no frena a los demás.
	if st.global != nil {
		s.promise(o, st.reach()-written+add)
	}
	leave()
	if then != nil {
		if err := then(ctx, q); err != nil {
			return st, err
		}
		st.Attachments += add
	}
	if !w.idle {
		if err := save(ctx, tx, st); err != nil {
			return st, err
		}
	}
	if err := s.commitPledged(ctx, tx, o); err != nil {
		return st, err
	}
	return st, nil
}

// adopt pone en los proyectos recién leídos lo que se midió de ellos. Uno dado de alta entretanto conserva lo anotado y no se
// vuelve a guardar.
func (st *State) adopt(measured State) {
	byID := make(map[uuid.UUID]Project, len(measured.Projects))
	for _, p := range measured.Projects {
		byID[p.ID] = p
	}
	st.WithoutRepos, st.live = measured.WithoutRepos, measured.live
	for i := range st.Projects {
		p := &st.Projects[i]
		if m, ok := byID[p.ID]; ok {
			p.Bytes, p.Quota, p.saved, p.tip, p.changedAt, p.measured, p.gone = m.Bytes, m.Quota, m.saved, m.tip, m.changedAt, m.measured, m.gone
			p.Uploading, p.Mirror, p.engine = m.Uploading, m.Mirror, m.engine
		} else {
			p.measured = false
		}
		if st.WithoutRepos {
			p.Bytes, p.Quota, p.Uploading, p.Mirror, p.engine = 0, 0, 0, 0, 0
		}
	}
}

// enCola apunta en un lote lo que se escribe con él, en vez de mandarlo.
type enCola struct {
	store.DBTX
	lote *pgx.Batch
}

func (c enCola) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	c.lote.Queue(sql, args...)
	return pgconn.CommandTag{}, nil
}

// save anota lo medido y los topes puestos, todos en una ida.
func save(ctx context.Context, tx pgx.Tx, st State) error {
	if st.WithoutRepos {
		return nil
	}
	lote := &pgx.Batch{}
	q := store.New(enCola{tx, lote})
	for _, p := range st.Projects {
		if !p.measured {
			continue
		}
		err := q.SaveProjectStorage(ctx, store.SaveProjectStorageParams{ProjectID: p.ID, Bytes: p.Bytes, QuotaBytes: p.saved, Tip: p.tip, ChangedAt: p.changedAt})
		if err != nil {
			return err
		}
	}
	if lote.Len() == 0 {
		return nil
	}
	return tx.SendBatch(ctx, lote).Close()
}

// activeFor es cuánto se sigue considerando «en marcha» un proyecto que cambió, y activeWeight cuántas partes del hueco recibe
// frente a la única de uno quieto.
const (
	activeFor    = 24 * time.Hour
	activeWeight = 8
)

// commit es lo más que un proyecto puede llegar a ocupar con su tope. Un tope de 1 byte es «nada más» (0 lo quitaría).
func commit(quotaBytes, used int64) int64 {
	if quotaBytes <= 1 {
		return used
	}
	return max(quotaBytes, used)
}

// share reparte entre los topes de los proyectos lo que queda libre tras reservar reserve bytes, y devuelve lo comprometido.
//
// Primero baja los que sobran y vuelve a medirlos, y solo entonces sube los demás con lo que de verdad queda: en ningún momento
// intermedio la suma de los topes puestos en jig pasa del tope del dueño.
func (s *Service) share(ctx context.Context, st *State, reserve int64, to uuid.UUID) (_ int64, err error) {
	// Quien tiene una subida en marcha (en_marcha.go) recibe el hueco; también cuenta como activo para la instalación.
	uploading := make([]bool, len(st.Projects))
	var uploads, rest int
	for i := range st.Projects {
		p := &st.Projects[i]
		if p.gone {
			continue
		}
		if uploading[i] = s.track(p.ID, p.Uploads(), p.Bytes); uploading[i] {
			uploads++
			p.changedAt = pgtype.Timestamptz{Time: s.now(), Valid: true}
		} else {
			rest++
		}
	}
	defer func() {
		if err == nil || errors.Is(err, errNoQuotas) {
			for i, p := range st.Projects {
				s.gave(p.ID, uploading[i])
			}
		}
	}()
	// Con el disco casi lleno no se le deja crecer a nadie: cada tope baja a lo que ya ocupa (más SmallRoom). jig sigue
	// admitiendo lo que solo borra, también de quien entra directo con `jig`.
	diskFull := authz.DiskFull()
	if st.Limit == nil && st.global == nil && !diskFull {
		// Vuelven al de nacimiento solo los topes que puso jighub: uno puesto a mano en jig se respeta.
		for i := range st.Projects {
			p := &st.Projects[i]
			if p.saved > 0 && p.Quota > 0 {
				if err := s.jig.SetProjectQuota(ctx, p.JigdProject, s.ProjectQuota); err != nil {
					return 0, fmt.Errorf("%w: quitando el tope de %s: %w", ErrUnmeasured, p.JigdProject, err) // idioma: no
				}
				p.Quota = s.ProjectQuota
			}
			p.saved = 0
		}
		return 0, nil
	}
	n := len(st.Projects)
	weight := make([]int64, n)
	// grant es lo apartado para los `land` de un proyecto, más lo que se aparta ahora para to: jig lo contará dentro de su tope.
	grant := make([]int64, n)
	var used, weights, held int64
	pool := reserve // lo que se resta del hueco sin dárselo a nadie
	for i, p := range st.Projects {
		used += p.occupied()
		if !p.gone {
			grant[i] = p.held
			held += p.held
			if p.ID == to {
				grant[i], pool = p.held+reserve, 0
			}
		}
		weight[i] = 1
		switch {
		case uploads > 0:
			if !uploading[i] {
				weight[i] = 0
			}
		case p.changedAt.Valid && s.now().Sub(p.changedAt.Time) < activeFor:
			weight[i] = activeWeight
		}
		if !p.gone { // uno que jig ya no tiene no se lleva parte del hueco
			weights += weight[i]
		}
	}
	others := st.fixed() - held // lo que no es de jig ni está apartado para un `land`
	ceiling := int64(noCeiling)
	if st.Limit != nil {
		ceiling = *st.Limit
	}
	free := max(ceiling-others-pool-used, 0)
	if diskFull {
		free = 0
	}
	// Lo apartado no pasa de lo que queda (un `land` ya entrado y sin soltar cuenta dos veces un momento); primero, lo de ahora.
	var granted int64
	give := func(i int) {
		grant[i] = min(grant[i], free)
		free -= grant[i]
		granted += grant[i]
	}
	now := slices.IndexFunc(st.Projects, func(p Project) bool { return p.ID == to })
	if now >= 0 {
		give(now)
	}
	for i := range st.Projects {
		if i != now {
			give(i)
		}
	}
	// Con tope de instalación, lo que se deja crecer a ciegas (un `land` directo) no pasa de la parte de este dueño.
	if st.global != nil {
		var err error
		if free, err = s.claim(ctx, st, reserve, free, granted+pool+st.Uploads()); err != nil {
			return 0, err
		}
	}
	// Con una subida en marcha los demás no se reparten el hueco: solo conservan lo de una subida corta (pushRoom), sin pasar entre
	// todos de la mitad de lo que queda.
	var spare int64
	if uploads > 0 && rest > 0 {
		spare = min(max(s.SmallRoom, pushRoom), free/2/int64(rest))
		free -= spare * int64(rest)
	}
	target := make([]int64, n)
	committed := make([]int64, n)
	floor := make([]int64, n) // la holgura de quien no tiene sitio; no cuenta en lo comprometido
	set := func(p *Project, bytes int64) error {
		if err := s.jig.SetProjectQuota(ctx, p.JigdProject, bytes); err != nil {
			var je *jigd.Error
			if errors.As(err, &je) && (je.Code == "Forbidden" || je.Code == jigd.CodeOutdated) {
				return fmt.Errorf("%w: %s: %w", errNoQuotas, p.JigdProject, err)
			}
			// Sin respuesta de jig (o si contesta un proxy) puede haberlo puesto o estar por ponerlo: se anota lo pedido. Si
			// contestó él, la petición terminó y lo que diga ahora es lo puesto.
			noted := bytes
			if je != nil && !je.NotJig {
				if u, uerr := s.jig.Usage(ctx, p.JigdProject); uerr == nil {
					noted = u.Quota()
				}
			}
			p.saved = max(p.saved, noted)
			return fmt.Errorf("%w: poniendo el tope de %s: %w", ErrUnmeasured, p.JigdProject, err) // idioma: no
		}
		p.Quota, p.saved = bytes, bytes
		return nil
	}
	for i := range st.Projects {
		p := &st.Projects[i]
		if p.gone {
			target[i], committed[i] = p.occupied(), p.occupied()
			continue
		}
		// En dos pasos para no desbordar con topes grandes.
		target[i] = p.occupied() + grant[i] + free/weights*weight[i] + free%weights*weight[i]/weights
		if uploads > 0 && !uploading[i] {
			target[i] += spare
		}
		target[i] = max(target[i], 1)
		// Nunca por debajo de lo que jig ya cuenta, aunque el dueño esté pasado: ahí no deja crecer, pero un tope menor rechazaría
		// hasta lo que no suma nada.
		floor[i] = max(s.slackFloor(p.ID, p.occupied(), target[i]-p.occupied()), p.engine)
		if p.Quota != 0 && p.Quota <= max(target[i], floor[i]) {
			p.saved = p.Quota
			committed[i] = commit(min(p.Quota, target[i]), p.occupied())
			continue
		}
		if err := set(p, target[i]); err != nil {
			return 0, err
		}
		u, err := s.jig.Usage(ctx, p.JigdProject)
		if err != nil && !jigd.IsNotFound(err) {
			return 0, fmt.Errorf("%w: %s: %w", ErrUnmeasured, p.JigdProject, err)
		}
		if err == nil {
			p.Bytes, p.Uploading, p.Mirror, p.engine = u.Billable(), u.UploadBytes, u.MirrorBytes, u.UsedBytes
		}
		committed[i] = commit(target[i], p.occupied())
	}
	room := ceiling - others - pool
	for _, c := range committed {
		room -= c
	}
	for i := range st.Projects {
		p := &st.Projects[i]
		more := min(target[i]-committed[i], room)
		if p.gone || more <= 0 || committed[i]+more <= p.Quota {
			continue
		}
		if err := set(p, committed[i]+more); err != nil {
			return 0, err
		}
		committed[i] += more
		room -= more
	}
	for i := range st.Projects {
		p := &st.Projects[i]
		if !p.gone && p.Quota < floor[i] {
			if err := set(p, floor[i]); err != nil {
				return 0, err
			}
		}
	}
	total := -granted // quien decide ya suma lo apartado y lo de ahora (settle)
	for _, c := range committed {
		total += c
	}
	return total, nil
}

// exceeded arma el rechazo por falta de espacio.
func (s *Service) exceeded(ctx context.Context, q *store.Queries, st State, add int64) *quota.Exceeded {
	const mb = 1 << 20
	e := &quota.Exceeded{Resource: quota.StorageMB, Limit: int(*st.Limit / mb), Used: int((st.Used() + mb - 1) / mb), Add: int((add + mb - 1) / mb), Uses: st.uses()}
	org := st.Owner.ID
	if st.Owner.Person {
		if len(st.Orgs) == 0 {
			return e
		}
		org = st.Orgs[0]
	}
	e.OrgID = org
	if o, err := q.GetOrg(ctx, org); err == nil {
		e.OrgSlug = o.Slug
	}
	return e
}

// installationExceeded arma el rechazo porque la instalación entera no tiene sitio. Va sin Limit ni Used: acaban en la auditoría
// de la organización, y cuánto ocupa la instalación no es cosa suya.
func (s *Service) installationExceeded(ctx context.Context, q *store.Queries, st State, add int64) *quota.Exceeded {
	const mb = 1 << 20
	e := &quota.Exceeded{Resource: quota.StorageMB, Installation: true, Add: int((add + mb - 1) / mb)}
	org := st.Owner.ID
	if st.Owner.Person {
		if len(st.Orgs) == 0 {
			return e
		}
		org = st.Orgs[0]
	}
	e.OrgID = org
	if o, err := q.GetOrg(ctx, org); err == nil {
		e.OrgSlug = o.Slug
	}
	return e
}

// ReserveStorage corre insert solo si el dueño de la organización puede guardar add bytes más de adjuntos (releases.Storage). Sin
// tope en la instalación solo corre insert sobre q.
func (s *Service) ReserveStorage(ctx context.Context, q store.Querier, org uuid.UUID, add int64, insert func(context.Context, store.Querier) error) error {
	if !s.Enforced() {
		return insert(ctx, q)
	}
	o, err := s.OwnerOf(ctx, org)
	if err != nil {
		return err
	}
	_, err = s.Balance(ctx, o, max(add, 1), insert)
	return err
}

// CheckRoom dice si al dueño de la organización le caben add bytes más (al menos uno: en el tope no entra nada). Es la puerta de
// lo que escribe un proyecto nuevo, que aún no tiene tope en jig: crear, importar y derivar.
func (s *Service) CheckRoom(ctx context.Context, org uuid.UUID, add int64) error {
	if !s.Enforced() {
		return nil
	}
	o, err := s.OwnerOf(ctx, org)
	if err != nil {
		return err
	}
	_, err = s.Balance(ctx, o, max(add, 1), nil)
	return err
}

// holdTTL es cuánto vale un apartado si quien lo tomó desaparece: más que la escritura más larga que admite jig.
const holdTTL = 2 * time.Hour

// Hold aparta el sitio que algo va a ocupar antes de escribirlo. Devuelve *quota.Exceeded si no cabe. Repetirlo con el mismo id
// (un reintento) cambia lo apartado.
func (s *Service) Hold(ctx context.Context, org, id uuid.UUID, bytes int64) error {
	return s.HoldFor(ctx, org, id, bytes, holdTTL)
}

// HoldFor es Hold con otra vigencia: lo que se queda un tiempo en el disco.
func (s *Service) HoldFor(ctx context.Context, org, id uuid.UUID, bytes int64, ttl time.Duration) error {
	if !s.Enforced() {
		return nil
	}
	o, err := s.OwnerOf(ctx, org)
	if err != nil {
		return err
	}
	if err := s.Unhold(ctx, id); err != nil {
		return err
	}
	_, err = s.Balance(ctx, o, max(bytes, 1), func(ctx context.Context, q store.Querier) error {
		return q.PutStorageHold(cross(ctx), store.PutStorageHoldParams{ImportID: id, OrgID: org, Bytes: bytes, TtlSeconds: int32(ttl / time.Second)})
	})
	return err
}

// Unhold suelta lo apartado: lo escrito ya se mide o no llegó a escribirse.
func (s *Service) Unhold(ctx context.Context, id uuid.UUID) error {
	return store.New(s.pool).DropStorageHold(cross(ctx), id)
}

// Reserve es la forma de meter un archivo en el disco de jighub contra el tope de su dueño: se llama ANTES de leerlo o
// construirlo, con lo que va a ocupar (o su máximo), y devuelve la función que suelta lo apartado, que se llama siempre al terminar.
// Lo guardado cuenta desde entonces por su fila: la tabla tiene que estar sumada en la consulta `SumStoredFileBytes`; si no, deja de
// contar al soltar. Devuelve *quota.Exceeded si no cabe (y una función que no hace nada). Vale para organizaciones; un archivo de
// una persona va contra su espacio personal.
func (s *Service) Reserve(ctx context.Context, org uuid.UUID, bytes int64) (release func(), err error) {
	none := func() {}
	if !s.Enforced() {
		return none, nil
	}
	id := uuid.New()
	if err := s.Hold(ctx, org, id, bytes); err != nil {
		return none, err
	}
	return func() {
		if err := s.Unhold(context.WithoutCancel(ctx), id); err != nil {
			slog.WarnContext(ctx, "espacio: no se pudo soltar lo apartado; vence solo", "error", err)
		}
	}, nil
}

// HoldLand aparta lo que un `land` va a meter en project; a done se le llama siempre, al terminar, diciendo si entró:
// si no, el hueco que se le dio a ese proyecto vuelve a repartirse ya. A diferencia de Reserve, lo
// apartado se le da al tope de ese proyecto: jig contará esos bytes, y restarlos del hueco los contaría dos veces. Los repartos
// que haya entretanto lo respetan. Devuelve *quota.Exceeded si no cabe (y una función que no hace nada).
func (s *Service) HoldLand(ctx context.Context, org, project uuid.UUID, bytes int64) (done func(entered bool), err error) {
	none := func(bool) {}
	if !s.Enforced() {
		return none, nil
	}
	o, err := s.OwnerOf(ctx, org)
	if err != nil {
		return none, err
	}
	id := uuid.New()
	_, err = s.reserve(ctx, o, max(bytes, 1), project, func(ctx context.Context, q store.Querier) error {
		return q.PutLandHold(cross(ctx), store.PutLandHoldParams{
			ImportID: id, OrgID: org, ProjectID: project, Bytes: max(bytes, 1), TtlSeconds: int32(holdTTL / time.Second)})
	})
	if err != nil {
		return none, err
	}
	return func(entered bool) {
		if err := s.Unhold(context.WithoutCancel(ctx), id); err != nil {
			slog.WarnContext(ctx, "espacio: no se pudo soltar lo apartado; vence solo", "error", err)
		}
		if !entered {
			s.Rebalance(context.WithoutCancel(ctx), org)
		}
	}, nil
}

// Rebalance vuelve a repartir los topes en jig del dueño de la organización, tras soltar lo apartado. Si falla, lo hace la
// vuelta siguiente de Sweep.
func (s *Service) Rebalance(ctx context.Context, org uuid.UUID) {
	if !s.Enforced() {
		return
	}
	o, err := s.OwnerOf(ctx, org)
	if err == nil {
		_, err = s.Balance(ctx, o, 0, nil)
	}
	if err != nil {
		slog.WarnContext(ctx, "espacio: los topes se repartirán en la vuelta siguiente", "error", err)
	}
}

// HoldCopy es Hold para derivar: la copia ocupará lo que ocupa el original.
func (s *Service) HoldCopy(ctx context.Context, org, id uuid.UUID, from string) error {
	if !s.Enforced() {
		return nil
	}
	var add int64
	u, err := s.jig.Usage(ctx, from)
	var je *jigd.Error
	switch {
	case err == nil:
		add = u.Billable()
	case errors.As(err, &je) && je.Code == jigd.CodeOutdated: // no sabe medir: solo cuenta que quede algo libre
	default:
		return fmt.Errorf("%w: %s: %w", ErrUnmeasured, from, err)
	}
	return s.Hold(ctx, org, id, add)
}

// ProjectAdded pone su tope a un proyecto recién registrado. Si falla, lo pone la vuelta siguiente de Sweep.
func (s *Service) ProjectAdded(ctx context.Context, p store.Project) {
	if !s.Enforced() {
		return
	}
	o, err := s.OwnerOf(ctx, p.OrgID)
	if err == nil {
		_, err = s.Balance(ctx, o, 0, nil)
	}
	if err != nil {
		slog.WarnContext(ctx, "espacio: el proyecto nuevo aún no tiene tope", "proyecto", p.Slug, "error", err)
	}
}

// TransferFits dice si al dueño de la organización `to` le cabe p, que hoy paga otra (código, historia, adjuntos de sus
// versiones, paquetes y ejecuciones de tareas). Devuelve *quota.Exceeded si no. Si las dos organizaciones las paga el mismo, no suma nada. Sin transacción abierta.
func (s *Service) TransferFits(ctx context.Context, p store.Project, to uuid.UUID) error {
	if !s.Enforced() {
		return nil
	}
	from, err := s.OwnerOf(ctx, p.OrgID)
	if err != nil {
		return err
	}
	dest, err := s.OwnerOf(ctx, to)
	if err != nil || from == dest {
		return err
	}
	o, err := s.Overview(ctx, from)
	if err != nil {
		return err
	}
	var size int64
	for _, x := range o.Projects {
		if x.ID == p.ID {
			size += x.occupied()
		}
	}
	for _, r := range o.Releases {
		if r.ProjectID == p.ID {
			size += r.Bytes
		}
	}
	for _, k := range o.Packages {
		if k.ProjectID == p.ID {
			size += k.Bytes
		}
	}
	for _, r := range o.Runs {
		if r.ProjectID == p.ID {
			size += r.Bytes
		}
	}
	return s.Fits(ctx, to, size)
}

// ReleaseSize es lo que ocupan los adjuntos de una versión.
type ReleaseSize struct {
	ProjectID uuid.UUID
	Tag       string
	Files     int
	Bytes     int64
}

// PackageSize es lo que ocupan las versiones vigentes de un paquete.
type PackageSize struct {
	ProjectID    uuid.UUID
	Format, Name string
	Versions     int
	Bytes        int64
}

// RunSize es lo que ocupan las ejecuciones de tareas de un proyecto: archivos, registros y salidas. Ya va en
// State.Other.TaskFiles: es su reparto, no se suma otra vez.
type RunSize struct {
	ProjectID uuid.UUID
	Runs      int
	Bytes     int64
}

// Overview es el espacio de un dueño con sus versiones, paquetes y ejecuciones, para Ajustes → Espacio.
type Overview struct {
	State
	Releases []ReleaseSize
	Packages []PackageSize
	Runs     []RunSize
}

// Overview mide y reparte al momento; si jig no contesta enseña lo último anotado.
func (s *Service) Overview(ctx context.Context, o Owner) (Overview, error) {
	ctx = cross(ctx)
	q := store.New(s.pool)
	st, err := s.Balance(ctx, o, 0, nil)
	if errors.Is(err, ErrUnmeasured) {
		slog.WarnContext(ctx, "espacio: se muestran las cifras anteriores", "error", err)
		if st, err = s.read(ctx, q, o); err == nil {
			st.Stale = true
		}
	}
	if err != nil {
		return Overview{}, err
	}
	out := Overview{State: st}
	var rows []store.ListReleaseStorageRow
	var packages []store.ListPackageStorageRow
	var runs []store.ListRunStorageRow
	qj := store.New(db.Joined{Pool: s.pool})
	if err := db.Juntas(ctx,
		func(ctx context.Context) (err error) { rows, err = qj.ListReleaseStorage(ctx, st.Orgs); return err },
		func(ctx context.Context) (err error) { packages, err = qj.ListPackageStorage(ctx, st.Orgs); return err },
		func(ctx context.Context) (err error) { runs, err = qj.ListRunStorage(ctx, st.Orgs); return err },
	); err != nil {
		return Overview{}, err
	}
	for _, r := range rows {
		out.Releases = append(out.Releases, ReleaseSize{ProjectID: r.ProjectID, Tag: r.Tag, Files: int(r.Files), Bytes: r.Bytes})
	}
	for _, r := range packages {
		out.Packages = append(out.Packages, PackageSize{ProjectID: r.ProjectID, Format: r.Format, Name: r.Name, Versions: int(r.Files), Bytes: r.Bytes})
	}
	for _, r := range runs {
		out.Runs = append(out.Runs, RunSize{ProjectID: r.ProjectID, Runs: int(r.Runs), Bytes: r.Bytes})
	}
	return out, nil
}

// Sweep es la vuelta periódica: reparte el hueco de cada dueño y avisa a quien se acerca al tope. El fallo de un dueño no corta
// a los demás.
func (s *Service) Sweep(ctx context.Context) error {
	ctx = cross(ctx)
	var orgs []uuid.UUID
	var err error
	// Con tope de instalación la parte de cada dueño depende de todos los demás, y quien se quedó sin hueco en jig no puede cambiar
	// nada que lo señale: cada tanto se repasan todos.
	// Además, la primera vuelta del proceso pasa dos veces por todos: los topes de antes de poner el de la instalación cuentan
	// enteros hasta que se bajan (primera pasada), y solo entonces queda hueco que repartir (segunda).
	first := s.Total > 0 && !s.spread.Load()
	// Al llenarse el disco (o al recuperarse) se repasan todos en esta vuelta, y cada tanto mientras siga lleno.
	diskFull := authz.DiskFull()
	flipped := s.diskWasFull.Swap(diskFull) != diskFull
	everyone := first || flipped || (s.Total > 0 || diskFull) && s.now().Unix()/60%installationEvery == 0
	if s.Incremental && !everyone {
		orgs, err = store.New(s.pool).ListOrgsToSweep(ctx, int32(s.now().Unix()/60%1440))
	} else {
		orgs, err = store.New(s.pool).ListOrgsWithStorage(ctx)
	}
	if err != nil {
		return err
	}
	passes := 1
	if first {
		passes = 2
	}
	var failed []error
	for pass := range passes {
		last := pass == passes-1
		seen := map[Owner]bool{}
		for _, org := range orgs {
			if err := ctx.Err(); err != nil {
				return err
			}
			o, err := s.OwnerOf(ctx, org)
			if err != nil {
				if last {
					failed = append(failed, err)
				}
				continue
			}
			if seen[o] {
				continue
			}
			seen[o] = true
			st, err := s.Balance(ctx, o, 0, nil)
			if !last {
				continue // lo que falle aquí vuelve a fallar en la segunda y se cuenta allí
			}
			if err == nil {
				err = s.markFull(ctx, st)
			}
			if err == nil {
				err = s.alert(ctx, st)
			}
			if err != nil {
				failed = append(failed, fmt.Errorf("%s: %w", o.key(), err))
			}
		}
		s.lowered.Store(true)
	}
	s.spread.Store(true)
	// Al final: que jig tarde en listar las copias no retrasa el reparto.
	if err := s.reconcileCopies(ctx); err != nil {
		failed = append(failed, fmt.Errorf("copias de proyectos borrados: %w", err)) // idioma: no
	}
	if err := s.alertAdmins(ctx); err != nil {
		failed = append(failed, fmt.Errorf("avisos a la administración: %w", err)) // idioma: no
	}
	return errors.Join(failed...)
}

// markFull anota en los proyectos del dueño si llegó a su tope: es lo que frena el texto nuevo sin sumar en cada escritura.
func (s *Service) markFull(ctx context.Context, st State) error {
	ids := make([]uuid.UUID, len(st.Projects))
	for i, p := range st.Projects {
		ids[i] = p.ID
	}
	return store.New(s.pool).SetStorageOwnerFull(ctx, store.SetStorageOwnerFullParams{OwnerFull: st.Limit != nil && st.Used() >= *st.Limit, ProjectIds: ids})
}
