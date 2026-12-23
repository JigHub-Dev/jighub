// Package quota decide cuánto puede usar cada organización según su plan. Es la única puerta de las cuotas: las altas de
// `accounts`, `tokens`, `onboarding` y `community` llaman a Check dentro de su transacción, la auditoría se consulta desde
// AuditSince y la pantalla «Plan y facturación» lee el uso con Summarize. El espacio en disco es por dueño y no por organización:
// sus límites salen de aquí y lo mide y reparte internal/espacio.
//
// Los recuentos solo rigen en el modo `cloud` (Service.Enforce). En `single` cada organización nace en el plan `autoalojado`, que no
// limita nada, y Check devuelve nil sin consultar la base. El espacio rige además si la instalación fija StorageBaseMB.
package quota

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/store"
)

// SmallChange es lo que ocupa como mucho un cambio «que casi no ocupa» (un arreglo de pocas líneas): el tope de espacio no lo
// frena en jighub, y en jig cada proyecto sin sitio conserva esa holgura (espacio.Service.SmallRoom).
const SmallChange = 256 << 10

// Resource es lo que un plan limita.
type Resource string

const (
	Members       Resource = "members"         // personas de la organización, más las invitaciones pendientes (reservan plaza)
	Projects      Resource = "projects"        // proyectos registrados
	Agents        Resource = "agents"          // agentes que son miembros de la organización
	TokensPerUser Resource = "tokens_per_user" // tokens vigentes de una misma cuenta
	StorageMB     Resource = "storage_mb"      // MB de código, historial y adjuntos de versiones, sumados por dueño (internal/espacio)
	AuditDays     Resource = "audit_days"      // días de auditoría que la organización puede consultar (nada se borra)
	RunsPerMonth  Resource = "runs_month"      // ejecuciones de tareas creadas en el mes natural (UTC); ver runs.go
)

// All lista los recursos en el orden en que se muestran.
var All = []Resource{Members, Projects, Agents, TokensPerUser, StorageMB, AuditDays, RunsPerMonth}

// Valid dice si es un recurso que existe.
func (r Resource) Valid() bool {
	for _, x := range All {
		if x == r {
			return true
		}
	}
	return false
}

// Label es el nombre que ve la persona.
func (r Resource) Label() string {
	switch r {
	case Members:
		return "miembros"
	case Projects:
		return "proyectos"
	case Agents:
		return "agentes"
	case TokensPerUser:
		return "tokens por persona"
	case StorageMB:
		return "almacenamiento"
	case AuditDays:
		return "retención de la auditoría"
	case RunsPerMonth:
		return "ejecuciones al mes"
	}
	return string(r)
}

// Unit es la unidad de un límite («MB», «días»); vacía para los recuentos.
func (r Resource) Unit() string {
	switch r {
	case StorageMB:
		return "MB"
	case AuditDays:
		return "días"
	}
	return ""
}

// Counted dice si es un recurso que se cuenta por unidades en cada alta (Check). El almacenamiento va por bytes
// (ReserveStorage), la auditoría es un tope de consulta (AuditSince) y las ejecuciones se cuentan por mes (CountRun).
func (r Resource) Counted() bool {
	return r == Members || r == Projects || r == Agents || r == TokensPerUser
}

// Planes que siembra la migración.
const (
	PlanFree       = "gratis"
	PlanSelfHosted = "autoalojado"
)

// Exceeded es el error de una cuota agotada. Lleva lo necesario para decirle a la persona qué límite, cuánto usa y cómo subirlo.
type Exceeded struct {
	OrgID    uuid.UUID
	OrgSlug  string
	Resource Resource
	Limit    int
	Used     int
	Add      int
	PlanKey  string
	PlanName string
	Manual   bool   // el límite lo fijó el administrador de la instalación, no el plan
	Subject  string // para los tokens: la cuenta que ya llegó a su límite
	// Installation: quien no tiene sitio es la instalación entera, no el dueño; Limit y Used van a 0.
	Installation bool
}

// StoragePath es la pantalla donde se ve qué ocupa sitio y se libera.
const StoragePath = "/ajustes/espacio"

// BillingPath es la pantalla donde se resuelve: «Plan y facturación» de la organización, o Ajustes → Espacio si es de espacio.
func (e *Exceeded) BillingPath() string {
	if e.Resource == StorageMB {
		return StoragePath
	}
	return "/orgs/" + e.OrgSlug + "/facturacion"
}

// Size escribe un tamaño como lo lee una persona: «3,2 GB», «480 MB», «12 KB». Las unidades son de 1024.
func Size(bytes int64) string {
	switch {
	case bytes >= 1<<30:
		return decimal(float64(bytes)/(1<<30)) + " GB"
	case bytes >= 1<<20:
		return decimal(float64(bytes)/(1<<20)) + " MB"
	case bytes >= 1<<10:
		return decimal(float64(bytes)/(1<<10)) + " KB"
	}
	return fmt.Sprintf("%d B", bytes)
}

// decimal deja un decimal con coma, y ninguno si es cero.
func decimal(v float64) string {
	return strings.Replace(strings.TrimSuffix(fmt.Sprintf("%.1f", v), ".0"), ".", ",", 1)
}

// InstallationFullMessage es lo que se le dice a quien pide meter algo cuando la instalación entera llegó a su tope.
const InstallationFullMessage = "no queda sitio en el servidor: la instalación llegó a su tope de almacenamiento y por ahora no entra contenido nuevo. Lo tuyo no se toca; vuelve a probar más tarde o avisa a quien la administra"

func (e *Exceeded) Error() string {
	limit := e.noun(e.Limit)
	switch {
	case e.Installation:
		return InstallationFullMessage
	case e.Resource == StorageMB:
		need := ""
		if e.Add > 1 {
			need = " y esto necesita " + Size(int64(e.Add)<<20) + " más"
		}
		return fmt.Sprintf("No queda espacio: el dueño de este proyecto ya ocupa %s de %s entre código, historial, adjuntos y paquetes%s. Para hacer sitio borra adjuntos, retira versiones de paquetes o borra la copia de tus propuestas cerradas o unidas (Ajustes → Espacio). Si borras un proyecto, la copia que se guarda de él sigue contando hasta que caduca; quitar archivos del código no libera, y nada se borra solo.",
			Size(int64(e.Used)<<20), Size(int64(e.Limit)<<20), need)
	case e.Resource == RunsPerMonth && e.Manual:
		return fmt.Sprintf("El administrador de la instalación fijó el límite de esta organización en %s y este mes ya van %d. El cupo vuelve el día 1 (UTC); pídele que lo suba si no puede esperar.", limit, e.Used)
	case e.Resource == RunsPerMonth:
		return fmt.Sprintf("El plan %s permite %s y este mes ya van %d. El cupo vuelve el día 1 (UTC); pide un plan mayor si no puede esperar (mira «Plan y facturación»).", e.PlanName, limit, e.Used)
	case e.Resource == TokensPerUser && e.Manual:
		return fmt.Sprintf("El administrador de la instalación fijó el límite de esta organización en %s y %s ya tiene %d. Revoca alguno o pídele que lo suba.", limit, e.Subject, e.Used)
	case e.Resource == TokensPerUser:
		return fmt.Sprintf("El plan %s permite %s y %s ya tiene %d. Revoca alguno o pide un plan mayor (mira «Plan y facturación»).", e.PlanName, limit, e.Subject, e.Used)
	case e.Manual:
		return fmt.Sprintf("El administrador de la instalación fijó el límite de esta organización en %s y ya se usan %d.%s Pídele que lo suba o libera cupo.", limit, e.Used, e.fixed())
	}
	return fmt.Sprintf("El plan %s permite %s y ya se usan %d.%s Libera cupo o pide un plan mayor (mira «Plan y facturación»).", e.PlanName, limit, e.Used, e.fixed())
}

// fixed avisa de que el tope de proyectos o de agentes no se libera solo. El de miembros no: las invitaciones que reservan plaza
// vencen.
func (e *Exceeded) fixed() string {
	if e.Resource == Projects || e.Resource == Agents {
		return " No es cuestión de esperar."
	}
	return ""
}

// noun escribe un límite con su nombre: «5 miembros», «500 MB de almacenamiento».
func (e *Exceeded) noun(n int) string {
	switch e.Resource {
	case Members:
		return fmt.Sprintf("%d miembros (las invitaciones pendientes también cuentan)", n)
	case TokensPerUser:
		return fmt.Sprintf("%d tokens vigentes por persona", n)
	case StorageMB:
		return fmt.Sprintf("%d MB de espacio", n)
	case AuditDays:
		return fmt.Sprintf("%d días de auditoría", n)
	case RunsPerMonth:
		return fmt.Sprintf("%d ejecuciones de tareas al mes", n)
	}
	return fmt.Sprintf("%d %s", n, e.Resource.Label())
}

// Usage es lo que una organización usa hoy.
type Usage struct {
	Members  int // personas
	Pending  int // invitaciones pendientes
	Agents   int
	Projects int
}

// Used es lo que cuenta contra el límite de un recurso de la organización. Los tokens son por cuenta: se cuentan con CheckTokens.
func (u Usage) Used(r Resource) int {
	switch r {
	case Members:
		return u.Members + u.Pending
	case Projects:
		return u.Projects
	case Agents:
		return u.Agents
	}
	return 0
}

// Service son las cuotas.
type Service struct {
	pool *pgxpool.Pool
	// Enforce es verdadero en el modo cloud. En single no se limita nada salvo el espacio, si hay StorageBaseMB.
	Enforce bool
	// StorageBaseMB es el tope de espacio por dueño de los planes base (JIGHUB_OWNER_STORAGE_MB; 0: sin tope).
	StorageBaseMB int64
	// MergedFreeMB es cuánto de los archivos de propuestas unidas deja de contar por dueño (JIGHUB_MERGED_FREE_MB; 0: nada).
	MergedFreeMB int64
	// StorageUsed dice cuánto ocupa el dueño de una organización (lo conecta internal/espacio). nil: solo sus archivos de versiones.
	StorageUsed func(ctx context.Context, org uuid.UUID) (int64, error)
}

// StorageEnforced dice si el espacio tiene tope en esta instalación.
func (s *Service) StorageEnforced() bool { return s != nil && (s.Enforce || s.StorageBaseMB > 0) }

// BasePlans son los planes cuyo espacio pone la instalación y que, entre las organizaciones que creó una persona, lo comparten:
// el gratis y el que reciben las organizaciones nuevas.
func (s *Service) BasePlans() []string {
	if def := s.DefaultPlan(); def != PlanFree {
		return []string{PlanFree, def}
	}
	return []string{PlanFree}
}

// LimitOf es el límite que un plan da a un recurso en esta instalación (nil: ilimitado).
func (s *Service) LimitOf(p store.Plan, r Resource) *int {
	if r == StorageMB && slices.Contains(s.BasePlans(), p.Key) {
		if s == nil || s.StorageBaseMB <= 0 {
			return nil
		}
		n := int(s.StorageBaseMB)
		return &n
	}
	return PlanLimit(p, r)
}

// New crea el servicio. enforce es verdadero solo en el modo cloud.
func New(pool *pgxpool.Pool, enforce bool) *Service { return &Service{pool: pool, Enforce: enforce} }

// DefaultPlan es el plan en el que nace una organización: `gratis` en la nube y `autoalojado` en una instalación propia.
func (s *Service) DefaultPlan() string {
	if s != nil && s.Enforce {
		return PlanFree
	}
	return PlanSelfHosted
}

// Provision deja a una organización recién creada con su plan inicial. Si ya tiene suscripción no hace nada.
func (s *Service) Provision(ctx context.Context, q store.Querier, org uuid.UUID) error {
	_, err := q.InsertOrgSubscription(ctx, store.InsertOrgSubscriptionParams{OrgID: org, PlanKey: s.DefaultPlan(), Provider: "sim"})
	if errors.Is(err, pgx.ErrNoRows) { // ya tenía
		return nil
	}
	return err
}

// PlanLimit es el límite que da un plan a un recurso (nil: ilimitado).
func PlanLimit(p store.Plan, r Resource) *int {
	var v *int32
	switch r {
	case Members:
		v = p.LimitMembers
	case Projects:
		v = p.LimitProjects
	case Agents:
		v = p.LimitAgents
	case TokensPerUser:
		v = p.LimitTokensPerUser
	case StorageMB:
		v = p.LimitStorageMb
	case AuditDays:
		v = p.LimitAuditDays
	case RunsPerMonth:
		v = p.LimitRunsMonth
	}
	if v == nil {
		return nil
	}
	n := int(*v)
	return &n
}

// Limits es el plan de una organización y el límite efectivo de cada recurso (plan, con lo fijado a mano por encima).
type Limits struct {
	Plan   store.Plan
	Sub    store.OrgSubscription
	Limit  map[Resource]*int // nil: ilimitado
	Manual map[Resource]bool // el límite viene de org_quota_overrides
}

// Limits lee el plan y los límites efectivos de una organización.
func (s *Service) Limits(ctx context.Context, q store.Querier, org uuid.UUID) (Limits, error) {
	l := Limits{Limit: map[Resource]*int{}, Manual: map[Resource]bool{}}
	sub, err := q.GetOrgSubscription(ctx, org)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		sub = store.OrgSubscription{OrgID: org, PlanKey: s.DefaultPlan(), Status: "activa", Provider: "sim"}
	case err != nil:
		return l, err
	}
	l.Sub = sub
	if l.Plan, err = q.GetPlan(ctx, sub.PlanKey); err != nil {
		return l, fmt.Errorf("el plan %q no existe: %w", sub.PlanKey, err)
	}
	for _, r := range All {
		l.Limit[r] = s.LimitOf(l.Plan, r)
	}
	ovs, err := q.ListQuotaOverrides(ctx, org)
	if err != nil {
		return l, err
	}
	for _, o := range ovs {
		r := Resource(o.Resource)
		l.Manual[r] = true
		l.Limit[r] = nil
		if o.LimitValue != nil {
			n := int(*o.LimitValue)
			l.Limit[r] = &n
		}
	}
	// El tope de espacio que la administración puso a una persona vale en sus organizaciones de plan base.
	if l.Limit[StorageMB] != nil && !l.Manual[StorageMB] && slices.Contains(s.BasePlans(), l.Plan.Key) {
		grant, err := q.GetStorageGrantOfOrg(ctx, org)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return l, err
		}
		if err == nil {
			n := int(grant)
			l.Limit[StorageMB] = &n
		}
	}
	return l, nil
}

// Usage cuenta lo que usa una organización.
func (s *Service) Usage(ctx context.Context, q store.Querier, org uuid.UUID) (Usage, error) {
	u, err := q.OrgUsage(ctx, org)
	if err != nil {
		return Usage{}, err
	}
	return Usage{Members: int(u.Members), Pending: int(u.PendingInvitations), Agents: int(u.Agents), Projects: int(u.Projects)}, nil
}

// lock serializa las comprobaciones de una misma organización hasta el final de la transacción de q: dos altas a la vez no
// pueden pasar las dos por el último cupo.
func lock(ctx context.Context, q store.Querier, org uuid.UUID) error {
	_, err := q.LockOrgForQuota(ctx, org)
	return err
}

func (s *Service) exceeded(ctx context.Context, q store.Querier, org uuid.UUID, l Limits, r Resource, used, add int) *Exceeded {
	e := &Exceeded{OrgID: org, Resource: r, Limit: *l.Limit[r], Used: used, Add: add, PlanKey: l.Plan.Key, PlanName: l.Plan.Name, Manual: l.Manual[r]}
	if o, err := q.GetOrg(ctx, org); err == nil {
		e.OrgSlug = o.Slug
	}
	return e
}

// Check dice si la organización puede sumar n unidades de un recurso. Debe llamarse dentro de la transacción que hace el cambio
// (q): bloquea la organización hasta que termine, y así la comprobación y el alta son una sola cosa. Devuelve *Exceeded si no cabe.
// Con la cuota apagada (modo single) devuelve nil sin consultar nada.
func (s *Service) Check(ctx context.Context, q store.Querier, org uuid.UUID, r Resource, n int) error {
	if s == nil || !s.Enforce || n <= 0 || !r.Counted() || r == TokensPerUser {
		return nil
	}
	if err := lock(ctx, q, org); err != nil {
		return err
	}
	l, err := s.Limits(ctx, q, org)
	if err != nil {
		return err
	}
	lim := l.Limit[r]
	if lim == nil {
		return nil
	}
	u, err := s.Usage(ctx, q, org)
	if err != nil {
		return err
	}
	if used := u.Used(r); used+n > *lim {
		return s.exceeded(ctx, q, org, l, r, used, n)
	}
	return nil
}

// CheckJoin comprueba la plaza de quien acepta una invitación. Su propia invitación ya reservaba la plaza, así que lo que se compara
// con el límite son las personas que ya son miembros, sin las invitaciones pendientes.
func (s *Service) CheckJoin(ctx context.Context, q store.Querier, org uuid.UUID) error {
	if s == nil || !s.Enforce {
		return nil
	}
	if err := lock(ctx, q, org); err != nil {
		return err
	}
	l, err := s.Limits(ctx, q, org)
	if err != nil {
		return err
	}
	lim := l.Limit[Members]
	if lim == nil {
		return nil
	}
	u, err := s.Usage(ctx, q, org)
	if err != nil {
		return err
	}
	if u.Members+1 > *lim {
		return s.exceeded(ctx, q, org, l, Members, u.Members, 1)
	}
	return nil
}

// CheckTokens comprueba que una cuenta (persona o agente) pueda tener un token vigente más. El límite es por cuenta: se toma el más
// generoso entre las organizaciones que la cubren (las suyas y, en un agente, las de su responsable); sin ninguna, el del plan inicial.
func (s *Service) CheckTokens(ctx context.Context, q store.Querier, owner store.User) error {
	if s == nil || !s.Enforce {
		return nil
	}
	orgs, err := q.QuotaOrgsOfUser(ctx, owner.ID)
	if err != nil {
		return err
	}
	var best *Limits
	var bestOrg uuid.UUID
	unlimited := false
	for _, o := range orgs {
		l, err := s.Limits(ctx, q, o)
		if err != nil {
			return err
		}
		lim := l.Limit[TokensPerUser]
		if lim == nil {
			unlimited = true
			break
		}
		if best == nil || *lim > *best.Limit[TokensPerUser] {
			cp := l
			best, bestOrg = &cp, o
		}
	}
	if unlimited {
		return nil
	}
	if best == nil {
		p, err := q.GetPlan(ctx, s.DefaultPlan())
		if err != nil {
			return err
		}
		best = &Limits{Plan: p, Limit: map[Resource]*int{TokensPerUser: PlanLimit(p, TokensPerUser)}, Manual: map[Resource]bool{}}
		if best.Limit[TokensPerUser] == nil {
			return nil
		}
	}
	n, err := q.CountActiveTokensOfUser(ctx, owner.ID)
	if err != nil {
		return err
	}
	if int(n)+1 <= *best.Limit[TokensPerUser] {
		return nil
	}
	e := s.exceeded(ctx, q, bestOrg, *best, TokensPerUser, int(n), 1)
	e.Subject = "@" + owner.Handle
	return e
}

// megabyte es la unidad de los límites de almacenamiento (1024×1024 bytes); el uso se redondea hacia arriba.
const megabyte = 1 << 20

func megabytes(b int64) int { return int((b + megabyte - 1) / megabyte) }

// inOrg corre fn en una transacción con la organización fijada para la seguridad por filas; se confirma si fn no falla.
func (s *Service) inOrg(ctx context.Context, org uuid.UUID, fn func(q *store.Queries) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "SELECT set_config('jighub.org_id', $1, true)", org.String()); err != nil {
		return err
	}
	if err := fn(store.New(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Precheck es Check en su propia transacción, para fallar antes de un trabajo caro fuera de la base (escribir en jig, clonar).
// No reserva nada: la comprobación que vale es la de la transacción que da el alta.
func (s *Service) Precheck(ctx context.Context, org uuid.UUID, r Resource, n int) error {
	if s == nil || !s.Enforce {
		return nil
	}
	return s.inOrg(ctx, org, func(q *store.Queries) error { return s.Check(ctx, q, org, r, n) })
}

// AuditSince es la fecha más antigua que el plan deja consultar en la auditoría de la organización; cero si no hay tope. Los
// eventos no se borran (la auditoría es de solo escritura): el tope es de consulta y de exportación.
func (s *Service) AuditSince(ctx context.Context, org uuid.UUID, now time.Time) (time.Time, error) {
	var since time.Time
	if s == nil || !s.Enforce {
		return since, nil
	}
	err := s.inOrg(ctx, org, func(q *store.Queries) error {
		l, err := s.Limits(ctx, q, org)
		if err != nil {
			return err
		}
		if lim := l.Limit[AuditDays]; lim != nil {
			since = now.AddDate(0, 0, -*lim)
		}
		return nil
	})
	return since, err
}

// Line es una fila de la pantalla de uso: lo usado frente al límite.
type Line struct {
	Resource Resource
	Used     int
	Limit    *int // nil: ilimitado
	Manual   bool
	Over     bool // el uso ya pasa el límite (por ejemplo, tras bajar de plan); la auditoría nunca: solo acota la consulta
}

// Summary es el estado de cuotas de una organización.
type Summary struct {
	Limits
	Lines    []Line
	Enforced bool // false: instalación propia, nada se limita
}

// SummarizeOrg es Summarize en su propia transacción, con la organización fijada para la seguridad por filas del modo cloud.
func (s *Service) SummarizeOrg(ctx context.Context, org uuid.UUID) (sum Summary, err error) {
	used, err := s.StorageBefore(ctx, org)
	if err != nil {
		return Summary{}, err
	}
	err = s.inOrg(ctx, org, func(q *store.Queries) error {
		sum, err = s.SummarizeWith(ctx, q, org, used)
		return err
	})
	return sum, err
}

// StorageBefore mide el espacio antes de abrir la transacción de SummarizeWith: StorageUsed pide su propia conexión al pool, y
// pedirla con una tomada lo agota bajo carga. nil: no hay StorageUsed y se mide con la consulta de la transacción.
func (s *Service) StorageBefore(ctx context.Context, org uuid.UUID) (*int64, error) {
	if s == nil || s.StorageUsed == nil {
		return nil, nil
	}
	used, err := s.StorageUsed(ctx, org)
	return &used, err
}

// Summarize arma lo que muestran la pantalla y la API: plan, límites y uso. Las líneas de tokens usan el mayor uso entre las
// cuentas de la organización.
func (s *Service) Summarize(ctx context.Context, q store.Querier, org uuid.UUID) (Summary, error) {
	return s.SummarizeWith(ctx, q, org, nil)
}

// SummarizeWith es Summarize con el espacio ya medido (StorageBefore); quien lo llama con una transacción abierta lo usa.
func (s *Service) SummarizeWith(ctx context.Context, q store.Querier, org uuid.UUID, used *int64) (Summary, error) {
	l, err := s.Limits(ctx, q, org)
	if err != nil {
		return Summary{}, err
	}
	u, err := s.Usage(ctx, q, org)
	if err != nil {
		return Summary{}, err
	}
	sum := Summary{Limits: l, Enforced: s != nil && s.Enforce}
	for _, r := range All {
		ln := Line{Resource: r, Limit: l.Limit[r], Manual: l.Manual[r]}
		switch r {
		case StorageMB:
			if used == nil {
				b, err := s.storageUsed(ctx, q, org)
				if err != nil {
					return Summary{}, err
				}
				used = &b
			}
			ln.Used = megabytes(*used)
		case AuditDays: // días de historia que hay guardada
			at, err := q.OrgOldestAudit(ctx, org)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return Summary{}, err
			}
			if err == nil {
				ln.Used = int(time.Since(at.Time)/(24*time.Hour)) + 1
			}
		case RunsPerMonth:
			n, err := q.GetOrgMonthRuns(ctx, store.GetOrgMonthRunsParams{OrgID: org, Month: Month(time.Now())})
			if err != nil {
				return Summary{}, err
			}
			ln.Used = int(n)
		case TokensPerUser:
			n, err := q.MaxActiveTokensInOrg(ctx, org)
			if err != nil {
				return Summary{}, err
			}
			ln.Used = int(n)
		default:
			ln.Used = u.Used(r)
		}
		ln.Over = sum.Enforced && r != AuditDays && ln.Limit != nil && ln.Used > *ln.Limit
		sum.Lines = append(sum.Lines, ln)
	}
	return sum, nil
}

// storageUsed es lo que cuenta contra el límite de espacio de una organización.
func (s *Service) storageUsed(ctx context.Context, q store.Querier, org uuid.UUID) (int64, error) {
	if s.StorageUsed != nil {
		return s.StorageUsed(ctx, org)
	}
	f, err := q.SumStoredFileBytes(ctx, store.SumStoredFileBytesParams{OrgIds: []uuid.UUID{org}})
	return f.Releases + f.Proposals + f.Covers + f.Logos + f.Photos + f.Checks + f.Texts + f.TaskFiles + f.IssueImages, err
}
