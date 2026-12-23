// Package atasco avisa de que el enjambre de un proyecto se atasca sin que nadie tenga que mirar: no entra nada habiendo
// trabajo y agentes, el tronco sigue en rojo, se revierte demasiado, un archivo o un issue falla una y otra vez, o una tarea
// no encuentra máquina (docs/diseno/ALERTAS-DE-ATASCO.md). Cada atasco es un episodio: se avisa al abrirlo y se cierra solo cuando pasa.
//
// Este archivo es la regla (umbrales y juicio), sin base de datos ni jig. servicio.go reúne los datos y avisa.
package atasco

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"jighub/internal/issues"
)

// Las clases de alerta. Los valores son los de la tabla y la API.
const (
	NoLand  = "no_land"
	Red     = "red"
	Reverts = "reverts"
	File    = "file"
	Issue   = "issue"
	// RunnerWait: hay tareas en runners que ninguna máquina toma.
	RunnerWait = "runner_wait"
)

// Kinds son las clases, en el orden en que se enseñan.
var Kinds = []string{NoLand, Red, Reverts, File, Issue, RunnerWait}

const (
	// MinMinutes y MaxMinutes acotan las dos esperas; MinRepeat y MaxRepeat, las repeticiones. 0 apaga.
	MinMinutes = 15
	MaxMinutes = 7 * 24 * 60
	MinRepeat  = 2
	MaxRepeat  = 20
	// MaxRunnerMinutes: a las 24 horas la ejecución caduca y ya no hay de qué avisar.
	MaxRunnerMinutes = 23 * 60
	// minReverts es cuántas reversiones hacen falta en la hora para mirar la proporción: con una o dos no dice nada.
	minReverts = 3
	// conflictWindow es cuánto vale un choque para la racha de un archivo.
	conflictWindow = 24 * time.Hour
	maxSubject     = 500
	maxNamed       = 5
)

// Settings son los umbrales de un proyecto. Un 0 apaga esa alerta.
type Settings struct {
	NoLandMinutes int // hay trabajo y agentes activos y no entra nada desde hace esto
	RedMinutes    int // el tronco lleva en rojo esto
	RevertPercent int // en la última hora se revirtió más de esta proporción de lo que entró
	Repeat        int // un archivo o un issue falla estas veces seguidas
	RunnerMinutes int // una tarea lleva esto en la cola sin que ninguna máquina la tome
}

// Defaults son los de fábrica: encendidas, con márgenes amplios para que de noche solo avise lo que de verdad se paró.
func Defaults() Settings {
	return Settings{NoLandMinutes: 120, RedMinutes: 60, RevertPercent: 30, Repeat: 3, RunnerMinutes: 60}
}

// ErrSettings: un umbral fuera de su margen.
var ErrSettings = errors.New("las esperas van de 15 a 10080 minutos, la proporción de 1 a 100 y las repeticiones de 2 a 20; 0 apaga esa alerta")

// Validate comprueba los márgenes.
func (s Settings) Validate() error {
	in := func(n, lo, hi int) bool { return n == 0 || n >= lo && n <= hi }
	if !in(s.NoLandMinutes, MinMinutes, MaxMinutes) || !in(s.RedMinutes, MinMinutes, MaxMinutes) || !in(s.RevertPercent, 1, 100) || !in(s.Repeat, MinRepeat, MaxRepeat) ||
		!in(s.RunnerMinutes, MinMinutes, MaxRunnerMinutes) {
		return ErrSettings
	}
	return nil
}

// Work es lo que se sabe de «hay trabajo y no entra nada».
type Work struct {
	// Busy: ahora hay trabajo en una cola, hay agentes activos y el proyecto no está parado ni congelado.
	Busy bool
	// Since es desde cuándo eso es así sin interrupción; LastEntry, cuándo entró lo último (cero: no se sabe de nada).
	Since, LastEntry time.Time
	Queued, Waiting  int // issues en la cola de agentes y lands esperando turno
	Agents           []string
}

// Incident es el tronco en rojo según jig.
type Incident struct {
	ID      int64
	Since   time.Time
	Summary string
}

// Hour es lo que entró y se revirtió en la última hora.
type Hour struct {
	Lands, Reverts int
	Since          time.Time // la primera reversión de la hora
	Agents         []string  // de quién eran los cambios revertidos
}

// FileStreak son los choques seguidos en un archivo sin que entrara ningún cambio suyo.
type FileStreak struct {
	Path   string
	Count  int
	Since  time.Time
	Agents []string
}

// IssueStreak son los intentos seguidos sin salir de un issue de la cola. Exhausted: la cola ya no lo reparte, y eso ya se
// avisó (notify.KindQueue y queue.exhausted).
type IssueStreak struct {
	Number, Tries int
	Exhausted     bool
}

// RunnerQueue son las tareas que ninguna máquina ha tomado.
type RunnerQueue struct {
	Count int
	Since time.Time // desde cuándo está en la cola la que más lleva
	Task  string
	Tx    uint64
	// Connected son las máquinas conectadas que jig dice que podrían tomarlas; Asked, que jig contestó.
	Connected int
	Asked     bool
}

// Facts es lo que se sabe del proyecto en una pasada. Lo que no se pudo leer va en Unknown: su alerta no se abre ni se cierra.
type Facts struct {
	Work     Work
	Incident *Incident // nil: en verde
	Hour     Hour
	Files    []FileStreak
	Issues   []IssueStreak
	Runners  *RunnerQueue    // nil: ninguna esperando
	Unknown  map[string]bool // por clase
}

// Finding es un atasco que está pasando.
type Finding struct {
	Kind    string
	Subject string // la ruta del archivo o «#N»; vacío en las del proyecto
	Title   string
	Detail  string // qué mirar
	Path    string // la pantalla, detrás de /organización/proyecto
	Since   time.Time
	Agents  []string
	Quiet   bool // se enseña, pero no se vuelve a avisar
}

// Judge dice qué atascos hay. open dice las clases con un episodio abierto: la proporción de revertidos, una vez abierta, se
// mantiene mientras siga por encima aunque bajen de tres, para no abrir y cerrar con cada cambio que sale de la hora.
func Judge(now time.Time, set Settings, f Facts, open map[string]bool) []Finding {
	var out []Finding
	known := func(kind string) bool { return !f.Unknown[kind] }

	if w := f.Work; set.NoLandMinutes > 0 && known(NoLand) && w.Busy {
		since := w.Since
		if w.LastEntry.After(since) {
			since = w.LastEntry
		}
		if !since.IsZero() && now.Sub(since) >= time.Duration(set.NoLandMinutes)*time.Minute {
			var work []string
			if w.Queued > 0 {
				work = append(work, count(w.Queued, "issue en la cola de agentes", "issues en la cola de agentes"))
			}
			if w.Waiting > 0 {
				work = append(work, count(w.Waiting, "land esperando turno", "lands esperando turno"))
			}
			out = append(out, Finding{Kind: NoLand, Since: since, Agents: w.Agents, Path: "/enjambre",
				Title: "No entra nada desde hace " + Span(now.Sub(since)),
				Detail: "Hay " + strings.Join(work, " y ") + " y " + count(len(w.Agents), "agente activo", "agentes activos") + named(w.Agents) +
					". Mira en Enjambre lo atascado y lo que espera a una persona, y la cola de land."})
		}
	}

	if in := f.Incident; set.RedMinutes > 0 && known(Red) && in != nil && !in.Since.IsZero() && now.Sub(in.Since) >= time.Duration(set.RedMinutes)*time.Minute {
		detail := "Incidente " + strconv.FormatInt(in.ID, 10)
		if s := visible(in.Summary); s != "" {
			detail += ": " + s
		}
		out = append(out, Finding{Kind: Red, Since: in.Since, Path: "/verificacion",
			Title:  "El tronco lleva en rojo " + Span(now.Sub(in.Since)),
			Detail: detail + ". Mira en Verificación los sospechosos y si el cambio se revirtió."})
	}

	if h := f.Hour; set.RevertPercent > 0 && known(Reverts) && h.Reverts > 0 && (h.Reverts >= minReverts || open[Reverts]) {
		if pct := min(100, h.Reverts*100/max(h.Lands, 1)); pct > set.RevertPercent {
			out = append(out, Finding{Kind: Reverts, Since: h.Since, Agents: h.Agents, Path: "/verificacion",
				Title: "Se revierte el " + strconv.Itoa(pct) + " % de lo que entra",
				Detail: "En la última hora: " + count(h.Reverts, "reversión", "reversiones") + " y " + count(h.Lands, "cambio entrado", "cambios entrados") + named(h.Agents) +
					". Mira en Verificación qué pruebas fallan y si varios agentes repiten el mismo error."})
		}
	}

	if set.Repeat > 0 && known(File) {
		for _, s := range f.Files {
			if s.Count < set.Repeat {
				continue
			}
			path := visible(s.Path)
			out = append(out, Finding{Kind: File, Subject: cut(s.Path, maxSubject), Since: s.Since, Agents: s.Agents, Path: "/cola",
				Title: path + ": " + strconv.Itoa(s.Count) + " choques seguidos",
				Detail: "Desde el primero no ha entrado ningún cambio de ese archivo" + named(s.Agents) +
					". Mira la cola de land; suele arreglarse dejando ese archivo a un solo agente o repartiendo la tarea de otra forma."})
		}
	}

	if set.Repeat > 0 && known(Issue) {
		for _, s := range f.Issues {
			if s.Tries < set.Repeat {
				continue
			}
			n := strconv.Itoa(s.Number)
			out = append(out, Finding{Kind: Issue, Subject: "#" + n, Path: "/issues/" + n, Since: now, Quiet: s.Exhausted,
				Title:  "#" + n + ": " + strconv.Itoa(s.Tries) + " intentos seguidos sin salir",
				Detail: "Mira en el issue las notas de cada intento antes de devolverlo a la cola: quizá le falte contexto o sea demasiado grande."})
		}
	}

	if q := f.Runners; set.RunnerMinutes > 0 && known(RunnerWait) && q != nil && !q.Since.IsZero() && now.Sub(q.Since) >= time.Duration(set.RunnerMinutes)*time.Minute {
		detail := "La que más lleva es «" + visible(q.Task) + "», sobre @" + strconv.FormatUint(q.Tx, 10) + "."
		switch {
		case q.Asked && q.Connected == 0:
			detail += " No hay ninguna máquina del proyecto conectada: mira la que tenía que estar encendida."
		case q.Asked:
			detail += " Hay " + count(q.Connected, "máquina conectada", "máquinas conectadas") + ": abre la ejecución y mira por qué no la toman."
		}
		out = append(out, Finding{Kind: RunnerWait, Since: q.Since, Path: "/tareas/ejecuciones?estado=queued",
			Title:  count(q.Count, "tarea esperando máquina", "tareas esperando máquina") + " desde hace " + Span(now.Sub(q.Since)),
			Detail: detail + " Sin máquina, cada una caduca a las 24 horas."})
	}
	return out
}

// Span escribe una duración como se lee: «25 min», «2 h 5 min», «3 días 4 h».
func Span(d time.Duration) string {
	m := int(d / time.Minute)
	switch {
	case m < 60:
		return strconv.Itoa(m) + " min"
	case m < 24*60:
		if m%60 == 0 {
			return strconv.Itoa(m/60) + " h"
		}
		return strconv.Itoa(m/60) + " h " + strconv.Itoa(m%60) + " min"
	}
	out := count(m/(24*60), "día", "días")
	if h := m % (24 * 60) / 60; h > 0 {
		out += " " + strconv.Itoa(h) + " h"
	}
	return out
}

func count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// named es la coletilla con los agentes, si se saben.
func named(agents []string) string {
	if len(agents) == 0 {
		return ""
	}
	shown := make([]string, 0, maxNamed)
	for _, a := range agents[:min(len(agents), maxNamed)] {
		shown = append(shown, visible(a))
	}
	out := " (" + strings.Join(shown, ", ")
	if n := len(agents) - maxNamed; n > 0 {
		out += " y " + strconv.Itoa(n) + " más"
	}
	return out + ")"
}

// visible deja un texto ajeno (ruta, nombre de agente, resumen) en una línea y sin caracteres que no se ven.
func visible(s string) string {
	s, _ = issues.VisibleLine(s)
	return cut(s, 200)
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// addName añade un nombre una vez, en orden.
func addName(list []string, name string) []string {
	if name == "" || slices.Contains(list, name) {
		return list
	}
	return append(list, name)
}
