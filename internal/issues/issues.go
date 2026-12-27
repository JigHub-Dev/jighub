// Package issues son los Issues de jighub: número propio por proyecto, estado con motivo, asignados (personas y agentes),
// hitos, plantillas, bloqueo de la conversación y el enlace con los lands de jig (`fixes #12` cierra el issue cuando le
// toca según quién prueba, link.go, y lo reabre si el @N se revierte).
//
// La conversación (comentarios, reacciones, menciones, línea de tiempo), las etiquetas y los avisos no se duplican: un
// issue es el sujeto ("issue", "12") de internal/conv y sus etiquetas son las de internal/labels. Guía: docs/ISSUES.md.
//
// El paquete no decide permisos: la capa web y la API llaman a authz.Can y pasan a quien actúa. Lo que puede quien abrió un
// issue sin triaje está aquí (RightsOf, D36), y quien escribe la aplica antes de SetTitle, de la descripción y de Reopen.
package issues

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/labels"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Errores que las capas de arriba traducen a respuestas.
var (
	ErrNotFound     = idioma.NuevoError(textos.IssuesENoExiste)
	ErrTitle        = idioma.NuevoError(textos.IssuesETitulo)
	ErrReason       = idioma.NuevoError(textos.IssuesEMotivoCierre)
	ErrDuplicate    = idioma.NuevoError(textos.IssuesEDuplicado)
	ErrAssignee     = idioma.NuevoError(textos.IssuesEAsignado)
	ErrAgentName    = idioma.NuevoError(textos.IssuesENombreAgente)
	ErrMilestone    = idioma.NuevoError(textos.IssuesEHito)
	ErrImporting    = idioma.NuevoError(textos.IssuesEImportando)
	ErrMilestoneDue = idioma.NuevoError(textos.IssuesEHitoFecha)
	ErrMilestoneTit = idioma.NuevoError(textos.IssuesEHitoTitulo)
	ErrMilestoneDup = idioma.NuevoError(textos.IssuesEHitoRepetido)
	ErrLocked       = idioma.NuevoError(textos.IssuesEBloqueada)
	ErrState        = idioma.NuevoError(textos.IssuesEEstado)
	ErrKind         = idioma.NuevoError(textos.IssuesETipoFijo)
	ErrStatus       = idioma.NuevoError(textos.IssuesEColumna)
	ErrLockReason   = idioma.NuevoError(textos.IssuesEMotivoBloqueo)
	ErrSectionOff   = idioma.NuevoError(textos.IssuesEApagados)
)

// Cierre: motivos.
const (
	Resolved   = "resolved"
	NotPlanned = "not_planned"
	Duplicate  = "duplicate"
)

// Kinds: tipos que vienen de la plantilla.
var Kinds = []string{"issue", "pregunta", "idea"}

// Columnas del tablero de un issue abierto.
var Statuses = []string{"todo", "doing", "review"}

// LockReasons son los motivos con que se bloquea una conversación (como en GitHub).
var LockReasons = []string{"", "resuelto", "ruido", "fuera-de-tema", "acalorado"}

// Service reúne la base de datos y los módulos que reutiliza.
type Service struct {
	pool   *pgxpool.Pool
	q      store.Querier
	conv   *conv.Service
	labels *labels.Service

	// Notes devuelve las notas largas de un @N (jig `--notes`). Nil las ignora: el motivo basta para `fixes #N`.
	Notes func(ctx context.Context, jigdProject string, tx uint64) (string, error)
	// Jig comprueba que un @N sea el cambio de su marca de unión (marks.go). Sin él, una marca que cierra algo no se gasta.
	Jig Motor
	// Now es el reloj (las pruebas lo cambian).
	Now func() time.Time
	// Room es el tope de espacio del dueño para lo dejado en un pedido; nil: sin tope.
	Room Room
	// Brake, si está, frena a un agente que llegó a su presupuesto de tokens: la cola no le reparte.
	Brake func(ctx context.Context, project uuid.UUID, agent *uuid.UUID) error
	// OnBreaker se llama una vez cada vez que la cola frena a un agente por reversiones (cortacircuitos.go). Nil no hace nada.
	OnBreaker func(ctx context.Context, p conv.Project, stop BreakerStop)
	// Opening corre dentro de la transacción que crea el issue, ya con su número: lo que escriba (con ctx) entra con él, y si
	// falla no se crea. Nil no hace nada.
	Opening func(ctx context.Context, p conv.Project, actor conv.Actor, number int, labelIDs []uuid.UUID) error
	// OnOpen se llama con cada issue recién abierto (ya con sus etiquetas y asignados). Nil no hace nada.
	OnOpen func(ctx context.Context, p conv.Project, actor conv.Actor, i Issue)
	// Maintainers son las personas que mantienen el proyecto (la capa web lo pone con notify.Maintainers): a ellas avisa la cola.
	Maintainers func(ctx context.Context, projectID uuid.UUID) ([]uuid.UUID, error)
	// OnQuestion se llama con cada pregunta de un agente recién hecha o respondida (x.State lo dice); by es la cuenta que lo
	// hizo. Nil no hace nada.
	OnQuestion func(ctx context.Context, p conv.Project, x Question, by uuid.UUID)
	// OnQueued se llama con cada issue que queda para repartir en la cola de agentes (cola_avisos.go).
	OnQueued func(ctx context.Context, p conv.Project, w QueuedWork)
	// OnQueueMove se llama con lo que le pasa a una tarea de la cola: la toman, la sueltan, caduca o sale (cola_avisos.go).
	OnQueueMove func(ctx context.Context, p conv.Project, m QueueMove)
	// OnExhausted se llama con un issue que agotó sus intentos; agent es el nombre con que lo tuvo el último.
	OnExhausted func(ctx context.Context, p conv.Project, number int, agent string, tries, max int)
	// OnDrained se llama cuando la cola se queda sin tareas (cola_vacia.go); con error, se reintenta en la pasada siguiente.
	OnDrained func(ctx context.Context, p conv.Project, d QueueDrain) error
	// OnOffHours se llama cuando un agente pide trabajo en p fuera de su horario.
	OnOffHours func(ctx context.Context, p conv.Project, agent uuid.UUID, until time.Time)
	// OnStuck se llama cuando un agente empieza a decir que está atascado, una vez por atasco (avance_avisos.go). account es la
	// cuenta con que lo dijo y agent, el nombre; su línea no viaja.
	OnStuck func(ctx context.Context, p conv.Project, account uuid.UUID, agent string, since time.Time)
	// StuckResponders son las personas miembros de p que responden por esa cuenta: a ellas se les avisa del atasco. Nil: a nadie.
	StuckResponders func(ctx context.Context, p conv.Project, account uuid.UUID) ([]uuid.UUID, error)
	// OnErrandRead se llama con el primer acuse de un recado (recados.go). Nil no hace nada.
	OnErrandRead func(ctx context.Context, ack ErrandAck)
	// JigFolders son las carpetas de jig del proyecto, para que la cola no ponga a otro donde ya hay alguien (cola_choques.go).
	// Nil: la cola solo sabe lo suyo y los avisos de intención.
	JigFolders func(ctx context.Context, project uuid.UUID) ([]jigd.Folder, error)

	unmatched *unmatchedSweep // cola_barrido.go; puntero: Service se copia (autor_escribe.go)

	// OnPlanCreated se llama tras crear un plan (plan.go); OnPlanDone, al cerrarse la última sub-tarea abierta de un issue
	// (listos.go). Nil no hacen nada.
	OnPlanCreated func(ctx context.Context, p conv.Project, actor conv.Actor, plan Plan)
	OnPlanDone    func(ctx context.Context, p conv.Project, actor conv.Actor, number, total int)
	// OnMilestone se llama cuando un hito se cierra (open false) o se reabre. Nil no hace nada.
	OnMilestone func(ctx context.Context, p conv.Project, actor conv.Actor, id uuid.UUID, title string, open bool)
	// OnIncidentAuto avisa de que se encendió que los incidentes de un proyecto vayan solos a la cola: el que ya esté abierto también
	// va. Nil lo ignora.
	OnIncidentAuto func(projectID uuid.UUID)
	// CanUserRead dice si una cuenta puede leer un proyecto (la capa web lo pone con authz.Can). Decide a quién se le avisa y qué
	// suscripciones viajan con una transferencia. Nil: solo se da por leído el proyecto del propio issue.
	CanUserRead func(ctx context.Context, userID, projectID uuid.UUID) bool
	// QueueAccess dice si una cuenta todavía puede leer el proyecto y si puede trabajar en él; la cola no cuenta como freno a
	// quien ya no (cola_sin_acceso.go). Nil: todas pueden.
	QueueAccess AccessCheck
	// MayCloseFrom dice si la cuenta que entra un land puede cerrar issues de `target` (el suyo u otro) (`fixes
	// otro#12`). Si no, la mención queda como referencia. Nil: cualquier cuenta puede. Un agente sin cuenta nunca cierra fuera
	// de su proyecto: no llega a preguntarse (mayCloseFrom, link.go). Un error es que no se pudo saber: no se decide nada.
	MayCloseFrom func(ctx context.Context, account store.User, target uuid.UUID) (bool, error)
}

// userReads dice si la cuenta puede leer `target`, mirando desde un issue de `own`.
func (s *Service) userReads(ctx context.Context, userID, own, target uuid.UUID) bool {
	if s.CanUserRead != nil {
		return s.CanUserRead(ctx, userID, target)
	}
	return own == target
}

// New crea el servicio y registra el tipo de sujeto "issue" en conv.
func New(pool *pgxpool.Pool, q store.Querier, c *conv.Service, l *labels.Service) *Service {
	s := &Service{pool: pool, q: q, conv: c, labels: l, Now: time.Now, unmatched: &unmatchedSweep{}}
	c.Register(s.kind())
	return s
}

func (s *Service) kind() conv.Kind {
	return conv.Kind{
		Name:         "issue",
		Label:        "issue",
		Subscribable: true,
		EveryComment: true,
		Ref:          func(key string) string { return "#" + key },
		Path:         func(key string) string { return "/issues/" + key },
		Exists: func(ctx context.Context, q store.Querier, projectID uuid.UUID, key string) (bool, error) {
			n, err := strconv.ParseInt(key, 10, 32)
			if err != nil {
				return false, nil
			}
			return q.IssueExists(ctx, store.IssueExistsParams{ProjectID: projectID, Number: int32(n)})
		},
		Title: func(ctx context.Context, q store.Querier, projectID uuid.UUID, key string) string {
			n, err := strconv.ParseInt(key, 10, 32)
			if err != nil {
				return ""
			}
			t, _ := q.IssueTitle(ctx, store.IssueTitleParams{ProjectID: projectID, Number: int32(n)})
			return t
		},
		Found: func(ctx context.Context, q store.Querier, projectID uuid.UUID, keys []string) (map[string]string, error) {
			return conv.FoundByNumber(keys, func(key string) (int32, bool) {
				n, err := strconv.ParseInt(key, 10, 32)
				return int32(n), err == nil
			}, func(numbers []int32) (map[int32]string, error) {
				rows, err := q.IssueTitles(ctx, store.IssueTitlesParams{ProjectID: projectID, Numbers: numbers})
				titles := make(map[int32]string, len(rows))
				for _, r := range rows {
					titles[r.Number] = r.Title
				}
				return titles, err
			})
		},
		Locked: func(ctx context.Context, q store.Querier, projectID uuid.UUID, key string) (bool, error) {
			n, err := strconv.ParseInt(key, 10, 32)
			if err != nil {
				return false, nil
			}
			i, err := q.GetIssue(ctx, store.GetIssueParams{ProjectID: projectID, Number: int32(n)})
			if errors.Is(err, pgx.ErrNoRows) {
				return false, nil
			}
			return i.Locked, err
		},
	}
}

// Subject es el sujeto de conversación de un issue.
func Subject(p conv.Project, number int) conv.Subject {
	return conv.Subject{Project: p, Kind: "issue", Key: strconv.Itoa(number)}
}

// Assignee es quien tiene el issue asignado.
type Assignee struct {
	Name   string
	Kind   string // person | agent
	UserID *uuid.UUID
}

// Issue es un issue listo para pintar o serializar.
type Issue struct {
	ID        uuid.UUID
	ProjectID uuid.UUID
	Number    int
	Title     string
	Kind      string
	// TypeID es el tipo de issue de la organización (tipos.go); Type y TypeColor los rellenan las lecturas completas y las listas.
	TypeID    *uuid.UUID
	Type      string
	TypeColor string
	// Estimate son los puntos estimados (estimaciones.go); EstimateLabel, cómo se escriben en la escala del proyecto («M», «3»).
	// Las lecturas completas y las listas la rellenan, y la quitan si el proyecto no estima; Get la deja sin etiqueta.
	Estimate      *int
	EstimateLabel string
	// Due es la fecha límite, AAAA-MM-DD (fecha_limite.go); vacía sin ella.
	Due            string
	State          string // open | closed
	CloseReason    string
	DuplicateOf    int
	Status         string // todo | doing | review (abierto)
	Accepted       bool
	Author         conv.Author
	AuthorID       *uuid.UUID
	MilestoneID    *uuid.UUID
	MilestoneTitle string
	Locked         bool
	LockReason     string
	CreatedAt      time.Time
	UpdatedAt      time.Time
	ClosedAt       *time.Time
	ClosedBy       string
	ClosedByTx     uint64
	// ClosedByProjectID es el proyecto del land que lo cerró cuando no es el del issue (`fixes otro#12`); uuid.Nil: el mismo.
	// Load rellena ClosedByProject con su slug, o ClosedByHidden si quien mira no puede leer ese proyecto.
	ClosedByProjectID uuid.UUID
	ClosedByProject   string
	ClosedByHidden    bool
	PinnedAt          *time.Time // fijado en la lista (hasta MaxPinned por proyecto); nil = no fijado
	Assignees         []Assignee
	Labels            []labels.Label
	Comments          int

	// Relaciones (sub-issues y dependencias): el número del padre (0 = sin padre), el progreso de los hijos y los
	// bloqueadores que siguen abiertos. Ver relations.go.
	Parent       int
	SubTotal     int
	SubClosed    int
	OpenBlockers int
}

// Open dice si está abierto.
func (i Issue) Open() bool { return i.State == "open" }

// ClosedByLand dice si lo cerró el @tx de ese proyecto. `@5` solo identifica un land dentro de su proyecto: con el cierre cruzado
// hay que mirar también de cuál.
func (i Issue) ClosedByLand(landProject uuid.UUID, tx uint64) bool {
	if i.ClosedByTx == 0 || i.ClosedByTx != tx {
		return false
	}
	if i.ClosedByProjectID == uuid.Nil {
		return i.ProjectID == landProject
	}
	return i.ClosedByProjectID == landProject
}

// Pinned dice si está fijado arriba de la lista del proyecto.
func (i Issue) Pinned() bool { return i.PinnedAt != nil }

// Ref es cómo se escribe: #12.
func (i Issue) Ref() string { return "#" + strconv.Itoa(i.Number) }

// ReasonLabel es el motivo de cierre en palabras, las que entiende el buscador (Query.String).
func ReasonLabel(r string) string { return ReasonText(textos.IssuesEEspanol(), r) }

// ReasonText es ReasonLabel en el idioma de ctx, para enseñarlo.
func ReasonText(ctx context.Context, r string) string {
	switch r {
	case Resolved:
		return textos.IssuesEResuelto.T(ctx)
	case NotPlanned:
		return textos.IssuesENoSeHara.T(ctx)
	case Duplicate:
		return textos.IssuesEEsDuplicado.T(ctx)
	}
	return r
}

func fromRow(r store.Issue) Issue {
	i := Issue{
		ID: r.ID, ProjectID: r.ProjectID, Number: int(r.Number), Title: r.Title, Kind: r.Kind, State: r.State, Status: r.Status, Accepted: r.Accepted, TypeID: r.TypeID,
		Author: conv.Author{Kind: r.AuthorKind, Name: r.AuthorName, ID: r.AuthorID}, AuthorID: r.AuthorID, MilestoneID: r.MilestoneID,
		Locked: r.Locked, LockReason: r.LockReason, CreatedAt: r.CreatedAt.Time, UpdatedAt: r.UpdatedAt.Time,
	}
	i.Due = dueText(r.DueOn)
	if r.Estimate != nil {
		v := int(*r.Estimate)
		i.Estimate = &v
	}
	if r.CloseReason != nil {
		i.CloseReason = *r.CloseReason
	}
	if r.DuplicateOf != nil {
		i.DuplicateOf = int(*r.DuplicateOf)
	}
	if r.ClosedAt.Valid {
		t := r.ClosedAt.Time
		i.ClosedAt = &t
	}
	if r.ClosedBy != nil {
		i.ClosedBy = *r.ClosedBy
	}
	if r.PinnedAt.Valid {
		t := r.PinnedAt.Time
		i.PinnedAt = &t
	}
	if r.ClosedByTx != nil {
		i.ClosedByTx = uint64(*r.ClosedByTx)
	}
	if r.ClosedByProjectID != nil {
		i.ClosedByProjectID = *r.ClosedByProjectID
	}
	return i
}

func listRow(r store.ListIssuesRow) Issue {
	i := fromRow(store.Issue{
		ID: r.ID, ProjectID: r.ProjectID, Number: r.Number, Title: r.Title, Kind: r.Kind, State: r.State, CloseReason: r.CloseReason,
		DuplicateOf: r.DuplicateOf, Status: r.Status, Accepted: r.Accepted, AuthorKind: r.AuthorKind, AuthorID: r.AuthorID,
		AuthorName: r.AuthorName, MilestoneID: r.MilestoneID, Locked: r.Locked, LockReason: r.LockReason, CreatedAt: r.CreatedAt,
		UpdatedAt: r.UpdatedAt, ClosedAt: r.ClosedAt, ClosedBy: r.ClosedBy, ClosedByTx: r.ClosedByTx, ClosedByProjectID: r.ClosedByProjectID,
		PinnedAt: r.PinnedAt, TypeID: r.TypeID, Estimate: r.Estimate, DueOn: r.DueOn,
	})
	if r.MilestoneTitle != nil {
		i.MilestoneTitle = *r.MilestoneTitle
	}
	i.Comments = int(r.CommentCount)
	i.Parent, i.SubTotal, i.SubClosed, i.OpenBlockers = int(r.ParentNumber), int(r.SubTotal), int(r.SubClosed), int(r.OpenBlockers)
	return i
}

// inTx corre f dentro de una transacción.
func (s *Service) inTx(ctx context.Context, f func(ctx context.Context, q *store.Queries) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	in, end := db.WithTx(ctx, tx)
	defer end()
	if err := f(in, store.New(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func cleanTitle(t string) (string, error) {
	t = strings.Join(strings.Fields(t), " ")
	// Un título de solo caracteres invisibles deja una fila en blanco en cada lista.
	if n := len([]rune(t)); n < 1 || n > 200 || !labels.HasVisible(t) {
		return "", ErrTitle
	}
	return t, nil
}

// NextNumber toma el siguiente número del proyecto. Issues y propuestas comparten la numeración: un `#7` es uno u otro.
func NextNumber(ctx context.Context, q store.Querier, projectID uuid.UUID) (int, error) {
	n, err := q.NextProjectNumber(ctx, projectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrImporting
	}
	return int(n), err
}

// CreateInput es lo que se necesita para abrir un issue.
type CreateInput struct {
	Title       string
	Body        string
	Kind        string
	LabelIDs    []uuid.UUID
	Assignees   []string
	MilestoneID *uuid.UUID
	TypeID      *uuid.UUID // tipo de issue; debe ser de la organización del proyecto
	Estimate    string     // «3» o «M», según la escala del proyecto; vacío: sin estimar
	Due         string     // fecha límite AAAA-MM-DD; vacía: sin ella
	// Lock es para el issue que sale de otra cosa (una discusión): corre lo primero en la transacción
	// que lo crea, bloquea la fila de origen y dice si ya no puede dar un issue. Si falla, no se cobra ni se gasta número.
	Lock func(ctx context.Context, q store.Querier) error
	// InTx corre dentro de la transacción que crea el issue, ya con su número: si falla, no se crea nada.
	InTx func(ctx context.Context, q store.Querier, number int) error
	// Queue lo mete en la cola de agentes en la misma transacción. Solo a nombre de una persona; quien llama ya comprobó
	// project.land.
	Queue *QueueSpec
}

// Create abre un issue. El issue y su descripción se crean en la misma transacción; las etiquetas y los asignados se aplican
// después, con sus eventos.
func (s *Service) Create(ctx context.Context, p conv.Project, actor conv.Actor, in CreateInput) (Issue, error) {
	title, err := cleanTitle(in.Title)
	if err != nil {
		return Issue{}, err
	}
	kind := in.Kind
	if kind == "" {
		kind = "issue"
	}
	if !has(Kinds, kind) {
		return Issue{}, ErrKind
	}
	if in.Queue != nil && (actor.Kind == "agent" || actor.UserID == nil) {
		return Issue{}, ErrQueuePerson
	}
	// Crear llega también desde fuera de las rutas de issues (una discusión).
	if dst, err := s.q.ProjectByID(ctx, p.ID); err != nil {
		return Issue{}, err
	} else if dst.IssuesOff {
		return Issue{}, ErrSectionOff
	}
	// Antes de abrir la transacción: un cuerpo que no cabe o que no se puede leer no llega a crear nada.
	opening, err := conv.ReadOpening(ctx, in.Body)
	if err != nil {
		return Issue{}, err
	}
	body := strings.TrimSpace(in.Body)
	// Primera contribución (conv/retencion.go): el issue espera en la cola y no se toma número ni se crea nada.
	if held, err := s.conv.Holds(ctx, p, actor); err != nil {
		return Issue{}, err
	} else if held && in.Queue != nil {
		return Issue{}, conv.ErrHeldConversion // lo retenido no guarda su sitio en la cola
	} else if held {
		return Issue{}, s.holdIssue(ctx, p, actor, title, body, in)
	}
	if in.Queue != nil {
		if err := s.expireQueue(ctx, p); err != nil {
			return Issue{}, err
		}
	}
	var row store.Issue
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if in.Queue == nil {
			return s.openRow(ctx, q, p, actor, in, title, kind, body, opening, &row)
		}
		if err := queueRoom(ctx, q, p, 1); err != nil {
			return err
		}
		if err := s.openRow(ctx, q, p, actor, in, title, kind, body, opening, &row); err != nil {
			return err
		}
		size, level := int16(in.Queue.Size), int16(in.Queue.Level)
		_, err := q.QueuePut(ctx, store.QueuePutParams{IssueID: row.ID, ProjectID: p.ID, Priority: int16(in.Queue.Priority), AddedBy: actor.UserID, Needs: in.Queue.Needs,
			Folders: in.Queue.Folders, Size: &size, Level: &level})
		return err
	})
	if err != nil {
		return Issue{}, err
	}
	// El issue ya está guardado: un fallo de aquí en adelante se registra y no se devuelve, o quien reintenta abriría otro.
	sub := Subject(p, int(row.Number))
	late := func(what string, err error) {
		slog.WarnContext(ctx, "issues: abierto sin "+what, "proyecto", p.Slug, "issue", row.Number, "error", err)
	}
	for _, id := range in.LabelIDs {
		// Al aprobar uno que esperaba, una etiqueta que ya no existe no dice nada.
		if _, err := s.labels.Apply(ctx, sub, id, actor); err != nil && !conv.IsReleasing(ctx) {
			late("una etiqueta", err)
		}
	}
	for _, a := range in.Assignees {
		// A quien no participa (un responsable de plantilla) se le salta. Lo que escribe una persona lo comprueba antes
		// CheckAssignees.
		if err := s.Assign(ctx, p, int(row.Number), actor, a); err != nil && !errors.Is(err, errOutsider) {
			late("un asignado", err)
		}
	}
	out := fromRow(row)
	if err := s.fillTypes(ctx, []conv.Project{p}, []*Issue{&out}); err != nil {
		late("el nombre del tipo", err)
	}
	if err := s.fillEstimates(ctx, []*Issue{&out}); err != nil {
		late("la estimación", err)
	}
	if s.OnOpen != nil {
		s.OnOpen(ctx, p, actor, out)
	}
	if in.Queue != nil {
		s.queueAdded(ctx, p, QueuedWork{Number: out.Number, Priority: in.Queue.Priority, Needs: in.Queue.Needs, By: *actor.UserID})
	}
	return out, nil
}

// openRow abre el issue dentro de la transacción de q: número, cupos, fila, descripción y lo que se guarda con ella. Lo usan
// Create y CreatePlan, que comprueban antes el título, el texto y la sección.
func (s *Service) openRow(ctx context.Context, q *store.Queries, p conv.Project, actor conv.Actor, in CreateInput, title, kind, body string, opening conv.Opening, row *store.Issue) error {
	// Orden de bloqueo: primero la fila de origen (Lock), como en la purga (conv/purga.go, lockChain); después el número
	// (NextNumber) y al final el cupo de la cuenta y el texto del proyecto (ChargeIn). Transferir e importar toman el
	// número antes de tocar el texto del proyecto: al revés aquí es un abrazo mortal con ellos.
	if in.Lock != nil {
		if err := in.Lock(ctx, q); err != nil {
			return err
		}
	}
	n, err := NextNumber(ctx, q, p.ID)
	if err != nil {
		return err
	}
	if err := s.conv.ChargeIn(ctx, q, actor, p.ID, conv.WriteIssue, len(title)+len(body)); err != nil {
		return err
	}
	if in.MilestoneID != nil {
		if _, err := q.GetMilestone(ctx, store.GetMilestoneParams{ProjectID: p.ID, ID: *in.MilestoneID}); err != nil {
			return ErrMilestone
		}
	}
	*row, err = q.InsertIssue(ctx, store.InsertIssueParams{
		ProjectID: p.ID, Number: int32(n), Title: title, Kind: kind, AuthorKind: actor.Kind, AuthorID: actor.UserID,
		AuthorName: actor.Name, MilestoneID: in.MilestoneID,
	})
	if err != nil {
		return err
	}
	if in.TypeID != nil {
		ok, err := q.SetIssueType(ctx, store.SetIssueTypeParams{ProjectID: p.ID, Number: int32(n), TypeID: in.TypeID})
		if err != nil {
			return err
		}
		if ok == 0 {
			return ErrType
		}
		row.TypeID = in.TypeID
	}
	if strings.TrimSpace(in.Estimate) != "" {
		scale, err := q.GetEstimateScale(ctx, p.ID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		v, err := ParseEstimate(scale, in.Estimate)
		if err != nil {
			return err
		}
		if _, err := q.SetIssueEstimate(ctx, store.SetIssueEstimateParams{ProjectID: p.ID, Number: int32(n), Estimate: v}); err != nil {
			return err
		}
		row.Estimate = v
	}
	if strings.TrimSpace(in.Due) != "" {
		v, err := ParseDue(in.Due)
		if err != nil {
			return err
		}
		if _, err := q.SetIssueDue(ctx, store.SetIssueDueParams{ProjectID: p.ID, Number: int32(n), DueOn: v}); err != nil {
			return err
		}
		row.DueOn = v
	}
	if in.InTx != nil {
		if err := in.InTx(ctx, q, int(n)); err != nil {
			return err
		}
	}
	if err := s.conv.OpenIn(ctx, q, Subject(p, n), actor, opening); err != nil {
		return err
	}
	if err := s.conv.MarkReleased(ctx, strconv.Itoa(int(n))); err != nil {
		return err
	}
	if s.Opening != nil {
		if err := s.Opening(ctx, p, actor, int(n), in.LabelIDs); err != nil {
			return err
		}
	}
	// Los lands que entren desde ahora pueden decir `fixes #N`: el escaneo arranca en la punta de este momento.
	if _, err := q.GetIssueScanState(ctx, p.ID); errors.Is(err, pgx.ErrNoRows) {
		tip, err := q.TrunkTip(ctx, p.ID)
		if err != nil {
			return err
		}
		return q.SetIssueScanState(ctx, store.SetIssueScanStateParams{ProjectID: p.ID, ScannedTx: tip})
	} else {
		return err
	}
}

// Touch marca el issue como actualizado (un comentario, una etiqueta…): es lo que ordena «actualizados».
func (s *Service) Touch(ctx context.Context, p conv.Project, number int) error {
	return s.q.TouchIssue(ctx, store.TouchIssueParams{ProjectID: p.ID, Number: int32(number)})
}

// Get devuelve un issue sin sus listas.
func (s *Service) Get(ctx context.Context, p conv.Project, number int) (Issue, error) {
	r, err := s.q.GetIssue(ctx, store.GetIssueParams{ProjectID: p.ID, Number: int32(number)})
	if errors.Is(err, pgx.ErrNoRows) {
		return Issue{}, ErrNotFound
	} else if err != nil {
		return Issue{}, err
	}
	return fromRow(r), nil
}

// Load devuelve un issue con sus asignados, etiquetas e hito.
func (s *Service) Load(ctx context.Context, p conv.Project, number int) (Issue, error) {
	i, err := s.Get(ctx, p, number)
	if err != nil {
		return i, err
	}
	return i, s.complete(ctx, p, &i, func(ctx context.Context) error { return s.fillEstimates(ctx, []*Issue{&i}) })
}

// LoadRest completa lo que trajo Get como Load, y devuelve además la escala de estimación del proyecto, que así se lee una vez.
func (s *Service) LoadRest(ctx context.Context, p conv.Project, i *Issue) (scale string, err error) {
	err = s.complete(ctx, p, i, func(ctx context.Context) (err error) {
		if scale, err = s.EstimateScale(ctx, p.ID); err != nil || i.Estimate == nil {
			return err
		}
		if scale != "" {
			i.EstimateLabel = EstimateLabel(scale, *i.Estimate)
		} else {
			i.Estimate = nil
		}
		return nil
	})
	return scale, err
}

// complete pone en el issue sus listas y lo que cuelga de él, todo en la misma tanda de lecturas (db.Juntas).
func (s *Service) complete(ctx context.Context, p conv.Project, i *Issue, estimate func(context.Context) error) error {
	number := strconv.Itoa(i.Number)
	return db.Juntas(ctx,
		func(ctx context.Context) error {
			if i.MilestoneID != nil {
				if m, err := s.q.GetMilestone(ctx, store.GetMilestoneParams{ProjectID: p.ID, ID: *i.MilestoneID}); err == nil {
					i.MilestoneTitle = m.Title
				}
			}
			return nil
		},
		func(ctx context.Context) error {
			as, err := s.q.ListAssignees(ctx, i.ID)
			if err != nil {
				return err
			}
			i.Assignees = toAssignees(as)
			return nil
		},
		func(ctx context.Context) error {
			ls, err := s.labels.ForSubjects(ctx, p, "issue", []string{number})
			if err != nil {
				return err
			}
			i.Labels = ls[number]
			return nil
		},
		func(ctx context.Context) error { return s.fillTypes(ctx, []conv.Project{p}, []*Issue{i}) },
		estimate,
		func(ctx context.Context) error {
			if i.ClosedByProjectID != uuid.Nil && i.ClosedByProjectID != p.ID {
				if !conv.CanRead(ctx, p.ID, i.ClosedByProjectID) {
					i.ClosedByHidden = true
				} else if row, err := s.q.ProjectByID(ctx, i.ClosedByProjectID); err == nil {
					i.ClosedByProject = row.Slug
				}
			}
			return nil
		},
		func(ctx context.Context) error { return s.withCounts(ctx, i) },
	)
}

func toAssignees(rows []store.IssueAssignee) []Assignee {
	out := make([]Assignee, 0, len(rows))
	for _, a := range rows {
		out = append(out, Assignee{Name: a.Name, Kind: a.Kind, UserID: a.UserID})
	}
	return out
}

// SetTitle cambia el título.
func (s *Service) SetTitle(ctx context.Context, p conv.Project, number int, actor conv.Actor, title string) error {
	t, err := cleanTitle(title)
	if err != nil {
		return err
	}
	old, err := s.Get(ctx, p, number)
	if err != nil {
		return err
	}
	if old.Title == t {
		return nil
	}
	var notify func(context.Context)
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		var err error
		if notify, err = s.rename(ctx, q, p, number, actor, t); err != nil || notify == nil {
			return err
		}
		// Se cobra con el cambio: si no se guarda, no cuenta.
		return s.conv.ChargeIn(ctx, q, actor, p.ID, conv.WriteComment, len(t))
	})
	if err != nil {
		return err
	}
	if notify != nil {
		notify(ctx)
	}
	return nil
}

type seenTitleKey struct{}

// WithSeenTitle ata a SetTitle y SetTitleAs el título que la persona tenía delante: si ya es otro, devuelven conv.ErrStale y
// no tocan nada.
func WithSeenTitle(ctx context.Context, title string) context.Context {
	return context.WithValue(ctx, seenTitleKey{}, title)
}

// rename pone el título y anota el cambio en la transacción q: quien elimina títulos anteriores (PurgeTitle) ve las dos cosas
// o ninguna. notify, después de confirmar; nil si ya era ese.
func (s *Service) rename(ctx context.Context, q store.Querier, p conv.Project, number int, actor conv.Actor, title string) (func(context.Context), error) {
	row, err := q.GetIssueForUpdate(ctx, store.GetIssueForUpdateParams{ProjectID: p.ID, Number: int32(number)})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil || row.Title == title {
		return nil, err
	}
	if seen, ok := ctx.Value(seenTitleKey{}).(string); ok && row.Title != seen {
		return nil, conv.ErrStale
	}
	if _, err := q.SetIssueTitle(ctx, store.SetIssueTitleParams{ProjectID: p.ID, Number: int32(number), Title: title}); err != nil {
		return nil, err
	}
	// Quien pone el título lo paga a su cuota de texto (SetTitle, SetTitleAs) y queda anotado: al eliminarlo se le devuelve.
	paid := actor.UserID
	if actor.Kind == "system" {
		paid = nil
	}
	return s.conv.RecordPaidEventIn(ctx, q, Subject(p, number), actor, "renamed", map[string]any{"from": row.Title, "to": title}, paid)
}

// SetKind cambia el tipo (issue, pregunta, idea).
func (s *Service) SetKind(ctx context.Context, p conv.Project, number int, actor conv.Actor, kind string) error {
	if !has(Kinds, kind) {
		return ErrKind
	}
	old, err := s.Get(ctx, p, number)
	if err != nil {
		return err
	}
	if old.Kind == kind {
		return nil
	}
	if err := s.q.SetIssueKind(ctx, store.SetIssueKindParams{ProjectID: p.ID, Number: int32(number), Kind: kind}); err != nil {
		return err
	}
	return s.conv.RecordEvent(ctx, Subject(p, number), actor, "retyped", map[string]any{"from": old.Kind, "to": kind})
}

// SetAccepted marca el issue como aceptado por un mantenedor.
func (s *Service) SetAccepted(ctx context.Context, p conv.Project, number int, actor conv.Actor, accepted bool) error {
	old, err := s.Get(ctx, p, number)
	if err != nil {
		return err
	}
	if old.Accepted == accepted {
		return nil
	}
	if err := s.q.SetIssueAccepted(ctx, store.SetIssueAcceptedParams{ProjectID: p.ID, Number: int32(number), Accepted: accepted}); err != nil {
		return err
	}
	return s.conv.RecordEvent(ctx, Subject(p, number), actor, "accepted", map[string]any{"on": accepted})
}

// SetStatus mueve un issue abierto entre las columnas del tablero.
func (s *Service) SetStatus(ctx context.Context, p conv.Project, number int, actor conv.Actor, status string) error {
	if !has(Statuses, status) {
		return ErrStatus
	}
	old, err := s.Get(ctx, p, number)
	if err != nil {
		return err
	}
	if !old.Open() {
		return ErrState
	}
	if old.Status == status {
		return nil
	}
	if err := s.q.SetIssueStatus(ctx, store.SetIssueStatusParams{ProjectID: p.ID, Number: int32(number), Status: status}); err != nil {
		return err
	}
	return s.conv.RecordEvent(ctx, Subject(p, number), actor, "moved", map[string]any{"from": old.Status, "to": status})
}

// Lock bloquea la conversación (solo quien tiene permiso de escritura puede seguir comentando) y Unlock la abre.
func (s *Service) Lock(ctx context.Context, p conv.Project, number int, actor conv.Actor, reason string) error {
	if !has(LockReasons, reason) {
		return ErrLockReason
	}
	if err := s.q.SetIssueLock(ctx, store.SetIssueLockParams{ProjectID: p.ID, Number: int32(number), Locked: true, LockReason: reason}); err != nil {
		return err
	}
	return s.conv.RecordEvent(ctx, Subject(p, number), actor, "locked", map[string]any{"reason": reason})
}

// ErrAgentUnlock: abrir lo que alguien bloqueó es moderar.
var ErrAgentUnlock = idioma.NuevoError(textos.IssuesEDesbloqueoAgente)

// Unlock abre de nuevo la conversación.
func (s *Service) Unlock(ctx context.Context, p conv.Project, number int, actor conv.Actor) error {
	if actor.Kind == "agent" {
		old, err := s.Get(ctx, p, number)
		if err != nil {
			return err
		}
		if old.Locked {
			return ErrAgentUnlock
		}
	}
	if err := s.q.SetIssueLock(ctx, store.SetIssueLockParams{ProjectID: p.ID, Number: int32(number), Locked: false, LockReason: ""}); err != nil {
		return err
	}
	return s.conv.RecordEvent(ctx, Subject(p, number), actor, "unlocked", nil)
}

// Close cierra el issue con motivo. Para un duplicado, of es el número del issue original.
func (s *Service) Close(ctx context.Context, p conv.Project, number int, actor conv.Actor, reason string, of int) error {
	return s.closeWith(ctx, p, number, actor, reason, of, landRef{})
}

// duplicateError es ErrDuplicate diciendo qué pasa con el original que se dio.
func duplicateError(t idioma.Con2[string, int], of int) error {
	return &textos.IssuesEDetalle{Causa: ErrDuplicate, Frase: func(ctx context.Context) string {
		return t.T(ctx, textos.IssuesEDuplicado.T(ctx), of)
	}}
}

// CheckDuplicate dice si #of sirve como original de #number. Quien comenta y cierra a la vez lo pregunta antes de guardar el
// comentario: si el cierre fallara después, el comentario ya estaría y al reintentar saldría repetido.
func (s *Service) CheckDuplicate(ctx context.Context, p conv.Project, number, of int) error {
	if of <= 0 {
		return ErrDuplicate
	}
	if of == number {
		return duplicateError(textos.IssuesEDuplicadoEste, of)
	}
	if ok, err := s.q.IssueExists(ctx, store.IssueExistsParams{ProjectID: p.ID, Number: int32(of)}); err != nil {
		return err
	} else if !ok {
		return duplicateError(textos.IssuesEDuplicadoFalta, of)
	}
	return nil
}

// landRef es el land que cierra un issue: su @N y el proyecto donde entró (que puede no ser el del issue). El valor cero es
// «ninguno» (un cierre a mano).
type landRef struct {
	Tx      uint64
	Project conv.Project
	// Al reabrir un cierre hecho sin esperar las pruebas: quién lo cerró y qué @N se revirtió (con Tx).
	closedBy string
	reverted uint64
}

// label es cómo se nombra el land desde el issue `p`: `@12`, o `otro@12` si es de otro proyecto.
func (l landRef) label(p conv.Project) string {
	if l.Tx == 0 {
		return ""
	}
	if l.Project.ID != uuid.Nil && l.Project.ID != p.ID {
		return l.Project.Slug + "@" + strconv.FormatUint(l.Tx, 10)
	}
	return "@" + strconv.FormatUint(l.Tx, 10)
}

func (s *Service) closeWith(ctx context.Context, p conv.Project, number int, actor conv.Actor, reason string, of int, land landRef) error {
	byTx := land.Tx
	if reason != Resolved && reason != NotPlanned && reason != Duplicate {
		return ErrReason
	}
	var dup *int32
	if reason == Duplicate {
		if err := s.CheckDuplicate(ctx, p, number, of); err != nil {
			return err
		}
		v := int32(of)
		dup = &v
	}
	var btx *int64
	var bproj *uuid.UUID
	if byTx > 0 {
		v := int64(byTx)
		btx = &v
		if land.Project.ID != uuid.Nil && land.Project.ID != p.ID {
			id := land.Project.ID
			bproj = &id
		}
	}
	r, err := s.q.CloseIssue(ctx, store.CloseIssueParams{ProjectID: p.ID, Number: int32(number), CloseReason: &reason, DuplicateOf: dup, ClosedBy: &actor.Name, ClosedByTx: btx, ClosedByProjectID: bproj})
	if errors.Is(err, pgx.ErrNoRows) {
		if _, gerr := s.Get(ctx, p, number); gerr != nil {
			return gerr
		}
		return ErrState // ya estaba cerrado
	} else if err != nil {
		return err
	}
	data := map[string]any{"reason": reason}
	if dup != nil {
		data["of"] = of
	}
	if byTx > 0 {
		data["tx"] = byTx
		if bproj != nil {
			data["project"] = land.Project.Slug
		}
	}
	if err := s.afterClose(ctx, p, fromRow(r), actor, data, land); err != nil {
		return err
	}
	// En la historia del original, sin avisar a nadie.
	if dup != nil {
		return s.relEvent(ctx, p, of, actor, "dup_added", "", number)
	}
	return nil
}

// afterClose deja el evento y avisa de un cierre ya guardado.
func (s *Service) afterClose(ctx context.Context, p conv.Project, i Issue, actor conv.Actor, data map[string]any, land landRef) error {
	s.queueNoticesDone(ctx, p, i.Number) // cerrado ya no espera a nadie en la cola
	if err := s.conv.RecordEvent(ctx, Subject(p, i.Number), actor, "closed", data); err != nil {
		return err
	}
	if err := s.notifyState(ctx, p, i, actor, "closed", land); err != nil {
		return err
	}
	return s.notifyUnblocked(ctx, p, i, actor)
}

// Reopen reabre un issue cerrado.
func (s *Service) Reopen(ctx context.Context, p conv.Project, number int, actor conv.Actor) error {
	if err := s.notConverted(ctx, p, number); err != nil {
		return err
	}
	return s.reopenWith(ctx, p, number, actor, nil, landRef{})
}

// reopenWith reabre con los datos del evento; `revert` es el land que revirtió al que lo había cerrado (cero: a mano).
func (s *Service) reopenWith(ctx context.Context, p conv.Project, number int, actor conv.Actor, data map[string]any, revert landRef) error {
	before, err := s.Get(ctx, p, number) // la reapertura borra de qué era duplicado
	if err != nil {
		return err
	}
	r, err := s.q.ReopenIssue(ctx, store.ReopenIssueParams{ProjectID: p.ID, Number: int32(number)})
	if errors.Is(err, pgx.ErrNoRows) {
		if _, gerr := s.Get(ctx, p, number); gerr != nil {
			return gerr
		}
		return ErrState
	} else if err != nil {
		return err
	}
	return s.afterReopen(ctx, p, fromRow(r), actor, data, revert, before.DuplicateOf)
}

// afterReopen deja el evento y avisa de una reapertura ya guardada.
func (s *Service) afterReopen(ctx context.Context, p conv.Project, i Issue, actor conv.Actor, data map[string]any, revert landRef, wasDuplicateOf int) error {
	if err := s.conv.RecordEvent(ctx, Subject(p, i.Number), actor, "reopened", data); err != nil {
		return err
	}
	if wasDuplicateOf > 0 {
		if err := s.relEvent(ctx, p, wasDuplicateOf, actor, "dup_removed", "", i.Number); err != nil {
			return err
		}
	}
	return s.notifyState(ctx, p, i, actor, "reopened", revert)
}

// notifyState avisa a las personas suscritas (quien lo abrió, comentó, tiene asignado o fue mencionado, salvo quien lo
// silenció) de que el issue se cerró o reabrió, sin avisar a quien lo hizo. A los agentes asignados se les avisa por su nombre. Va a «Avisos» (conv_notices): solo llega a personas.
// Quien ya no puede leer el proyecto no recibe nada, y el land de otro proyecto solo se nombra a quien puede leer ese otro.
func (s *Service) notifyState(ctx context.Context, p conv.Project, i Issue, actor conv.Actor, kind string, land landRef) error {
	sub := Subject(p, i.Number)
	ids, err := s.q.IssueNoticeRecipients(ctx, store.IssueNoticeRecipientsParams{ProjectID: p.ID, SubjectKey: strconv.Itoa(i.Number)})
	if err != nil {
		return err
	}
	foreign := land.Tx != 0 && land.Project.ID != uuid.Nil && land.Project.ID != p.ID
	text := func(userID *uuid.UUID) string {
		why := land.label(p)
		if why == "" {
			return i.Title
		}
		if foreign && (userID == nil || !s.userReads(ctx, *userID, p.ID, land.Project.ID)) {
			why = "un cambio de otro proyecto"
			if land.closedBy != "" {
				why = "lo había cerrado " + land.closedBy + " y se revirtió " + why
			}
		} else if land.closedBy != "" {
			why = "lo había cerrado " + land.closedBy + "; " + landRef{Tx: land.reverted, Project: land.Project}.label(p) + " se revirtió en " + why
		}
		return i.Title + " (" + why + ")"
	}
	for _, id := range ids {
		if actor.UserID != nil && *actor.UserID == id || !s.userReads(ctx, id, p.ID, p.ID) {
			continue
		}
		id := id
		if err := s.conv.Notify(ctx, sub, &id, "", kind, actor, text(&id)); err != nil {
			return err
		}
	}
	as, err := s.q.ListAssignees(ctx, i.ID)
	if err != nil {
		return err
	}
	for _, a := range as {
		if a.Kind == "agent" && !(actor.Kind == "agent" && actor.Name == a.Name) {
			if err := s.conv.Notify(ctx, sub, nil, a.Name, kind, actor, text(a.UserID)); err != nil {
				return err
			}
		}
	}
	if kind == "closed" {
		// Un cierre solo informa: queda en el registro de Avisos, pero no espera a nadie, así que no entra a «Avisos».
		return s.q.MarkClosedNoticesRead(ctx, store.MarkClosedNoticesReadParams{ProjectID: p.ID, SubjectKey: strconv.Itoa(i.Number)})
	}
	return nil
}

func has(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// Labels es el servicio de etiquetas que usa este (para las pruebas y para quien quiera crear etiquetas junto con issues).
func (s *Service) Labels() *labels.Service { return s.labels }
