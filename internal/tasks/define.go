package tasks

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/textos"
)

// Topes de una definición (docs/diseno/TAREAS-EN-RUNNERS.md).
const (
	MaxTasks       = 30
	MaxSecrets     = 50
	MaxParams      = 10
	MaxParamBytes  = 1024
	DefaultTimeout = 900      // segundos
	MaxTimeout     = 6 * 3600 // segundos
	maxEnvBytes    = 4 << 10  // lo que jig admite en el `env` de un trabajo, entre todos los parámetros
)

// Disparadores de `on`.
const (
	EventLand    = "land"
	EventGreen   = "green"
	EventRelease = "release"
)

// ErrNoSupport: el jig de esta instalación no conoce `task_list`.
var ErrNoSupport = idioma.NuevoError(textos.EntregaBSinTareas)

var (
	taskName  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
	paramName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,63}$`)
	// El mismo nombre que admite un entorno (internal/deployments).
	environmentName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$`)
	weekdays        = []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"} // en el orden de time.Weekday
)

// ValidName dice si name puede ser el nombre de una tarea.
func ValidName(name string) bool { return taskName.MatchString(name) }

// Param es un parámetro de una tarea: llega a la orden como PARAM_<NOMBRE>, nunca escrito dentro de ella.
type Param struct {
	Name    string   `json:"name"`
	Default string   `json:"default"`
	Options []string `json:"options,omitempty"`
}

// EnvName es la variable de entorno en que llega.
func (p Param) EnvName() string { return "PARAM_" + strings.ToUpper(p.Name) }

// Definition es una tabla `[tasks.<nombre>]` de `jig.toml` tal como la entiende jighub. Con Problem no vacío la definición no
// se puede lanzar ni aceptar y la pantalla dice por qué.
type Definition struct {
	Name     string
	Run      string
	RunsOn   []string
	TimeoutS int
	Files    []string
	Secrets  []string
	On       []string // EventLand, EventGreen, EventRelease
	At       string   // "HH:MM" en UTC, o vacío
	Days     []string // "mon" … "sun"; vacío: todos
	Params   []Param  // ordenados por nombre
	Paths    []string // lo que se vigila para la aprobación; vacío: todo el árbol
	// Environment es el entorno en el que la tarea despliega (`environment`); vacío: no declara ninguno.
	Environment string
	// Concurrency es el grupo declarado (`concurrency`); vacío: el del entorno, si despliega (Group).
	Concurrency string
	// ReplaceWaiting: al pedirse una, sustituye a las que esperaban turno en su grupo (`replace_waiting`).
	ReplaceWaiting bool
	// Needs son las tareas que tienen que haber salido bien en el mismo @N antes de que esta salga (`needs`).
	Needs   []string
	Problem string
	problem textos.EntregaAFrase // Problem en los dos idiomas
}

// Group es el grupo de concurrencia: en él solo una ejecución tiene el turno. El declarado o, si no, el nombre del entorno en el
// que despliega. Vacío: ninguno.
func (d Definition) Group() string {
	if d.Concurrency != "" {
		return d.Concurrency
	}
	return d.Environment
}

// deployWords: «deploy», «despliegue», «despliega», «desplegar»… (y con eso, `avisar-despliegue.sh`).
var deployWords = regexp.MustCompile(`(?i)deploy|desplieg|despleg`)

// DeployWarning avisa, sin frenar nada, de una tarea que parece desplegar y no declara `environment`, así que no la para
// ninguna regla de entornos. La heurística solo mira si su nombre o su orden hablan de desplegar: puede sobrar (una prueba
// de un guion de despliegue) o faltar (un despliegue con otro nombre). Vacío: nada que avisar.
func (d Definition) DeployWarning() string {
	if d.Environment != "" || !deployWords.MatchString(d.Name) && !deployWords.MatchString(d.Run) {
		return ""
	}
	return textos.EntregaBPareceDespliega.En(idioma.ES) // la API lo da en español; la web usa DeployWarningIn
}

// DeployWarningIn es DeployWarning en el idioma de ctx.
func (d Definition) DeployWarningIn(ctx context.Context) string {
	if d.DeployWarning() == "" {
		return ""
	}
	return textos.EntregaBPareceDespliega.T(ctx)
}

// ProblemIn es Problem en el idioma de ctx.
func (d Definition) ProblemIn(ctx context.Context) string {
	if d.Problem == "" || d.problem == nil {
		return d.Problem
	}
	return d.problem(ctx)
}

// fault deja f como el problema de la definición; Problem va en español.
func (d *Definition) fault(f textos.EntregaAFrase) { d.Problem, d.problem = f.ES(), f }

// errEntregaB es un error con la frase en los dos idiomas; Error() va en español.
func errEntregaB(f textos.EntregaAFrase) error { return textos.EntregaAConFrase(errors.New(f.ES()), f) }

// Runnable devuelve nil si la definición se puede lanzar.
func (d Definition) Runnable() error {
	if d.Problem != "" {
		if d.problem != nil {
			return textos.EntregaAConFrase(errors.New(d.Problem), d.problem)
		}
		return errors.New(d.Problem)
	}
	return nil
}

// HasSecrets dice si la tarea nombra secretos: entonces solo la lanza y la acepta quien administra.
func (d Definition) HasSecrets() bool { return len(d.Secrets) > 0 }

// Fingerprint es la huella de lo que un administrador acepta: orden, secretos, disparadores, máquinas, parámetros y rutas. El orden
// en que se escriben las listas no cuenta.
func (d Definition) Fingerprint() string {
	sorted := func(l []string) []string {
		out := slices.Clone(l)
		slices.Sort(out)
		if out == nil {
			out = []string{}
		}
		return out
	}
	params := make([]Param, len(d.Params))
	for i, p := range d.Params {
		params[i] = Param{Name: p.Name, Default: p.Default, Options: sorted(p.Options)}
	}
	b, err := json.Marshal(struct {
		Run     string   `json:"run"`
		RunsOn  []string `json:"runs_on"`
		Secrets []string `json:"secrets"`
		On      []string `json:"on"`
		At      string   `json:"at"`
		Days    []string `json:"days"`
		Params  []Param  `json:"params"`
		Paths   []string `json:"paths,omitempty"`
		Env     string   `json:"environment,omitempty"`
		Group   string   `json:"concurrency,omitempty"`
		Replace bool     `json:"replace_waiting,omitempty"`
		Needs   []string `json:"needs,omitempty"`
	}{d.Run, sorted(d.RunsOn), sorted(d.Secrets), sorted(d.On), d.At, sorted(d.Days), params, slices.Sorted(slices.Values(d.Paths)), d.Environment,
		d.Concurrency, d.ReplaceWaiting, slices.Sorted(slices.Values(d.Needs))})
	if err != nil { // solo hay textos: no puede pasar
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// Automatic dice si la tarea declara que corre sola, por un suceso o por horario.
func (d Definition) Automatic() bool { return len(d.On) > 0 || d.At != "" }

// Triggered dice si la tarea se lanza sola con ese suceso.
func (d Definition) Triggered(event string) bool {
	return d.Problem == "" && slices.Contains(d.On, event)
}

// Due da la hora prevista de hoy según `at` y `days` si ya llegó.
func (d Definition) Due(now time.Time) (time.Time, bool) {
	if d.Problem != "" || d.At == "" {
		return time.Time{}, false
	}
	at, err := time.Parse("15:04", d.At)
	if err != nil {
		return time.Time{}, false
	}
	now = now.UTC()
	slot := time.Date(now.Year(), now.Month(), now.Day(), at.Hour(), at.Minute(), 0, 0, time.UTC)
	if slot.After(now) || (len(d.Days) > 0 && !slices.Contains(d.Days, weekdays[slot.Weekday()])) {
		return time.Time{}, false
	}
	return slot, true
}

// Env son las variables PARAM_* de una ejecución. given son los valores pedidos por nombre de parámetro; lo que falte toma su
// valor por omisión.
func (d Definition) Env(given map[string]string) (map[string]string, error) {
	for name := range given {
		if !slices.ContainsFunc(d.Params, func(p Param) bool { return p.Name == name }) {
			return nil, errEntregaB(func(ctx context.Context) string { return textos.EntregaBSinParametro.T(ctx, name) })
		}
	}
	env, total := map[string]string{}, 0
	for _, p := range d.Params {
		v, ok := given[p.Name]
		if !ok {
			v = p.Default
		}
		if len(p.Options) > 0 && !slices.Contains(p.Options, v) {
			return nil, errEntregaB(func(ctx context.Context) string { return textos.EntregaBNoEsOpcion.T(ctx, v, p.Name) })
		}
		if len(v) > MaxParamBytes || !utf8.ValidString(v) || strings.ContainsRune(v, 0) {
			return nil, errEntregaB(func(ctx context.Context) string { return textos.EntregaBValorTexto.T(ctx, p.Name) })
		}
		env[p.EnvName()] = v
		total += len(p.EnvName()) + len(v)
	}
	if total > maxEnvBytes {
		return nil, textos.EntregaAConTexto(errors.New(textos.EntregaBParametrosSuman.En(idioma.ES)), textos.EntregaBParametrosSuman)
	}
	return env, nil
}

// Defs son las tareas que declara `jig.toml` en un @N del tronco principal, ordenadas por nombre.
type Defs struct {
	Tx    uint64
	Tasks []Definition
}

// Find busca una tarea por nombre.
func (d Defs) Find(name string) (Definition, bool) {
	for _, t := range d.Tasks {
		if t.Name == name {
			return t, true
		}
	}
	return Definition{}, false
}

// Load pide a jig las tareas del proyecto en tx (0: la punta del tronco principal). jighub no lee el TOML por su cuenta.
func Load(ctx context.Context, jig Jig, jigdProject string, tx uint64) (Defs, error) {
	out, err := jig.TaskList(jigd.WithTrunk(ctx, jigd.Principal), jigdProject, tx)
	if err != nil {
		var e *jigd.Error
		if errors.As(err, &e) && (e.Code == jigd.CodeOutdated || e.Code == "Unsupported") {
			return Defs{}, ErrNoSupport
		}
		return Defs{}, err
	}
	d := Defs{Tx: out.Tx}
	for _, t := range out.Tasks {
		d.Tasks = append(d.Tasks, parse(t.Name, t.Table))
	}
	sort.Slice(d.Tasks, func(i, j int) bool { return d.Tasks[i].Name < d.Tasks[j].Name })
	checkNeeds(d.Tasks)
	for i := MaxTasks; i < len(d.Tasks); i++ {
		if d.Tasks[i].Problem == "" {
			d.Tasks[i].fault(func(ctx context.Context) string { return textos.EntregaBDemasiadasTareas.T(ctx, MaxTasks) })
		}
	}
	return d, nil
}

// checkNeeds marca las tareas que piden una que no existe o que, siguiendo `needs`, acaban pidiéndose a sí mismas.
func checkNeeds(list []Definition) {
	index := map[string]int{}
	for i, t := range list {
		index[t.Name] = i
	}
	for i := range list {
		t := &list[i]
		seen := map[string]bool{}
		var loops func(needs []string) bool
		loops = func(needs []string) bool {
			for _, n := range needs {
				if n == t.Name {
					return true
				}
				j, ok := index[n]
				if !ok || seen[n] {
					continue
				}
				seen[n] = true
				if loops(list[j].Needs) {
					return true
				}
			}
			return false
		}
		if t.Problem != "" {
			continue
		}
		for _, n := range t.Needs {
			if _, ok := index[n]; !ok {
				t.fault(func(ctx context.Context) string { return textos.EntregaBNeedsNoEsTarea.T(ctx, n) })
			}
		}
		if loops(t.Needs) {
			t.fault(func(ctx context.Context) string { return textos.EntregaBNeedsCiclo.T(ctx, t.Name) })
		}
	}
}

// ordered pone cada tarea detrás de las que pide: lo que sale solo en la misma vuelta se crea en ese orden.
func ordered(list []Definition) []Definition {
	index := map[string]int{}
	for i, t := range list {
		index[t.Name] = i
	}
	out, seen := make([]Definition, 0, len(list)), map[string]bool{}
	var add func(t Definition)
	add = func(t Definition) {
		if seen[t.Name] {
			return
		}
		seen[t.Name] = true
		for _, n := range t.Needs {
			if i, ok := index[n]; ok {
				add(list[i])
			}
		}
		out = append(out, t)
	}
	for _, t := range list {
		add(t)
	}
	return out
}

// parse lee una tabla. El primer fallo queda en Problem; lo demás se sigue leyendo para que la pantalla lo enseñe.
func parse(name string, table map[string]any) Definition {
	d := Definition{Name: name, TimeoutS: DefaultTimeout}
	bad := func(f textos.EntregaAFrase) {
		if d.Problem == "" {
			d.fault(f)
		}
	}
	if !taskName.MatchString(name) {
		bad(textos.EntregaBNombreTarea.T)
	}
	if s, ok := table["run"].(string); ok && strings.TrimSpace(s) != "" {
		d.Run = s
	} else {
		bad(textos.EntregaBFaltaRun.T)
	}
	list := func(key string) []string {
		v, ok := table[key]
		if !ok {
			return nil
		}
		out, ok := stringList(v)
		if !ok {
			bad(func(ctx context.Context) string { return textos.EntregaBListaDeTextos.T(ctx, key) })
		}
		return out
	}
	d.RunsOn, d.Files, d.Secrets, d.On, d.Days = list("runs_on"), list("files"), list("secrets"), list("on"), list("days")
	d.Needs = list("needs")
	for i, n := range d.Needs {
		if !taskName.MatchString(n) || slices.Contains(d.Needs[:i], n) {
			bad(textos.EntregaBNeedsNombres.T)
		}
	}
	if _, ok := table["paths"]; ok {
		given := list("paths")
		if len(given) == 0 || len(given) > MaxPaths {
			bad(func(ctx context.Context) string { return textos.EntregaBPathsCuantas.T(ctx, MaxPaths) })
		}
		for _, w := range given {
			c, ok := cleanWatch(w)
			if !ok {
				bad(func(ctx context.Context) string { return textos.EntregaBPathsRelativas.T(ctx, w) })
				continue
			}
			d.Paths = append(d.Paths, c)
		}
	}
	if v, ok := table["environment"]; ok {
		s, _ := v.(string)
		if !environmentName.MatchString(s) {
			bad(textos.EntregaBEnvironmentNombre.T)
		} else {
			d.Environment = s
		}
	}
	if v, ok := table["concurrency"]; ok {
		s, _ := v.(string)
		if !taskName.MatchString(s) {
			bad(textos.EntregaBConcurrencyNombre.T)
		} else {
			d.Concurrency = s
		}
	}
	if v, ok := table["replace_waiting"]; ok {
		b, isBool := v.(bool)
		if !isBool {
			bad(textos.EntregaBReplaceBool.T)
		}
		d.ReplaceWaiting = b
		if b && d.Group() == "" {
			bad(textos.EntregaBReplaceSinGrupo.T)
		}
	}
	if v, ok := table["timeout_s"]; ok {
		n, ok := whole(v)
		if !ok || n < 1 || n > MaxTimeout {
			bad(func(ctx context.Context) string { return textos.EntregaBTimeout.T(ctx, MaxTimeout) })
		} else {
			d.TimeoutS = n
		}
	}
	if len(d.Secrets) > MaxSecrets {
		bad(func(ctx context.Context) string { return textos.EntregaBMaxSecretos.T(ctx, MaxSecrets) })
	}
	seen := map[string]bool{}
	for _, s := range d.Secrets {
		if err := CheckSecretName(s); err != nil {
			bad(func(ctx context.Context) string {
				return textos.EntregaBSecretoMalo.T(ctx, textos.EntregaAMensaje(ctx, err))
			})
		}
		if seen[s] {
			bad(func(ctx context.Context) string { return textos.EntregaBSecretoRepetido.T(ctx, s) })
		}
		seen[s] = true
	}
	for _, e := range d.On {
		if e != EventLand && e != EventGreen && e != EventRelease {
			bad(textos.EntregaBOnAdmite.T)
		}
	}
	if v, ok := table["at"]; ok {
		s, _ := v.(string)
		if _, err := time.Parse("15:04", s); err != nil || len(s) != 5 {
			bad(textos.EntregaBAtHora.T)
		} else {
			d.At = s
		}
	}
	for _, day := range d.Days {
		if !slices.Contains(weekdays, day) {
			bad(textos.EntregaBDaysAdmite.T)
		}
	}
	if len(d.Days) > 0 && d.At == "" {
		bad(textos.EntregaBDaysSinAt.T)
	}
	if v, ok := table["params"]; ok {
		d.Params = parseParams(v, bad)
	}
	return d
}

func parseParams(v any, bad func(textos.EntregaAFrase)) []Param {
	m, ok := v.(map[string]any)
	if !ok {
		bad(textos.EntregaBParamsTabla.T)
		return nil
	}
	if len(m) > MaxParams {
		bad(func(ctx context.Context) string { return textos.EntregaBMaxParams.T(ctx, MaxParams) })
		return nil
	}
	names := make([]string, 0, len(m))
	for n := range m {
		names = append(names, n)
	}
	slices.Sort(names)
	var out []Param
	envs := map[string]bool{}
	for _, n := range names {
		p := Param{Name: n}
		if !paramName.MatchString(n) {
			bad(func(ctx context.Context) string { return textos.EntregaBParamNombre.T(ctx, n) })
		}
		if envs[p.EnvName()] {
			bad(func(ctx context.Context) string { return textos.EntregaBParamMismaVariable.T(ctx, p.EnvName()) })
		}
		envs[p.EnvName()] = true
		t, ok := m[n].(map[string]any)
		if !ok {
			bad(func(ctx context.Context) string { return textos.EntregaBParamTabla.T(ctx, n) })
			continue
		}
		def, hasDefault := t["default"].(string)
		if _, present := t["default"]; present && !hasDefault {
			bad(func(ctx context.Context) string { return textos.EntregaBDefaultTexto.T(ctx, n) })
		}
		if o, present := t["options"]; present {
			opts, ok := stringList(o)
			if !ok || len(opts) == 0 {
				bad(func(ctx context.Context) string { return textos.EntregaBOptionsLista.T(ctx, n) })
			}
			p.Options = opts
			if !hasDefault && len(opts) > 0 {
				def = opts[0]
			} else if len(opts) > 0 && !slices.Contains(opts, def) {
				bad(func(ctx context.Context) string { return textos.EntregaBDefaultNoEsta.T(ctx, n) })
			}
		}
		if len(def) > MaxParamBytes {
			bad(func(ctx context.Context) string { return textos.EntregaBDefaultLargo.T(ctx, n) })
		}
		p.Default = def
		out = append(out, p)
	}
	return out
}

func stringList(v any) ([]string, bool) {
	l, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := make([]string, 0, len(l))
	for _, e := range l {
		s, ok := e.(string)
		if !ok {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

func whole(v any) (int, bool) {
	f, ok := v.(float64)
	if !ok || f != math.Trunc(f) || math.Abs(f) > math.MaxInt32 {
		return 0, false
	}
	return int(f), true
}
