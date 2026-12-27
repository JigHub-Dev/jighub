package mcpsrv

// Las tareas en runners: list_tasks (GET …/tasks), task_runs (GET …/task-runs y lo que cuelga: ejecuciones, registro y
// archivos), run_task y cancel_task_run (los POST), con sus permisos. Órdenes, registros, archivos, nombres y detalles son texto
// ajeno. Secretos, aceptar definiciones y autorizar máquinas no tienen herramienta: son de una persona.

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/ansi"
	"jighub/internal/logview"
)

const (
	// taskLogShown es cuánto de un registro o de un archivo de texto se enseña en una llamada; taskTextLimit, lo más que pesa el
	// que se puede recorrer por tramos o buscando.
	taskLogShown  = 30_000
	taskTextLimit = 8 << 20
)

type taskRunsInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	ID      string `json:"id,omitempty" jsonschema:"una ejecución: su estado, el final del registro y sus archivos; sin él, la lista"`
	File    string `json:"file,omitempty" jsonschema:"con id: el identificador de un archivo, para leerlo si es texto"`
	Task    string `json:"task,omitempty" jsonschema:"en la lista, solo las de esa tarea"`
	State   string `json:"state,omitempty" jsonschema:"en la lista, solo las de ese estado: queued, running, ok, failed, canceled, expired o lost"`
	By      string `json:"by,omitempty" jsonschema:"en la lista, solo las que lanzó esa cuenta"`
	Change  uint64 `json:"change,omitempty" jsonschema:"en la lista, solo las de ese @N"`
	Trigger string `json:"trigger,omitempty" jsonschema:"en la lista, solo las que salieron así: auto (solas), manual, repeat, land, green, release o schedule"`
	Cursor  string `json:"cursor,omitempty" jsonschema:"en la lista, lo que sigue"`
	windowInput
	textInput
}

// windowInput es cómo recorrer un registro o un archivo que no cabe.
type windowInput struct {
	FromLine int    `json:"from_line,omitempty" jsonschema:"enseña el registro (o el archivo) desde esa línea; sin él, el final"`
	Lines    int    `json:"lines,omitempty" jsonschema:"cuántas líneas del registro como mucho"`
	Search   string `json:"search,omitempty" jsonschema:"solo las líneas del registro que contengan esto, sin mirar mayúsculas; alternativas con |, como error|FAIL|panic"`
}

func (w windowInput) asked() bool { return w.FromLine > 0 || w.Lines > 0 || w.Search != "" }

type taskRunOut struct {
	ID       string            `json:"id"`
	URL      string            `json:"url"`
	Task     string            `json:"task"`
	Tx       uint64            `json:"tx"`
	State    string            `json:"state"`
	Trigger  string            `json:"trigger"`
	By       string            `json:"by"`
	Runner   string            `json:"runner"`
	Params   map[string]string `json:"params"`
	Group    string            `json:"concurrency"`
	ExitCode *int              `json:"exit_code"`
	Detail   string            `json:"detail"`
}

func registerTaskTools(srv *mcp.Server, s *session) {
	add(srv, "list_tasks", "Tareas del proyecto", "Las tareas en runners que declara jig.toml en la punta, con sus parámetros y cuáles puedes lanzar.", true, s.listTasks)
	addCreate(srv, "run_task", "Lanzar o repetir una tarea", "Lanza una tarea en las máquinas o repite una ejecución. Solo tareas sin secretos ya aceptadas. Úsala cuando te lo pidan.", s.runTask)
	add(srv, "cancel_task_run", "Cancelar una ejecución", "Pide parar una ejecución que lanzaste tú.", false, s.cancelTaskRun)
	add(srv, "task_runs", "Ejecuciones de tareas", "Ejecuciones de tareas de un proyecto del que eres miembro. Sin id, las últimas; con id, estado, registro y archivos; con file, un archivo (from_line y search).", true, s.taskRuns)
}

// logSlice escribe, como texto ajeno y con sus números de línea, el trozo pedido de un registro o de un archivo, y después cómo
// ver lo demás.
func logSlice(t *text, what, content string, in windowInput) {
	q := logview.Query{From: in.FromLine, Search: in.Search, MaxLines: in.Lines, MaxBytes: taskLogShown}
	if in.Search != "" {
		q.Context = 2
	}
	v := logview.Select(ansi.Strip(content), q)
	switch {
	case v.Total == 0:
		t.line("%s: vacío.", what)
		return
	case in.Search != "" && v.Matches == 0:
		t.line("%s: ninguna de sus %d líneas casa con la búsqueda.", what, v.Total)
		return
	case len(v.Lines) == 0:
		t.line("%s: tiene %d líneas, no hay nada desde la %d.", what, v.Total, in.FromLine)
		return
	}
	from, to := v.Lines[0].N, v.Lines[len(v.Lines)-1].N
	if in.Search != "" {
		t.line("%s: casan %d de %d líneas.", what, v.Matches, v.Total)
	} else {
		t.line("%s: líneas %d a %d de %d.", what, from, to, v.Total)
	}
	t.open()
	t.code(v.Numbered(), taskLogShown+2*logview.MaxLine)
	t.close()
	if v.Next > 0 {
		t.line("Sigue: from_line=%d.", v.Next)
	}
	if in.Search == "" && in.FromLine == 0 && from > 1 {
		t.line("Lo anterior: from_line=%d (o from_line=1, desde el principio). Para ir al error: search=error|FAIL|panic.", max(from-len(v.Lines), 1))
	}
}

func (s *session) taskRuns(ctx context.Context, in taskRunsInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	base += "/task-runs"
	t := newText(ctx, in.textInput)
	if in.ID == "" {
		if in.File != "" {
			return "", errors.New("«file» va con «id»")
		}
		q := url.Values{}
		if in.Task != "" {
			q.Set("task", in.Task)
		}
		if in.State != "" {
			q.Set("state", in.State)
		}
		if in.By != "" {
			q.Set("by", in.By)
		}
		if in.Change > 0 {
			q.Set("tx", strconv.FormatUint(in.Change, 10))
		}
		if in.Trigger != "" {
			q.Set("trigger", in.Trigger)
		}
		if in.Cursor != "" {
			q.Set("cursor", in.Cursor)
		}
		var d page[taskRunOut]
		if err := s.get(ctx, base+"?"+q.Encode(), &d); err != nil {
			return "", err
		}
		if len(d.Data) == 0 {
			return "No hay ejecuciones.", nil
		}
		t.open()
		for _, r := range d.Data {
			t.line("- %s %s @%d %s (%s) %s", t.inline(r.ID, 40), t.inline(r.Task, 64), r.Tx, t.inline(enClaraF(r.State), 20), t.inline(r.Trigger, 20), t.inline(r.By, 80))
		}
		t.close()
		if d.Next != "" {
			t.line("Hay más: cursor %s", d.Next)
		}
		t.line("Registro y archivos de una: task_runs con su id. Para aguardar a que acabe: wait_for for=task id=…")
		return t.finish(), nil
	}
	// Van dentro de la ruta: solo identificadores.
	if _, err := uuid.Parse(in.ID); err != nil {
		return "", errors.New("«id» es el de una ejecución, como lo da la lista")
	}
	if in.File != "" {
		if _, err := uuid.Parse(in.File); err != nil {
			return "", errors.New("«file» es el identificador de un archivo, como lo da la ejecución")
		}
		data, _, size, err := s.download(ctx, base+"/"+in.ID+"/files/"+in.File, taskTextLimit)
		if err != nil {
			return "", err
		}
		if size > taskTextLimit || !utf8.Valid(data) {
			t.line("El archivo pesa %d bytes y no se enseña aquí (grande o no es texto). Bájalo con «jh tarea bajar %s %s».", size, in.Project, in.ID)
			return t.finish(), nil
		}
		logSlice(t, "Archivo", string(data), in.windowInput)
		return t.finish(), nil
	}
	var d struct {
		Run     taskRunOut `json:"run"`
		Log     string     `json:"log"`
		LogCut  bool       `json:"log_cut"`
		Waiting *struct {
			Code   string `json:"code"`
			Reason string `json:"reason"`
		} `json:"waiting"`
		Diagnosis *struct {
			LastOKTx   uint64   `json:"last_ok_tx"`
			CompareURL string   `json:"compare_url"`
			Summary    []string `json:"summary"`
		} `json:"diagnosis"`
		Files []struct {
			ID   string `json:"id"`
			Path string `json:"path"`
			Size int64  `json:"size"`
		} `json:"files"`
	}
	if err := s.get(ctx, base+"/"+in.ID, &d); err != nil {
		return "", err
	}
	s.drop() // el registro ya está leído
	r := d.Run
	t.line("Ejecución %s, sobre @%d.", in.ID, r.Tx)
	t.open()
	t.line("Tarea: %s. Estado: %s. Disparo: %s. La lanzó: %s. Máquina: %s", t.inline(r.Task, 64), t.inline(enClaraF(r.State), 20), t.inline(r.Trigger, 20), t.inline(r.By, 80), t.inline(r.Runner, 80))
	if r.ExitCode != nil {
		t.line("Salió con %d.", *r.ExitCode)
	}
	if r.Group != "" {
		t.line("Grupo de concurrencia: %s", t.inline(r.Group, 64))
	}
	if r.Detail != "" {
		t.line("Detalle: %s", t.inline(r.Detail, 400))
	}
	if d.Waiting != nil {
		t.line("No arranca (%s): %s", t.inline(d.Waiting.Code, 20), t.inline(d.Waiting.Reason, 600))
	}
	if x := d.Diagnosis; x != nil {
		for _, line := range x.Summary {
			t.line("Por qué pudo fallar: %s", t.inline(line, 600))
		}
		if x.CompareURL != "" {
			t.line("Lo que cambió desde la buena: compare_changes from=%d to=%d, o %s", x.LastOKTx, r.Tx, t.inline(x.CompareURL, 300))
		}
	}
	for name, v := range r.Params {
		t.line("Parámetro %s = %s", t.inline(name, 64), t.inline(v, 1100))
	}
	for _, f := range d.Files {
		t.line("Archivo %s (%d bytes): %s", t.inline(f.ID, 40), f.Size, t.path(f.Path))
	}
	t.close()
	log := d.Log
	// Con la ejecución va solo el final: para contar las líneas, ir atrás o buscar hace falta entero.
	if d.LogCut {
		data, _, size, err := s.download(ctx, base+"/"+in.ID+"/log", taskTextLimit)
		if err != nil {
			return "", err
		}
		s.drop()
		if size <= taskTextLimit {
			log = string(data)
		}
	}
	if log != "" {
		logSlice(t, "Registro", log, in.windowInput)
	} else {
		t.line("Todavía no hay registro.")
	}
	if r.State == "queued" || r.State == "running" {
		t.line("Sigue sin terminar: aguarda con wait_for for=task id=%s; lo nuevo del registro, con from_line.", in.ID)
	}
	return t.finish(), nil
}

type listTasksInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	textInput
}

func (s *session) listTasks(ctx context.Context, in listTasksInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var d struct {
		Tx        uint64 `json:"tx"`
		Supported bool   `json:"supported"`
		Retention struct {
			RunDays  int `json:"run_days"`
			FileDays int `json:"file_days"`
		} `json:"retention"`
		Tasks []struct {
			Name    string   `json:"name"`
			Run     string   `json:"run"`
			Secrets []string `json:"secrets"`
			Problem string   `json:"problem"`
			CanRun  bool     `json:"can_run"`
			Warning string   `json:"warning"`
			Group   string   `json:"concurrency"`
			Replace bool     `json:"replace_waiting"`
			Needs   []string `json:"needs"`
			Waiting *struct {
				Reason     string   `json:"reason"`
				ApprovedTx uint64   `json:"approved_tx"`
				Changed    []string `json:"changed"`
			} `json:"waiting_approval"`
			Params []struct {
				Name    string   `json:"name"`
				Default string   `json:"default"`
				Options []string `json:"options"`
			} `json:"params"`
		} `json:"tasks"`
	}
	if err := s.get(ctx, base+"/tasks", &d); err != nil {
		return "", err
	}
	if !d.Supported {
		return "El jig de esta instalación todavía no sabe de tareas.", nil
	}
	if len(d.Tasks) == 0 {
		return "El proyecto no declara tareas.", nil
	}
	t := newText(ctx, in.textInput)
	t.line("Tareas en la punta, @%d.", d.Tx)
	t.line("Se guardan: ejecuciones y registros %d días, archivos %d.", d.Retention.RunDays, d.Retention.FileDays)
	t.open()
	for _, x := range d.Tasks {
		may := "no la puedes lanzar"
		if x.CanRun {
			may = "la puedes lanzar"
		}
		t.line("- %s (%s): %s", t.inline(x.Name, 64), may, t.inline(x.Run, 400))
		if len(x.Secrets) > 0 {
			t.line("  usa secretos: la lanza una persona en la web")
		}
		if x.Warning != "" {
			t.line("  aviso: %s", t.inline(x.Warning, 600))
		}
		if len(x.Needs) > 0 {
			t.line("  antes tiene que salir bien en el mismo @N: %s", t.inline(strings.Join(x.Needs, ", "), 1200))
		}
		if x.Group != "" {
			then := "la segunda espera"
			if x.Replace {
				then = "la nueva sustituye a la que espera"
			}
			t.line("  una a la vez en el grupo %s: %s", t.inline(x.Group, 64), then)
		}
		if x.Problem != "" {
			t.line("  no se puede ejecutar: %s", t.inline(x.Problem, 200))
		}
		if w := x.Waiting; w != nil {
			t.line("  espera la aprobación de una persona (web, en Tareas): %s", t.inline(w.Reason, 400))
			if len(w.Changed) > 0 {
				t.line("  cambió: %s", t.inline(strings.Join(w.Changed, ", "), 1200))
			}
		}
		for _, p := range x.Params {
			t.line("  parámetro %s, por omisión «%s» %s", t.inline(p.Name, 64), t.inline(p.Default, 200), t.inline(strings.Join(p.Options, " | "), 400))
		}
	}
	t.close()
	t.line("Para lanzar una: run_task con task=su nombre; las ejecuciones, con task_runs.")
	return t.finish(), nil
}

type runTaskInput struct {
	Project string            `json:"project" jsonschema:"org/proyecto"`
	Task    string            `json:"task,omitempty" jsonschema:"la tarea que se lanza"`
	Params  map[string]string `json:"params,omitempty" jsonschema:"con task: valores de los parámetros que declara"`
	Repeat  string            `json:"repeat,omitempty" jsonschema:"en vez de task: la ejecución que se repite"`
	idemInput
}

type cancelTaskRunInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	ID      string `json:"id" jsonschema:"la ejecución que se cancela"`
}

// taskName es lo que admite un nombre de tarea: va dentro de la ruta.
var taskName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

func (s *session) runTask(ctx context.Context, in runTaskInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if (in.Task == "") == (in.Repeat == "") {
		return "", errors.New("va «task» o «repeat», uno de los dos")
	}
	var r taskRunOut
	if in.Repeat != "" {
		if _, err := uuid.Parse(in.Repeat); err != nil {
			return "", errors.New("«repeat» es el id de una ejecución")
		}
		if len(in.Params) > 0 {
			return "", errors.New("al repetir van los parámetros de entonces: no mandes «params»")
		}
		err = s.post(ctx, base+"/task-runs/"+in.Repeat+"/repeat", nil, &r)
	} else {
		if !taskName.MatchString(in.Task) {
			return "", errors.New("«task» es el nombre de una tarea, como lo da list_tasks")
		}
		err = s.post(ctx, base+"/tasks/"+in.Task+"/run", map[string]any{"params": in.Params}, &r)
	}
	if err != nil {
		return "", err
	}
	said := "Pedida la ejecución " + r.ID + " sobre @" + strconv.FormatUint(r.Tx, 10) + ". Espera a que acabe con wait_for for=task id=" + r.ID +
		"; su estado y su registro, con task_runs id=" + r.ID + "."
	if r.URL != "" {
		said += "\n" + oneLine(r.URL, 300)
	}
	return said + s.deshacer("cancel_task_run con id="+r.ID+" la para"), nil
}

func (s *session) cancelTaskRun(ctx context.Context, in cancelTaskRunInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if _, err := uuid.Parse(in.ID); err != nil {
		return "", errors.New("«id» es el de una ejecución")
	}
	if err := s.post(ctx, base+"/task-runs/"+in.ID+"/cancel", nil, nil); err != nil {
		return "", err
	}
	return s.dice("Cancelación pedida."), nil
}
