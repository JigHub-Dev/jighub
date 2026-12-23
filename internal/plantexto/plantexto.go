// Package plantexto lee un plan de tareas escrito como texto, una tarea por línea. Lo usan el formulario de la web y
// «jh issue plan»; quién puede crear el plan, sus topes y qué valores valen lo decide el servidor.
//
//	# Exportar a PDF                      el título del trabajo
//	> Desde la ficha de cada informe.     su descripción
//	[api] Endpoint | carpetas: internal/api | talla: mediana
//	Botón en la ficha | tras: api | etiquetas: mejora
//
// El nombre entre corchetes es opcional: sin él, la tarea se llama por su número, que es su puesto en la lista. Una barra que
// sea parte del texto se escribe \|.
package plantexto

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"jighub/internal/ajeno"
)

// Task es una línea de tarea. Line es su número de línea en el texto; BlockedBy, los ID de las que espera, ya resueltos.
type Task struct {
	Line      int
	ID        string
	Title     string
	Body      string
	Labels    []string
	BlockedBy []string
	Needs     []string
	Folders   []string
	Size      string
	Level     string
	Priority  string
}

// QueueKeys son los datos de la tarea que solo valen si entra en la cola de agentes.
func (t Task) QueueKeys() []string {
	var out []string
	for _, k := range []struct {
		name string
		set  bool
	}{{"prioridad", t.Priority != ""}, {"necesita", len(t.Needs) > 0}, {"carpetas", len(t.Folders) > 0}, {"talla", t.Size != ""}, {"nivel", t.Level != ""}} {
		if k.set {
			out = append(out, k.name)
		}
	}
	return out
}

// Plan es lo leído. Title y Body van vacíos si el texto no los dice.
type Plan struct {
	Title string
	Body  string
	Tasks []Task
}

// Problem es algo que no se entiende. Line es 0 cuando es del plan entero.
type Problem struct {
	Line int
	Msg  string
}

func (p Problem) String() string {
	if p.Line == 0 {
		return p.Msg
	}
	return "Línea " + strconv.Itoa(p.Line) + ": " + p.Msg
}

// keys son los datos que admite una línea de tarea.
var keys = []string{"tras", "etiquetas", "carpetas", "talla", "nivel", "prioridad", "necesita", "texto"}

// name es lo que vale como id de una tarea en un plan.
var name = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,39}$`)

// Parse lee el texto. Con problemas, el plan devuelto sirve para enseñarlo, no para crearlo.
// maxTasks y maxProblems son lo que se lee y lo que se apunta de un texto desmedido; un plan de verdad lleva muchas menos.
const maxTasks, maxProblems = 200, 100

func Parse(text string) (Plan, []Problem) {
	type leido struct {
		plan      Plan
		problemas []Problem
	}
	r, err := ajeno.Analizar(context.Background(), "plantexto", len(text), ajeno.Tope, ajeno.Plazo, func() (leido, error) {
		plan, problemas := parseHere(text)
		return leido{plan, problemas}, nil
	})
	if err != nil {
		return Plan{}, []Problem{{Line: 1, Msg: "no se pudo analizar el texto"}}
	}
	return r.plan, r.problemas
}

func parseHere(text string) (Plan, []Problem) {
	var plan Plan
	var problems []Problem
	bad := func(line int, format string, a ...any) {
		if len(problems) < maxProblems {
			problems = append(problems, Problem{Line: line, Msg: fmt.Sprintf(format, a...)})
		}
	}
	full := false
	var body []string
	var after [][]string // lo que dice «tras» cada tarea, como se escribió
	for i, raw := range strings.Split(strings.TrimPrefix(text, "\ufeff"), "\n") {
		n, line := i+1, strings.TrimSpace(raw)
		switch {
		case line == "":
		case line == "#" || strings.HasPrefix(line, "# "):
			if plan.Title != "" {
				bad(n, "el título del trabajo ya estaba: solo una línea empieza por «# »")
				continue
			}
			plan.Title = strings.TrimSpace(line[1:])
		case strings.HasPrefix(line, ">"):
			body = append(body, strings.TrimPrefix(line[1:], " "))
		case len(plan.Tasks) == maxTasks:
			if !full {
				full = true
				bad(n, "desde aquí no se lee: el plan tiene más de %d tareas", maxTasks)
			}
		default:
			t, refs := task(n, line, bad)
			plan.Tasks, after = append(plan.Tasks, t), append(after, refs)
		}
	}
	plan.Body = strings.TrimSpace(strings.Join(body, "\n"))
	if len(plan.Tasks) == 0 {
		bad(0, "Escribe las tareas, una por línea.")
		return plan, problems
	}

	known := map[string]bool{}
	for k := range plan.Tasks {
		t := &plan.Tasks[k]
		if t.ID == "" {
			t.ID = strconv.Itoa(k + 1)
		}
		if known[t.ID] {
			bad(t.Line, "el nombre «%s» está repetido (una tarea sin nombre se llama por su número)", t.ID)
		}
		known[t.ID] = true
	}
	for k, refs := range after {
		t := &plan.Tasks[k]
		for _, ref := range refs {
			id := ref
			if !known[id] {
				n, err := strconv.Atoi(ref)
				if err != nil || n < 1 || n > len(plan.Tasks) {
					bad(t.Line, "depende de «%s», que no está en el plan", ref)
					continue
				}
				id = plan.Tasks[n-1].ID
			}
			if id == t.ID {
				bad(t.Line, "depende de sí misma")
				continue
			}
			if !slices.Contains(t.BlockedBy, id) {
				t.BlockedBy = append(t.BlockedBy, id)
			}
		}
	}
	if lines := cycle(plan.Tasks); len(lines) > 0 {
		bad(0, "Hay un ciclo de dependencias: las tareas de las líneas %s se esperan entre sí.", strings.Join(lines, ", "))
	}
	slices.SortStableFunc(problems, func(a, b Problem) int { return a.Line - b.Line })
	return plan, problems
}

// task lee una línea de tarea y devuelve además lo que dice «tras».
func task(n int, line string, bad func(int, string, ...any)) (Task, []string) {
	t := Task{Line: n}
	// Pegar una lista de Markdown también vale: se quitan la viñeta y la casilla.
	for _, mark := range []string{"- ", "* "} {
		rest, ok := strings.CutPrefix(line, mark)
		if !ok {
			continue
		}
		line = strings.TrimSpace(rest)
		for _, box := range []string{"[ ] ", "[x] ", "[X] "} {
			if r, found := strings.CutPrefix(line, box); found {
				line = strings.TrimSpace(r)
				break
			}
		}
		break
	}
	parts := strings.Split(strings.ReplaceAll(strings.ReplaceAll(line, "\x00", ""), `\|`, "\x00"), "|")
	for i := range parts {
		parts[i] = strings.TrimSpace(strings.ReplaceAll(parts[i], "\x00", "|"))
	}
	head := parts[0]
	if rest, ok := strings.CutPrefix(head, "["); ok {
		id, title, closed := strings.Cut(rest, "]")
		if closed && name.MatchString(id) {
			t.ID, head = id, strings.TrimSpace(title)
		} else {
			bad(n, "el nombre entre corchetes lleva hasta 40 letras sin tilde, números, punto, guion o guion bajo, como [api]")
		}
	}
	if t.Title = head; t.Title == "" {
		bad(n, "falta el título de la tarea")
	}
	var after []string
	seen := map[string]bool{}
	for _, part := range parts[1:] {
		if part == "" {
			continue
		}
		key, value, ok := strings.Cut(part, ":")
		key, value = strings.ToLower(strings.TrimSpace(key)), strings.TrimSpace(value)
		if !ok || !slices.Contains(keys, key) {
			bad(n, "«%s» no es un dato de tarea: usa %s. Si la barra es parte del título, escríbela \\|", part, strings.Join(keys, ", "))
			continue
		}
		if value == "" {
			bad(n, "«%s:» no dice nada", key)
			continue
		}
		if seen[key] {
			bad(n, "«%s» está dos veces", key)
			continue
		}
		seen[key] = true
		switch key {
		case "tras":
			after = words(value)
		case "etiquetas":
			t.Labels = commas(value)
		case "carpetas":
			t.Folders = commas(value)
		case "necesita":
			t.Needs = words(value)
		case "talla":
			t.Size = strings.ToLower(value)
		case "nivel":
			t.Level = strings.ToLower(value)
		case "prioridad":
			t.Priority = strings.ToLower(value)
		case "texto":
			t.Body = value
		}
	}
	return t, after
}

// words parte por comas o espacios.
func words(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
}

// commas parte solo por comas: una etiqueta o una carpeta pueden llevar espacios.
func commas(s string) []string {
	var out []string
	for _, v := range strings.Split(s, ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// cycle son las líneas de las tareas que se esperan en redondo: se van quitando las que no esperan a ninguna de las que quedan
// y las que ninguna de las que quedan espera.
func cycle(tasks []Task) []string {
	at, in := map[string]int{}, make([]bool, len(tasks))
	for k, t := range tasks {
		at[t.ID], in[k] = k, true
	}
	for moved := true; moved; {
		moved = false
		needed := make([]bool, len(tasks))
		for k, t := range tasks {
			if !in[k] {
				continue
			}
			for _, b := range t.BlockedBy {
				needed[at[b]] = true
			}
		}
		for k, t := range tasks {
			if in[k] && (!needed[k] || !slices.ContainsFunc(t.BlockedBy, func(b string) bool { return in[at[b]] })) {
				in[k], moved = false, true
			}
		}
	}
	var out []string
	for k, t := range tasks {
		if in[k] {
			out = append(out, strconv.Itoa(t.Line))
		}
	}
	return out
}
