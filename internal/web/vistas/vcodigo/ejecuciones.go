package vcodigo

import (
	"jighub/internal/ansi"
	"jighub/internal/ocultos"
	"jighub/internal/store"
	"jighub/internal/tasks"
	"jighub/internal/web/vistas/vbase"
	"strconv"
	"time"
)

// TaskRunRow es una ejecución en la lista.
type TaskRunRow struct {
	Run     store.TaskRun
	State   string
	Trigger string
	URL     string
}

// TaskRunsVM es la lista de ejecuciones.
type TaskRunsVM struct {
	vbase.Page
	Ref    vbase.ProjectRef
	Filter tasks.Filter
	Change string // lo escrito en el filtro de @N
	States []string
	Error  string // un filtro que no vale
	Days   int    // cuánto se guardan
	Rows   []TaskRunRow
}

// Filtered dice si la lista está acotada.
func (v TaskRunsVM) Filtered() bool { return v.Filter != (tasks.Filter{}) || v.Change != "" }

// TaskParam es un parámetro con el que se lanzó.
type TaskParam struct{ Name, Value string }

// TaskRunVM es la página de una ejecución.
type TaskRunVM struct {
	vbase.Page
	Ref       vbase.ProjectRef
	Run       store.TaskRun
	State     string
	Trigger   string
	Who       string
	Params    []TaskParam
	Log       string
	LogCut    bool
	Files     []store.TaskRunFile
	Live      bool // todavía puede cambiar: la página se refresca sola
	Waiting   string
	Ahead     string // la ejecución que va delante en su grupo de concurrencia; vacío: ninguna
	CanCancel bool
	CanRepeat bool
	Retires   uint64 // repetirla pondría algo anterior a este @N, el puesto en su entorno; 0: no
	CanDelete bool
	FileDays  int // cuánto se guardan sus archivos
	// Diagnosis es por qué pudo fallar, en frases; LastOK, la ejecución buena anterior; Compare, lo que cambió desde ella.
	Diagnosis []string
	LastOK    string
	Compare   string
}

func (v TaskRunVM) URL() string {
	return v.Ref.Base() + "/tareas/ejecuciones/" + v.Run.ID.String()
}

// Duration es lo que tardó, o vacío.
func (v TaskRunVM) Duration() string {
	if v.Run.DurationMs == nil {
		return ""
	}
	return (time.Duration(*v.Run.DurationMs) * time.Millisecond).Round(time.Second).String()
}

func (v TaskRunVM) StateText() string {
	s := v.State
	if v.Run.CancelAt.Valid && tasks.Active(v.Run.State) {
		s += ", cancelando"
	}
	if v.Run.ExitCode != nil && *v.Run.ExitCode != 0 {
		s += " (salió con " + strconv.Itoa(int(*v.Run.ExitCode)) + ")"
	}
	return s
}

func TaskTriggerLabel(t string) string {
	switch t {
	case tasks.TriggerManual:
		return "a mano"
	case tasks.TriggerRepeat:
		return "repetida a mano"
	case tasks.TriggerLand:
		return "al entrar un cambio"
	case tasks.TriggerGreen:
		return "al avanzar el verde"
	case tasks.TriggerRelease:
		return "al publicar una versión"
	case tasks.TriggerSchedule:
		return "por horario"
	case tasks.TriggerAuto:
		return "sola, por lo que sea"
	}
	return t
}

// logHTML es el registro como se enseña: con sus colores de terminal y los caracteres que no se ven marcados. La descarga lleva
// los bytes tal cual.
func LogHTML(log string) string { return ocultos.MarkHTML(ansi.HTML(log)) }
