package issueimport

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/obs"
	"jighub/internal/rls"
	"jighub/internal/tope"
)

// ActiveLimit es cuántas importaciones caben a la vez en el servidor.
func ActiveLimit() int { return maxActive }

// Estado de una importación.
const (
	Running     = "running"
	Done        = "done"
	RateLimited = "rate_limited"
	Failed      = "failed"
)

// Errores de Start.
var (
	ErrBusy    = errors.New("ya hay una importación en marcha en este proyecto: espera a que termine")
	ErrPerson  = errors.New("ya tienes una importación en marcha: espera a que termine")
	ErrTooMany = fmt.Errorf("hay demasiadas importaciones a la vez en este servidor (caben %d en marcha, y %d comprobándose desde una misma dirección): prueba en unos minutos", maxActive, maxCheckingPerAddress)
	errOrigin  = newErr(ErrOrigin, "elige de dónde importar: GitHub o GitLab")
)

const (
	maxActive = 6 // en marcha, esperando al origen o su turno
	// maxCheckingPerAddress: un origen lento no deja que una sola dirección ocupe todas las comprobaciones.
	maxCheckingPerAddress = 2
	maxKept               = 50
	maxErrors             = 25
	maxOmitted            = 25
	maxUnknownTypes       = 10 // nombres de tipos que aquí no existen que se dicen en el resumen
	maxNamed              = 10 // issues que se nombran en un aviso que junta varios
	runTimeout            = 3 * time.Hour
	queueTimeout          = 12 * time.Hour
	crowdedAfter          = 30 * time.Minute // con todos los puestos llenos, una más vieja que esto deja sitio
	keepFinished          = 24 * time.Hour
)

// Run es una instantánea de una importación, lista para pintar. No lleva el token.
type Run struct {
	ID            string
	ProjectID     uuid.UUID
	OrgID         uuid.UUID
	Kind          string // github | gitlab
	Name          string // GitHub | GitLab
	Repo          string // dueño/repo o grupo/subgrupo/proyecto
	Server        string // servidor de GitLab; vacío en GitHub
	IncludeClosed bool
	Authenticated bool
	By            string
	ByID          uuid.UUID
	ByAgent       bool      // quien importa es una cuenta de agente
	Turn          uuid.UUID // a quién cuenta: la persona que responde por el agente, o ByID
	Status        string
	Total         int // 0 si el origen no lo dijo
	Created       int
	Updated       int
	Unchanged     int
	Skipped       int // pull requests de GitHub, issues confidenciales de GitLab
	Comments      int
	Relations     int    // padres, sub-issues y bloqueos puestos
	Pictures      int    // imágenes del origen copiadas aquí
	Files         int    // y adjuntos que no son imágenes
	Left          []Left // lo que se intentó copiar y no entró (copiar.go)
	Failed        int
	Errors        []string
	Omitted       []string // lo que quedó fuera por un tope
	MoreOmitted   int
	Message       string // por qué paró (límite agotado, fallo)
	ResetAt       time.Time
	Requests      int
	StartedAt     time.Time
	FinishedAt    time.Time
	Queued        bool // espera puesto: hay otras en marcha
}

// Seen es cuántos issues se han mirado (sin contar los saltados).
func (r Run) Seen() int { return r.Created + r.Updated + r.Unchanged + r.Failed }

// Finished dice si ya no sigue.
func (r Run) Finished() bool { return r.Status != Running }

// Percent es el avance si se conoce el total.
func (r Run) Percent() int {
	if r.Total <= 0 {
		return 0
	}
	p := r.Seen() * 100 / r.Total
	if p > 100 {
		p = 100
	}
	return p
}

type run struct {
	check    func(context.Context) error
	cancel   context.CancelFunc
	evicted  atomic.Bool  // se cortó para dejar sitio
	checking atomic.Bool  // aún se comprueba el origen: no ocupa puesto
	moved    atomic.Int64 // cuándo avanzó por última vez (UnixNano)
	from     string       // dirección de quien la pidió
	mu       sync.Mutex
	r        Run
	done     chan struct{}
	// pending son los issues guardados a los que les falta algo por traer (completar.go).
	pending []pendingIssue
	// lostReactions y lo de los asignados de un CSV solo los toca la goroutine que importa.
	lostReactions int
	textOnly      []string // asignados del archivo que no se asignaron (unos cuantos nombres)
	textOnlyOn    int      // y en cuántos issues
	// placed son las filas de un CSV que ya están en el proyecto, por número de fila (csv_relaciones.go).
	placed map[int]csvPlaced
	// Las relaciones juntadas para anotarlas al final (relaciones.go); también solo de esa goroutine.
	links        []originLink
	seenLinks    map[originLink]bool
	linksOutside int
	linksLost    int
	dupUnknown   int // duplicados sin original conocido
	linkFails    int // seguidos
	linksOver    bool
	pics         Tally             // copiar.go
	columns      map[int]boardItem // tablero.go
	withRefs     []int             // issues de aquí con `#N` neutralizados (referencias.go)
	cut, over    mentions          // textos recortados e issues con listas de más de maxNested
}

// mentions cuenta casos y nombra los primeros.
type mentions struct {
	n     int
	first []string
}

func (m *mentions) add(name string) {
	m.n++
	if len(m.first) < maxNamed {
		m.first = append(m.first, name)
	}
}

func (m mentions) String() string {
	s := strings.Join(m.first, ", ")
	if m.n > len(m.first) {
		s += fmt.Sprintf(" y %d más", m.n-len(m.first))
	}
	return s
}

func (x *run) snap() Run {
	x.mu.Lock()
	defer x.mu.Unlock()
	out := x.r
	out.Errors = append([]string(nil), x.r.Errors...)
	out.Omitted = append([]string(nil), x.r.Omitted...)
	out.Left = append([]Left(nil), x.r.Left...)
	return out
}

// omit anota algo que quedó fuera.
func (x *run) omit(what string) {
	x.update(func(r *Run) {
		if len(r.Omitted) < maxOmitted {
			r.Omitted = append(r.Omitted, what)
		} else {
			r.MoreOmitted++
		}
	})
}

func (x *run) update(f func(r *Run)) {
	x.mu.Lock()
	f(&x.r)
	x.mu.Unlock()
}

// Manager lanza y recuerda las importaciones. Corren en una goroutine con su estado en memoria, no en River: la cola de
// River guarda los argumentos de cada trabajo en la base de datos y el token del origen no puede ir ahí. Lo importado sí
// queda en la base, así que si el servidor se reinicia a medias basta con volver a importar: no se duplica nada.
type Manager struct {
	svc *issues.Service
	// GitHubBase es la API de GitHub (vacío: la pública). Las pruebas la apuntan a un httptest. La de GitLab sale del
	// servidor que escribe quien importa.
	GitHubBase string
	// GiteaBase es la API de Gitea o Forgejo (vacío: la del servidor que escribe quien importa). Solo para pruebas.
	GiteaBase string
	// Hop es el transporte de las descargas fuera de la API (imágenes); nil: solo direcciones públicas. Solo para pruebas.
	Hop http.RoundTripper
	// Pictures guarda las imágenes de lo importado (imagenes.go); nil: siguen apuntando al origen.
	Pictures PictureStore
	// AllowPrivate deja que el servidor de GitLab o Gitea que escribe quien importa esté en la red interna (JIGHUB_IMPORT_ALLOW_PRIVATE).
	AllowPrivate bool
	// OnFinish se llama al terminar con el resumen (la web escribe ahí la auditoría).
	OnFinish func(Run)
	// Now es el reloj (las pruebas lo cambian).
	Now func() time.Time

	mu   sync.Mutex
	runs map[string]*run
	// uploads son los archivos CSV a la espera de que se elijan sus columnas (csv.go).
	uploads map[string]*CSVFile
}

// NewManager crea el gestor.
func NewManager(svc *issues.Service) *Manager {
	return &Manager{svc: svc, Now: time.Now, runs: map[string]*run{}}
}

// StartInput es lo que pide el formulario. Token solo se usa para esta importación: no se guarda.
type StartInput struct {
	// Check vuelve a mirar, mientras corre, que quien importa siga pudiendo.
	Check         func(context.Context) error
	Kind          string // github | gitlab | gitea
	Repo          string
	Server        string // GitLab (vacío es gitlab.com) y Gitea/Forgejo (puede llevar subruta)
	Token         string
	IncludeClosed bool
	By            string
	ByID          uuid.UUID
	From          string // dirección de quien pide (tope.OriginKey); limita las comprobaciones a la vez
	ByAgent       bool
	// Turn es a quién cuenta el «una a la vez» y el turno; vacío es ByID.
	Turn uuid.UUID
	// Source es un origen ya preparado (un archivo CSV); con él no se miran Kind, Repo, Server ni Token.
	Source Provider
}

// provider crea el origen de una importación y valida lo que escribió el usuario.
func (m *Manager) provider(in StartInput) (Provider, error) {
	if in.Source != nil {
		return in.Source, nil
	}
	switch in.Kind {
	case KindGitHub:
		repo, err := ParseRepo(in.Repo)
		if err != nil {
			return nil, err
		}
		g := NewGitHub(in.Token, repo)
		if m.GitHubBase != "" {
			g.Base = m.GitHubBase
		}
		g.Now = m.Now
		return g, nil
	case KindGitLab:
		p, err := ParseGitLab(in.Server, in.Repo)
		if err != nil {
			return nil, err
		}
		g := NewGitLab(in.Token, p)
		if !m.AllowPrivate {
			g.BlockPrivate()
		}
		g.Now = m.Now
		return g, nil
	case KindGitea:
		p, err := ParseGitea(in.Server, in.Repo)
		if err != nil {
			return nil, err
		}
		g := NewGitea(in.Token, p)
		if m.GiteaBase != "" {
			g.Base = m.GiteaBase
		} else if !m.AllowPrivate { // no hay servicio público por omisión: la dirección siempre la escribe quien importa
			g.BlockPrivate()
		}
		g.Now = m.Now
		return g, nil
	}
	return nil, errOrigin
}

// Start comprueba el repositorio y lanza la importación en segundo plano. Devuelve la instantánea inicial.
func (m *Manager) Start(ctx context.Context, p conv.Project, in StartInput) (Run, error) {
	prov, err := m.provider(in)
	if err != nil {
		return Run{}, err
	}
	if in.Turn == uuid.Nil {
		in.Turn = in.ByID
	}
	o := prov.Origin()
	x := &run{done: make(chan struct{}), check: in.Check, from: in.From, r: Run{
		ID: uuid.NewString(), ProjectID: p.ID, OrgID: p.OrgID, Kind: o.Kind, Name: o.Name, Repo: o.Repo, Server: o.Server,
		IncludeClosed: in.IncludeClosed, Authenticated: prov.Authenticated(), By: in.By, ByID: in.ByID, ByAgent: in.ByAgent, Turn: in.Turn, Status: Running, StartedAt: m.Now(),
	}}
	// Se puede cancelar desde que se publica, también mientras se comprueba el origen.
	base, cancel := context.WithCancel(rls.WithOrg(context.Background(), p.OrgID))
	x.cancel = cancel
	started := false
	defer func() {
		if !started {
			cancel()
		}
	}()
	// Se anota antes de hablar con el origen: comprobarlo también ocupa a la persona y un puesto.
	m.mu.Lock()
	if cur := m.activeLocked(p.ID); cur != nil {
		m.mu.Unlock()
		return cur.snap(), ErrBusy
	}
	checking, fromHere := 0, 0
	for _, other := range m.runs {
		if s := other.snap(); s.Status == Running {
			if other.checking.Load() {
				checking++
				if in.From != "" && other.from == in.From {
					fromHere++
				}
			}
			if in.Turn != uuid.Nil && s.Turn == in.Turn {
				m.mu.Unlock()
				return Run{}, ErrPerson
			}
		}
	}
	// Con los puestos llenos solo se sigue si hay alguna que se pueda cortar; no se corta nada hasta saber que el origen contesta.
	if checking >= maxActive || fromHere >= maxCheckingPerAddress || (m.activeCountLocked() >= maxActive && m.stalestLocked() == nil) {
		m.mu.Unlock()
		return Run{}, ErrTooMany
	}
	x.checking.Store(true)
	x.moved.Store(x.r.StartedAt.UnixNano())
	m.runs[x.r.ID] = x
	m.pruneLocked()
	m.mu.Unlock()
	defer func() {
		if !started {
			m.mu.Lock()
			delete(m.runs, x.r.ID)
			m.mu.Unlock()
		}
	}()
	if err := prov.Check(context.WithValue(ctx, smallKey{}, true)); err != nil {
		return Run{}, shortError{err}
	}
	m.mu.Lock()
	// Si se canceló mientras se comprobaba, ya no necesita puesto: no corta a nadie.
	if base.Err() == nil && m.activeCountLocked() >= maxActive {
		old := m.stalestLocked()
		if old == nil {
			m.mu.Unlock()
			return Run{}, ErrTooMany
		}
		old.evicted.Store(true)
		old.cancel()
	}
	x.checking.Store(false)
	m.mu.Unlock()
	started = true
	go m.execute(base, x, prov, p)
	return x.snap(), nil
}

// activeCountLocked cuenta las que ocupan puesto: ni las que aún se comprueban ni las ya cortadas. Con m.mu tomado.
func (m *Manager) activeCountLocked() (n int) {
	for _, x := range m.runs {
		if x.snap().Status == Running && !x.checking.Load() && !x.evicted.Load() {
			n++
		}
	}
	return n
}

// stalestLocked es la que se puede cortar para dejar sitio: de las que pasan de crowdedAfter, la que lleva más sin avanzar. Con
// m.mu tomado.
func (m *Manager) stalestLocked() (stalest *run) {
	for _, x := range m.runs {
		s := x.snap()
		if s.Status != Running || x.checking.Load() || x.evicted.Load() || m.Now().Sub(s.StartedAt) <= crowdedAfter {
			continue
		}
		if stalest == nil || x.moved.Load() < stalest.moved.Load() {
			stalest = x
		}
	}
	return stalest
}

// Cancel para una importación en marcha o en cola; lo ya importado se queda. false si no existe o ya terminó.
func (m *Manager) Cancel(id string) bool {
	m.mu.Lock() // hasta cancelar: así Start no corta a otra por una que se está cancelando
	defer m.mu.Unlock()
	x := m.runs[id]
	if x == nil || x.snap().Status != Running {
		return false
	}
	x.cancel()
	return true
}

// Busy dice si esa persona, o un agente suyo, tiene una importación de issues en marcha.
func (m *Manager) Busy(id uuid.UUID) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, x := range m.runs {
		if s := x.snap(); s.Status == Running && (s.ByID == id || s.Turn == id) {
			return true
		}
	}
	return false
}

func (m *Manager) activeLocked(projectID uuid.UUID) *run {
	for _, x := range m.runs {
		if s := x.snap(); s.ProjectID == projectID && s.Status == Running {
			return x
		}
	}
	return nil
}

func (m *Manager) pruneLocked() {
	if len(m.runs) <= maxKept {
		return
	}
	var fin []Run
	for _, x := range m.runs {
		if s := x.snap(); s.Finished() {
			fin = append(fin, s)
		}
	}
	sort.Slice(fin, func(i, j int) bool { return fin[i].FinishedAt.Before(fin[j].FinishedAt) })
	for _, s := range fin {
		if len(m.runs) <= maxKept && m.Now().Sub(s.FinishedAt) < keepFinished {
			break
		}
		delete(m.runs, s.ID)
	}
}

// Get devuelve una importación por su id.
func (m *Manager) Get(id string) (Run, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if x, ok := m.runs[id]; ok {
		return x.snap(), true
	}
	return Run{}, false
}

// Latest devuelve la importación más reciente de un proyecto (en marcha o terminada).
func (m *Manager) Latest(projectID uuid.UUID) (Run, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var best Run
	found := false
	for _, x := range m.runs {
		s := x.snap()
		if s.ProjectID == projectID && (!found || s.StartedAt.After(best.StartedAt)) {
			best, found = s, true
		}
	}
	return best, found
}

// Wait espera a que termine una importación (para las pruebas).
func (m *Manager) Wait(id string, d time.Duration) bool {
	m.mu.Lock()
	x, ok := m.runs[id]
	m.mu.Unlock()
	if !ok {
		return false
	}
	select {
	case <-x.done:
		return true
	case <-time.After(d):
		return false
	}
}

func (m *Manager) execute(base context.Context, x *run, prov Provider, p conv.Project) {
	defer x.cancel()
	s := x.snap()
	began := false
	err := func() (err error) {
		defer obs.Rescue("issueimport", &err)
		x.update(func(r *Run) { r.Queued = true })
		leased, release, err := Reserve(base, s.Turn, queueTimeout)
		x.update(func(r *Run) { r.Queued = false })
		if err != nil {
			return err
		}
		began = true
		defer release()
		ctx, cancel := context.WithTimeout(leased, runTimeout) // el plazo cuenta desde que empieza
		defer cancel()
		return m.importAll(ctx, x, prov, p, s.IncludeClosed, s.By, x.check)
	}()
	// El resumen final se calcula aparte y se publica después de OnFinish: quien vea «terminada» ya tiene la auditoría escrita.
	final := x.snap()
	final.FinishedAt = m.Now()
	final.Requests = prov.Requests()
	var rl *RateLimitError
	switch {
	case err == nil:
		final.Status = Done
		// El total del origen era una estimación (cuenta lo que no se importa, o issues que llegaron mientras tanto): al terminar vale lo visto.
		if final.Total > 0 {
			final.Total = final.Seen()
		}
	case x.evicted.Load() && base.Err() != nil:
		final.Status, final.Message = Failed, "Se cortó porque había otras esperando. Lo importado hasta aquí ya está en el proyecto: vuelve a importar y sigue."
	case base.Err() != nil:
		final.Status, final.Message = Failed, "Importación cancelada. Lo importado hasta aquí se queda en el proyecto."
	case !began:
		final.Status, final.Message = Failed, "No llegó a empezar: el servidor estaba ocupado. No se importó nada; vuelve a importar más tarde."
	case errors.As(err, &rl):
		final.Status, final.Message, final.ResetAt = RateLimited, rl.Error(), rl.Reset
	case errors.As(err, new(*tope.MemoryError)):
		final.Status, final.Message = Failed, "El servidor está ocupado con otros trabajos grandes. Vuelve a importar en unos minutos."
	case errors.Is(err, context.DeadlineExceeded):
		final.Status, final.Message = Failed, "La importación pasó de su plazo. Lo importado hasta aquí ya está en el proyecto: vuelve a importar y sigue."
	case errors.Is(err, ErrLimit):
		final.Status, final.Message = Failed, "Se llegó a un tope: "+err.Error()+". Lo importado hasta aquí ya está en el proyecto; lo demás quedó fuera."
	case errors.Is(err, authz.ErrRevoked):
		final.Status, final.Message = Failed, err.Error()+" Lo importado hasta aquí se queda en el proyecto."
	default:
		final.Status, final.Message = Failed, oneLine(Reason(err))
	}
	if m.OnFinish != nil {
		m.OnFinish(final)
	}
	x.update(func(r *Run) { *r = final })
	close(x.done)
}

// Prepare le pone a un cliente del origen lo que comparten los de este gestor (Hop). Las migraciones lo usan también con los
// clientes de las piezas que no son los issues.
func (m *Manager) Prepare(client any) {
	if h, ok := client.(interface{ useHop(http.RoundTripper) }); ok && m.Hop != nil {
		h.useHop(m.Hop)
	}
}

// importAll trae los issues. check, si no es nil, se mira al empezar, cada recheckEvery issues y antes de escribir si ya pasó
// recheckAfter: si falla, se para.
func (m *Manager) importAll(ctx context.Context, x *run, prov Provider, p conv.Project, includeClosed bool, by string, check func(context.Context) error) error {
	seen := 0
	m.Prepare(prov)
	total := prov.Count(ctx, includeClosed)
	x.update(func(r *Run) { r.Total = total })
	o := prov.Origin()
	max := prov.Limits()
	labels, milestones := map[string]bool{}, map[string]bool{}
	labelsFull, milestonesFull := false, false
	skipped := prov.Oversized()
	untyped, unknownTypes := 0, []string(nil)
	defer func() {
		if x.lostReactions > 0 {
			x.omit(fmt.Sprintf("las reacciones de %d issues de %s, que no se pudieron leer: entraron solo con las que da la lista", x.lostReactions, o.Name))
		}
		if x.textOnlyOn > 0 {
			// Como el tipo: va aunque la lista esté llena.
			msg := fmt.Sprintf("los asignados de %d issues, que quedaron solo como texto porque no son un miembro que pueda leer el proyecto: «%s»", x.textOnlyOn, strings.Join(x.textOnly, "», «"))
			x.update(func(r *Run) { r.Omitted = append(r.Omitted, msg) })
		}
		if untyped > 0 {
			msg := fmt.Sprintf("el tipo de %d issues, que entraron sin tipo porque aquí no hay uno con ese nombre: «%s»", untyped, strings.Join(unknownTypes, "», «"))
			// Va aunque la lista esté llena: es lo único que dice que se perdió el tipo.
			x.update(func(r *Run) { r.Omitted = append(r.Omitted, msg) })
		}
		// Como el tipo: van aunque la lista esté llena, porque nada más dice que eso no entró entero.
		if x.cut.n > 0 {
			msg := fmt.Sprintf("el final de los textos de %s que no cabían en %d KiB con su nota de procedencia, que entraron recortados: %s", o.Name, conv.MaxBody>>10, x.cut)
			x.update(func(r *Run) { r.Omitted = append(r.Omitted, msg) })
		}
		if x.over.n > 0 {
			msg := fmt.Sprintf("las etiquetas, asignados o adjuntos de %s a partir del número %d en: %s", o.Name, maxNested, x.over)
			x.update(func(r *Run) { r.Omitted = append(r.Omitted, msg) })
		}
		x.linkOmissions()
		x.pictureOmissions()
		if n := prov.Oversized() - skipped; n > 0 {
			x.omit(fmt.Sprintf("elementos de %s de más de %d MiB, que se saltaron: %d", o.Name, max.ElementBytes>>20, n))
		}
	}()
	var checked time.Time
	var lost error // check falló: no es el fallo de un issue, para todo
	still := func(due bool) error {
		if check == nil || (!due && m.Now().Sub(checked) < recheckAfter) {
			return nil
		}
		if err := check(ctx); err != nil {
			lost = err
			return err
		}
		checked = m.Now()
		return nil
	}
	x.readBoard(ctx, prov)
	err := prov.Issues(ctx, includeClosed, func(i Issue) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		x.moved.Store(m.Now().UnixNano())
		if authz.DiskFull() {
			return authz.ErrDiskFull
		}
		if err := still(seen%recheckEvery == 0); err != nil {
			return err
		}
		seen++
		if i.csv != nil && i.csv.bad != "" { // la fila no se puede importar: se dice cuál y por qué
			x.failed(o, i.Number, i.csv.bad)
			return nil
		}
		if i.Skipped {
			x.update(func(r *Run) { r.Skipped++ })
			return nil
		}
		// Lo que no cambió no cuenta: volver a importar sigue a partir de donde se llegó.
		if s := x.snap(); s.Created+s.Updated+s.Failed >= max.Issues {
			return limitf("una importación trae como mucho %d issues (vuelve a importar para seguir)", max.Issues)
		} else if s.Comments >= max.AllComments {
			return limitf("una importación trae como mucho %d comentarios (vuelve a importar para seguir)", max.AllComments)
		}
		i.Title, i.Body, i.Author, i.ClosedBy, i.URL = Clip(i.Title, 1000), Clip(i.Body, conv.MaxBody), Clip(i.Author, maxName), Clip(i.ClosedBy, maxName), Clip(i.URL, maxURL)
		for n := range i.Assignees {
			i.Assignees[n] = Clip(i.Assignees[n], maxName)
		}
		kept := i.Labels[:0]
		for _, l := range i.Labels {
			l.Name, l.Color, l.Description = Clip(l.Name, 200), Clip(l.Color, 10), Clip(l.Description, 1000)
			key := strings.ToLower(issues.CleanLabelName(l.Name))
			if !labels[key] && len(labels) >= max.Labels {
				if !labelsFull {
					labelsFull = true
					x.omit(fmt.Sprintf("las etiquetas a partir de la número %d", max.Labels+1))
				}
				continue
			}
			labels[key] = true
			kept = append(kept, l)
		}
		i.Labels = kept
		if ms := i.Milestone; ms != nil {
			ms.Title, ms.Description = Clip(ms.Title, 500), Clip(ms.Description, conv.MaxBody)
			if !milestones[ms.Title] && len(milestones) >= max.Milestones {
				if !milestonesFull {
					milestonesFull = true
					x.omit(fmt.Sprintf("los hitos a partir del número %d", max.Milestones+1))
				}
				i.Milestone = nil
			} else {
				milestones[ms.Title] = true
			}
		}
		res, unchanged, ncomments, err := m.importOne(ctx, x, prov, p, i, by, still)
		if err != nil {
			var rl *RateLimitError
			if lost != nil || errors.As(err, &rl) || errors.Is(err, ErrAuth) || errors.Is(err, ErrBudget) || ctx.Err() != nil {
				return err
			}
			x.failed(o, i.Number, oneLine(Reason(err)))
			return nil
		}
		if t := res.UnknownType; t != "" {
			untyped++
			if len(unknownTypes) < maxUnknownTypes && !slices.ContainsFunc(unknownTypes, func(x string) bool { return strings.EqualFold(x, t) }) {
				unknownTypes = append(unknownTypes, t)
			}
		}
		x.update(func(r *Run) {
			switch {
			case unchanged:
				r.Unchanged++
			case res.Created:
				r.Created++
			default:
				r.Updated++
			}
			r.Comments += ncomments
			r.Requests = prov.Requests()
		})
		return nil
	})
	// Con el cupo o un tope agotados se anota lo que ya está; cancelada o sin permiso no se escribe nada más.
	var rl *RateLimitError
	if lost == nil && ctx.Err() == nil && (err == nil || errors.As(err, &rl) || errors.Is(err, ErrLimit)) {
		if lerr := m.applyLinks(ctx, x, p, by, still); lerr != nil && err == nil {
			err = lerr
		}
		m.restoreRefs(ctx, x, p, prov.Origin())
		if serr := m.settle(ctx, x, p, err == nil); serr != nil && err == nil {
			err = serr
		}
	}
	return err
}

// failed cuenta un issue que no entró. De un archivo CSV se listan todas las filas; de los demás orígenes, las primeras.
func (x *run) failed(o Origin, number int, why string) {
	what, keep := fmt.Sprintf("#%d de %s: %s", number, o.Name, why), maxErrors
	if o.Kind == KindCSV {
		what, keep = fmt.Sprintf("Fila %d: %s", number, why), CSVMaxRows
	}
	x.update(func(r *Run) {
		r.Failed++
		if len(r.Errors) < keep {
			r.Errors = append(r.Errors, what)
		}
	})
}

// rowAssignees dice a quién se asigna una fila: lo emparejado a mano o, sin emparejar, el nombre que sea entero el handle
// de un miembro que puede leer el proyecto. text son los del archivo que se quedan sin asignar.
func (m *Manager) rowAssignees(ctx context.Context, p conv.Project, r *csvRow) (matched, text []string, err error) {
	for _, name := range r.assignees {
		handles := []string{name}
		if v, chosen := r.people[name]; chosen {
			handles = SplitHandles(v)
		}
		found := false
		for _, h := range handles {
			handle, ok, err := m.svc.MemberHandle(ctx, p, h)
			if err != nil {
				return nil, nil, err
			}
			if ok {
				found = true
				if !slices.Contains(matched, handle) {
					matched = append(matched, handle)
				}
			}
		}
		if !found {
			text = append(text, name)
		}
	}
	return matched, text, nil
}

// importRow guarda una fila de un archivo CSV. La que ya se importó no se vuelve a tocar.
func (m *Manager) importRow(ctx context.Context, x *run, p conv.Project, o Origin, i Issue, by string, still func(bool) error) (res issues.ImportResult, unchanged bool, comments int, err error) {
	st, err := m.svc.ImportStateOf(ctx, p, i.csv.source, 1)
	if err != nil {
		return res, false, 0, err
	}
	if st.Known {
		if !st.Moved && len(i.csv.links) > 0 {
			if err := still(false); err != nil {
				return res, false, 0, err
			}
			m.relate(ctx, x, p, i.csv, csvPlaced{number: st.Number}, by)
		}
		return issues.ImportResult{Number: st.Number}, true, 0, nil
	}
	in, err := csvInput(ctx, o.Repo, i, by)
	if err != nil {
		return res, false, 0, err
	}
	matched, text, err := m.rowAssignees(ctx, p, i.csv)
	if err != nil {
		return res, false, 0, err
	}
	in.Assignees = matched
	if err := still(false); err != nil {
		return res, false, 0, err
	}
	res, err = m.svc.Import(ctx, p, in)
	if err != nil {
		return res, false, 0, err
	}
	if len(text) > 0 {
		x.textOnlyOn++
		for _, name := range text {
			if len(x.textOnly) < maxUnknownTypes && !slices.Contains(x.textOnly, name) {
				x.textOnly = append(x.textOnly, name)
			}
		}
	}
	for _, why := range i.csv.notes {
		x.omit(fmt.Sprintf("Fila %d, %s", i.Number, why))
	}
	if n := i.csv.moreNotes; n > 0 {
		x.omit(fmt.Sprintf("Fila %d: %d avisos más", i.Number, n))
	}
	m.relate(ctx, x, p, i.csv, csvPlaced{number: res.Number, created: res.Created}, by)
	return res, false, res.NewComments, nil
}

// importOne guarda un issue. unchanged es true si no había nada nuevo en el origen.
func (m *Manager) importOne(ctx context.Context, x *run, prov Provider, p conv.Project, i Issue, by string, still func(bool) error) (res issues.ImportResult, unchanged bool, comments int, err error) {
	o := prov.Origin()
	if i.csv != nil {
		return m.importRow(ctx, x, p, o, i, by, still)
	}
	st, err := m.svc.ImportStateOf(ctx, p, o.Source, i.Number)
	if err != nil {
		return res, false, 0, err
	}
	stale := st.Known && !i.UpdatedAt.After(st.SourceUpdated) // en el origen no cambió
	// GitLab no da las notas sin token: lo importado así se quedó sin ellas y se recogen al volver con uno.
	owed := st.Known && st.Comments == 0 && i.Comments > 0 && o.Kind == KindGitLab && prov.Authenticated()
	if st.Known && (st.Moved || (stale && !owed)) {
		res = issues.ImportResult{Number: st.Number}
		if !st.Moved { // lo que la vez anterior no se pudo completar se vuelve a intentar
			if st.Pending {
				err = m.finishIssue(ctx, x, prov, p, i, st.Number, still)
			} else {
				m.bringPictures(ctx, x, prov, p, st.Number, i.Number)
			}
		}
		return res, err == nil, 0, err
	}
	var cs []Comment
	// La cuenta sola no basta: con uno borrado y otro nuevo es la misma. Lo ya guardado se reconoce por su id.
	if i.Comments > 0 {
		skipped := prov.Oversized()
		cs, err = prov.Comments(ctx, i)
		if n := prov.Oversized() - skipped; n > 0 {
			x.omit(fmt.Sprintf("#%d de %s: comentarios demasiado grandes, que se saltaron: %d", i.Number, o.Name, n))
		}
		switch {
		case errors.Is(err, ErrBudget): // no se guarda a medias: la próxima vez se pide entero
			return res, false, 0, err
		case errors.Is(err, ErrLimit): // se guarda el issue con los que cupieron
			x.omit(fmt.Sprintf("#%d de %s: %s", i.Number, o.Name, err.Error()))
		case err != nil:
			return res, false, 0, err
		}
	}
	if stale && len(cs) == 0 { // sin nada que recoger no se vuelven a poner etiquetas ni asignados
		res = issues.ImportResult{Number: st.Number}
		if st.Pending {
			err = m.finishIssue(ctx, x, prov, p, i, st.Number, still)
		}
		return res, err == nil, 0, err
	}
	if err := still(false); err != nil { // pedir el hilo puede haber llevado mucho
		return res, false, 0, err
	}
	if r, ok := prov.(issueReactor); ok && !st.Known {
		got, err := r.IssueReactions(ctx, i)
		var rl *RateLimitError
		switch {
		case errors.As(err, &rl), errors.Is(err, ErrBudget), ctx.Err() != nil: // los mismos frenos que el resto
			return res, false, 0, err
		case err != nil: // son un adorno: el issue entra igual
			x.lostReactions++
		}
		i.Reactions = got
	}
	links, err := x.readLinks(ctx, prov, i)
	if err != nil {
		return res, false, 0, err
	}
	matched, unmatched, err := m.svc.MatchAssignees(ctx, p, i.Assignees)
	if err != nil {
		return res, false, 0, err
	}
	board := x.columns[i.Number]
	if board.Fields != "" {
		i.Body = strings.TrimSpace(i.Body + "\n\nEn GitHub Projects: " + board.Fields + ".")
	}
	in, cuts, err := ToInput(o, i, cs, matched, unmatched, by)
	if err != nil {
		return res, false, 0, err
	}
	if board.Column != "" { // el tablero manda sobre las etiquetas
		in.Column = board.Column
	}
	if in.Due == "" {
		in.Due = board.Due
	}
	if in.Estimate == nil {
		in.Estimate = board.Estimate
	}
	escaped := strings.Contains(in.Body, `\#`) || slices.ContainsFunc(in.Comments, func(c issues.ImportComment) bool { return strings.Contains(c.Body, `\#`) })
	in.Pending = escaped || links.lost || links.retry || len(links.list) > 0
	res, err = m.svc.Import(ctx, p, in)
	if err != nil {
		return res, false, 0, err
	}
	x.keepLinks(links)
	if cuts.Body {
		x.cut.add(fmt.Sprintf("#%d (descripción)", i.Number))
	}
	if cuts.Comments > 0 {
		x.cut.add(fmt.Sprintf("#%d (comentarios: %d)", i.Number, cuts.Comments))
	}
	if i.over || slices.ContainsFunc(cs, func(c Comment) bool { return c.over }) {
		x.over.add(fmt.Sprintf("#%d", i.Number))
	}
	if res.Created || res.NewComments > 0 || st.Pending {
		m.bringPictures(ctx, x, prov, p, res.Number, i.Number)
		if escaped {
			x.withRefs = append(x.withRefs, res.Number)
		}
	}
	if (in.Pending || st.Pending) && !links.lost && !links.retry {
		x.pending = append(x.pending, pendingIssue{source: in.Source, number: in.SourceNumber, others: escaped || len(links.list) > 0})
	}
	return res, false, res.NewComments, nil
}

func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200]) + "…"
	}
	return s
}
