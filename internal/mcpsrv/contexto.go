package mcpsrv

// task_context: el paquete de contexto de una tarea. Es GET …/context.

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"jighub/internal/contexto"
)

type taskContextInput struct {
	Project string   `json:"project" jsonschema:"org/proyecto"`
	Task    string   `json:"task,omitempty" jsonschema:"la tarea en texto (hasta 2000 caracteres): el encargo o el issue, con sus nombres y rutas"`
	Issue   int      `json:"issue,omitempty" jsonschema:"número de un issue: su título y descripción valen de tarea, sin tener que leerlo y copiarlo"`
	Paths   []string `json:"paths,omitempty" jsonschema:"archivos o carpetas que ya sabes que importan (hasta 20); hace falta task, issue o paths"`
	Max     int      `json:"max_bytes,omitempty" jsonschema:"tamaño máximo, de 2000 a 60000; sin él, 12000"`
	Ref     any      `json:"ref,omitempty" jsonschema:"@N o marcador (verde, v1.0); sin él, la punta"`
	textInput
}

func (s *session) taskContext(ctx context.Context, in taskContextInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	q := pathsQuery(in.Paths)
	task := strings.TrimSpace(in.Task)
	if task == "" && in.Issue <= 0 && len(q) == 0 {
		return "", errors.New("falta «task» (la tarea en texto), «issue» o «paths» (lo que vas a tocar)")
	}
	if task != "" {
		q.Set("q", clipQuery(task, 2000))
	}
	if in.Issue > 0 {
		q.Set("issue", strconv.Itoa(in.Issue))
	}
	if in.Max != 0 {
		q.Set("max_bytes", strconv.Itoa(in.Max))
	}
	ref, err := refArg(in.Ref)
	if err != nil {
		return "", err
	}
	if ref != "" {
		q.Set("ref", ref)
	}
	var d contexto.Pack
	if err := s.get(ctx, base+"/context?"+q.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	writePack(t, &d)
	return t.finish(), nil
}

// clipQuery recorta la tarea a lo que cabe en la dirección: la API no acepta consultas de más de 4 KiB, y con tildes y
// saltos de línea 2000 caracteres pueden pasarlo.
func clipQuery(s string, limit int) string {
	s = clipRunes(s, limit)
	for len(url.QueryEscape(s)) > 2500 {
		s = clipRunes(s, utf8.RuneCountInString(s)*9/10)
	}
	return s
}

// clipRunes deja como mucho limit caracteres, sin partir ninguno.
func clipRunes(s string, limit int) string {
	n := 0
	for i := range s {
		if n == limit {
			return s[:i]
		}
		n++
	}
	return s
}

func writePack(t *text, d *contexto.Pack) {
	if len(d.Files) == 0 {
		t.line("En @%d no salió ningún archivo: di rutas en «paths» o nombra en «task» funciones, tipos o archivos tal como se llaman.", d.Tx)
	} else {
		t.line("Contexto en @%d. Para leer un archivo, read_file.", d.Tx)
	}
	t.open()
	for _, f := range d.Files {
		t.line("")
		t.line("## %s  (%s)", t.path(f.Path), t.inline(strings.Join(f.Why, "; "), 300))
		if c := f.LastChange; c != nil {
			t.line("último: @%d %s: %s", c.Tx, t.inline(c.Junto(c.Agent), 200), t.inline(c.Motive, 200))
		}
		for _, c := range f.History {
			t.line("antes: @%d %s: %s", c.Tx, t.inline(c.Junto(c.Agent), 200), t.inline(c.Motive, 200))
		}
		if len(f.Owners) > 0 {
			t.line("responsables: %s", t.inline(strings.Join(f.Owners, " "), 300))
		}
		if len(f.Zones) > 0 {
			t.line("zona protegida: %s", t.inline(strings.Join(f.Zones, ", "), 200))
		}
		for _, x := range f.Definitions {
			sig := x.Sig
			if sig == "" {
				sig = x.Kind + " " + x.Name
			}
			mark := " "
			if x.Match {
				mark = "*"
			}
			t.line("%s%d: %s", mark, x.Line, t.inline(sig, 200))
		}
		if f.MoreDefinitions > 0 {
			t.line(" (+%d definiciones; file_outline)", f.MoreDefinitions)
		}
		for _, x := range f.Snippets {
			t.line("--- %s, líneas %d-%d", t.inline(x.Name, 80), x.From, x.To)
			t.code(x.Text, len(x.Text))
		}
	}
	if len(d.Files) > 0 {
		t.line("")
	}
	for _, x := range d.Tests {
		t.line("prueba: %s (%s)", t.path(x.Path), t.inline(x.Why, 20))
	}
	for _, p := range d.Untested {
		t.line("sin pruebas halladas: %s", t.path(p))
	}
	for _, x := range d.Related {
		t.line("cambia junto: %s (con %s: %d de %d)", t.path(x.Path), t.path(x.With), x.Together, x.Of)
	}
	for _, p := range d.Guides {
		t.line("guía: %s", t.path(p))
	}
	for _, x := range d.InProgress {
		what := "lo tiene sin entrar"
		if x.Intent {
			what = "avisó que lo va a tocar"
		}
		t.line("OJO: %s %s: %s  %s", t.inline(x.Agent, 80), what, t.path(x.Path), t.inline(x.Task, 200))
	}
	for _, x := range d.Notes {
		t.line("nota de %s sobre %s: %s", t.inline(x.By, 80), t.path(x.Path), t.inline(x.Text, 400))
	}
	for _, p := range d.Omitted {
		t.line("no cupo: %s", t.path(p))
	}
	for _, p := range d.Missing {
		t.line("no existe en este @N: %s", t.path(p))
	}
	t.close()
	if d.Truncated {
		t.line("Se recortó para caber: con max_bytes mayor o menos paths va más.")
	}
	if len(d.Partial) > 0 {
		t.line("No se pudo mirar entero: %s.", t.inline(strings.Join(d.Partial, ", "), 200))
	}
	if d.Limited {
		t.line("No eres miembro: no van las notas ni quién está en cada archivo.")
	}
}
