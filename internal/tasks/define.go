package tasks

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"jighub/internal/jigd"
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
var ErrNoSupport = errors.New("este jig todavía no sabe de tareas")

var (
	taskName  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
	paramName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,63}$`)
	weekdays  = []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"} // en el orden de time.Weekday
)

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
	Problem  string
}

// Runnable devuelve nil si la definición se puede lanzar.
func (d Definition) Runnable() error {
	if d.Problem != "" {
		return errors.New(d.Problem)
	}
	return nil
}

// HasSecrets dice si la tarea nombra secretos: entonces solo la lanza y la acepta quien administra.
func (d Definition) HasSecrets() bool { return len(d.Secrets) > 0 }

// Fingerprint es la huella de lo que un administrador acepta: orden, secretos, disparadores, máquinas y parámetros. El orden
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
	}{d.Run, sorted(d.RunsOn), sorted(d.Secrets), sorted(d.On), d.At, sorted(d.Days), params})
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
			return nil, fmt.Errorf("la tarea no tiene un parámetro «%s»", name)
		}
	}
	env, total := map[string]string{}, 0
	for _, p := range d.Params {
		v, ok := given[p.Name]
		if !ok {
			v = p.Default
		}
		if len(p.Options) > 0 && !slices.Contains(p.Options, v) {
			return nil, fmt.Errorf("«%s» no es una de las opciones de «%s»", v, p.Name)
		}
		if len(v) > MaxParamBytes || !utf8.ValidString(v) || strings.ContainsRune(v, 0) {
			return nil, fmt.Errorf("el valor de «%s» es texto de hasta 1 KiB", p.Name)
		}
		env[p.EnvName()] = v
		total += len(p.EnvName()) + len(v)
	}
	if total > maxEnvBytes {
		return nil, errors.New("los parámetros suman más de 4 KiB")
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
	for i := MaxTasks; i < len(d.Tasks); i++ {
		if d.Tasks[i].Problem == "" {
			d.Tasks[i].Problem = fmt.Sprintf("el proyecto declara más de %d tareas", MaxTasks)
		}
	}
	return d, nil
}

// parse lee una tabla. El primer fallo queda en Problem; lo demás se sigue leyendo para que la pantalla lo enseñe.
func parse(name string, table map[string]any) Definition {
	d := Definition{Name: name, TimeoutS: DefaultTimeout}
	bad := func(format string, args ...any) {
		if d.Problem == "" {
			d.Problem = fmt.Sprintf(format, args...)
		}
	}
	if !taskName.MatchString(name) {
		bad("el nombre de la tarea son letras, números, guion y guion bajo, hasta 64")
	}
	if s, ok := table["run"].(string); ok && strings.TrimSpace(s) != "" {
		d.Run = s
	} else {
		bad("falta `run`, la orden que se ejecuta")
	}
	list := func(key string) []string {
		v, ok := table[key]
		if !ok {
			return nil
		}
		out, ok := stringList(v)
		if !ok {
			bad("`%s` es una lista de textos", key)
		}
		return out
	}
	d.RunsOn, d.Files, d.Secrets, d.On, d.Days = list("runs_on"), list("files"), list("secrets"), list("on"), list("days")
	if v, ok := table["timeout_s"]; ok {
		n, ok := whole(v)
		if !ok || n < 1 || n > MaxTimeout {
			bad("`timeout_s` es un número de segundos entre 1 y %d", MaxTimeout)
		} else {
			d.TimeoutS = n
		}
	}
	if len(d.Secrets) > MaxSecrets {
		bad("`secrets` nombra hasta %d secretos", MaxSecrets)
	}
	seen := map[string]bool{}
	for _, s := range d.Secrets {
		if err := CheckSecretName(s); err != nil {
			bad("`secrets`: %v", err)
		}
		if seen[s] {
			bad("`secrets` repite «%s»", s)
		}
		seen[s] = true
	}
	for _, e := range d.On {
		if e != EventLand && e != EventGreen && e != EventRelease {
			bad("`on` admite land, green y release")
		}
	}
	if v, ok := table["at"]; ok {
		s, _ := v.(string)
		if _, err := time.Parse("15:04", s); err != nil || len(s) != 5 {
			bad("`at` es una hora UTC como \"03:00\"")
		} else {
			d.At = s
		}
	}
	for _, day := range d.Days {
		if !slices.Contains(weekdays, day) {
			bad("`days` admite mon, tue, wed, thu, fri, sat y sun")
		}
	}
	if len(d.Days) > 0 && d.At == "" {
		bad("`days` limita un horario: falta `at`")
	}
	if v, ok := table["params"]; ok {
		d.Params = parseParams(v, bad)
	}
	return d
}

func parseParams(v any, bad func(string, ...any)) []Param {
	m, ok := v.(map[string]any)
	if !ok {
		bad("`params` es una tabla de parámetros")
		return nil
	}
	if len(m) > MaxParams {
		bad("hay hasta %d parámetros por tarea", MaxParams)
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
			bad("el nombre del parámetro «%s» son letras, números y guion bajo", n)
		}
		if envs[p.EnvName()] {
			bad("dos parámetros dan la misma variable %s", p.EnvName())
		}
		envs[p.EnvName()] = true
		t, ok := m[n].(map[string]any)
		if !ok {
			bad("el parámetro «%s» es una tabla con `default` y `options`", n)
			continue
		}
		def, hasDefault := t["default"].(string)
		if _, present := t["default"]; present && !hasDefault {
			bad("el `default` de «%s» es un texto", n)
		}
		if o, present := t["options"]; present {
			opts, ok := stringList(o)
			if !ok || len(opts) == 0 {
				bad("las `options` de «%s» son una lista de textos", n)
			}
			p.Options = opts
			if !hasDefault && len(opts) > 0 {
				def = opts[0]
			} else if len(opts) > 0 && !slices.Contains(opts, def) {
				bad("el `default` de «%s» no está en sus `options`", n)
			}
		}
		if len(def) > MaxParamBytes {
			bad("el `default` de «%s» pasa de 1 KiB", n)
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
