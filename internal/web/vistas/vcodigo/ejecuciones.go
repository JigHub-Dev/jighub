package vcodigo

import (
	"context"
	"time"

	"jighub/internal/ansi"
	"jighub/internal/idioma"
	"jighub/internal/ocultos"
	"jighub/internal/store"
	"jighub/internal/tasks"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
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

func (v TaskRunVM) StateText(ctx context.Context) string {
	s := v.State
	if v.Run.CancelAt.Valid && tasks.Active(v.Run.State) {
		s += textos.ProyectoAjustesEjCancelando.T(ctx)
	}
	if v.Run.ExitCode != nil && *v.Run.ExitCode != 0 {
		s += textos.ProyectoAjustesEjSalioCon.T(ctx, int(*v.Run.ExitCode))
	}
	return s
}

func TaskTriggerLabel(ctx context.Context, t string) string {
	switch t {
	case tasks.TriggerManual:
		return textos.ProyectoAjustesEjAMano.T(ctx)
	case tasks.TriggerRepeat:
		return textos.ProyectoAjustesEjRepetida.T(ctx)
	case tasks.TriggerLand:
		return textos.ProyectoAjustesEjAlEntrar.T(ctx)
	case tasks.TriggerGreen:
		return textos.ProyectoAjustesEjAlVerde.T(ctx)
	case tasks.TriggerRelease:
		return textos.ProyectoAjustesEjAlPublicar.T(ctx)
	case tasks.TriggerSchedule:
		return textos.ProyectoAjustesEjHorario.T(ctx)
	case tasks.TriggerAuto:
		return textos.ProyectoAjustesEjSola.T(ctx)
	}
	return t
}

// TaskStateLabel es el estado de una ejecución en el idioma de quien mira.
func TaskStateLabel(ctx context.Context, state string) string {
	switch state {
	case tasks.RunQueued:
		return textos.ProyectoAjustesEjEsperando.T(ctx)
	case tasks.RunRunning:
		return textos.ProyectoAjustesEjEnMarcha.T(ctx)
	case tasks.RunOK:
		return textos.ProyectoAjustesEjBien.T(ctx)
	case tasks.RunFailed:
		return textos.ProyectoAjustesEjFallo.T(ctx)
	case tasks.RunCanceled:
		return textos.ProyectoAjustesEjCancelada.T(ctx)
	case tasks.RunExpired:
		return textos.ProyectoAjustesEjCaducada.T(ctx)
	case tasks.RunLost:
		return textos.ProyectoAjustesEjPerdida.T(ctx)
	}
	return state
}

// logHTML es el registro como se enseña: con sus colores de terminal y los caracteres que no se ven marcados. La descarga lleva
// los bytes tal cual.
func LogHTML(log string) string {
	return LogHTMLIn(idioma.Con(context.Background(), string(idioma.ES)), log)
}

// LogHTMLIn es LogHTML con sus avisos en el idioma de ctx.
func LogHTMLIn(ctx context.Context, log string) string {
	return ocultos.EnIdioma(ctx, ocultos.MarkHTML(ansi.HTMLContext(ctx, log)))
}
