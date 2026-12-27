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
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"jighub/internal/ajeno"
	"jighub/internal/idioma"
	"jighub/internal/textos"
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

// QueueKeys son los datos de la tarea que solo valen si entra en la cola de agentes. Los demás (necesita, carpetas, talla y
// nivel) quedan apuntados para cuando entre.
func (t Task) QueueKeys() []string {
	if t.Priority == "" {
		return nil
	}
	return []string{"prioridad"}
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
	// en es Msg en inglés; vacío en los problemas que arma quien llama, que ya vienen en su idioma.
	en string
}

// enEspanol e enIngles escriben cada problema en sus dos idiomas al leerlo.
var (
	enEspanol = idioma.Con(context.Background(), string(idioma.ES))
	enIngles  = idioma.Con(context.Background(), string(idioma.EN))
)

func problema(line int, say func(context.Context) string) Problem {
	return Problem{Line: line, Msg: say(enEspanol), en: say(enIngles)}
}

func (p Problem) String() string { return p.Decir(enEspanol) }

// Decir es String en el idioma de ctx.
func (p Problem) Decir(ctx context.Context) string {
	msg := p.Msg
	if p.en != "" && idioma.Actual(ctx) == idioma.EN {
		msg = p.en
	}
	if p.Line == 0 {
		return msg
	}
	return textos.CuentasDatosPlanLinea.T(ctx, p.Line, msg)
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
		return Plan{}, []Problem{problema(1, textos.CuentasDatosPlanNoAnalizado.T)}
	}
	return r.plan, r.problemas
}

func parseHere(text string) (Plan, []Problem) {
	var plan Plan
	var problems []Problem
	bad := func(line int, say func(context.Context) string) {
		if len(problems) < maxProblems {
			problems = append(problems, problema(line, say))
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
				bad(n, textos.CuentasDatosPlanTituloRepetido.T)
				continue
			}
			plan.Title = strings.TrimSpace(line[1:])
		case strings.HasPrefix(line, ">"):
			body = append(body, strings.TrimPrefix(line[1:], " "))
		case len(plan.Tasks) == maxTasks:
			if !full {
				full = true
				bad(n, func(ctx context.Context) string { return textos.CuentasDatosPlanDemasiadas.T(ctx, maxTasks) })
			}
		default:
			t, refs := task(n, line, bad)
			plan.Tasks, after = append(plan.Tasks, t), append(after, refs)
		}
	}
	plan.Body = strings.TrimSpace(strings.Join(body, "\n"))
	if len(plan.Tasks) == 0 {
		bad(0, textos.CuentasDatosPlanEscribe.T)
		return plan, problems
	}

	known := map[string]bool{}
	for k := range plan.Tasks {
		t := &plan.Tasks[k]
		if t.ID == "" {
			t.ID = strconv.Itoa(k + 1)
		}
		if known[t.ID] {
			bad(t.Line, func(ctx context.Context) string { return textos.CuentasDatosPlanRepetido.T(ctx, t.ID) })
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
					bad(t.Line, func(ctx context.Context) string { return textos.CuentasDatosPlanNoEsta.T(ctx, ref) })
					continue
				}
				id = plan.Tasks[n-1].ID
			}
			if id == t.ID {
				bad(t.Line, textos.CuentasDatosPlanDeSiMisma.T)
				continue
			}
			if !slices.Contains(t.BlockedBy, id) {
				t.BlockedBy = append(t.BlockedBy, id)
			}
		}
	}
	if lines := cycle(plan.Tasks); len(lines) > 0 {
		bad(0, func(ctx context.Context) string {
			return textos.CuentasDatosPlanCiclo.T(ctx, strings.Join(lines, ", "))
		})
	}
	slices.SortStableFunc(problems, func(a, b Problem) int { return a.Line - b.Line })
	return plan, problems
}

// task lee una línea de tarea y devuelve además lo que dice «tras».
func task(n int, line string, bad func(int, func(context.Context) string)) (Task, []string) {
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
			bad(n, textos.CuentasDatosPlanNombre.T)
		}
	}
	if t.Title = head; t.Title == "" {
		bad(n, textos.CuentasDatosPlanSinTitulo.T)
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
			bad(n, func(ctx context.Context) string {
				return textos.CuentasDatosPlanNoEsDato.T(ctx, part, strings.Join(keys, ", "))
			})
			continue
		}
		if value == "" {
			bad(n, func(ctx context.Context) string { return textos.CuentasDatosPlanDatoVacio.T(ctx, key) })
			continue
		}
		if seen[key] {
			bad(n, func(ctx context.Context) string { return textos.CuentasDatosPlanDosVeces.T(ctx, key) })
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
