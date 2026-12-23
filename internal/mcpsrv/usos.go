package mcpsrv

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
)

// symbol_uses: quién usa una función o un tipo desde otros proyectos. Es GET /api/v1/search/uses: qué proyectos se miran lo
// decide ella con el alcance del token, y gasta el hueco, la memoria y la cuota de una búsqueda. Aquí solo se pasa a texto.

type symbolUsesInput struct {
	Project string `json:"project" jsonschema:"org/proyecto donde se define"`
	Name    string `json:"name" jsonschema:"el identificador, p. ej. ParseRange"`
	Path    string `json:"path,omitempty" jsonschema:"el archivo donde se define; hace falta si hay varias definiciones"`
	Line    int    `json:"line,omitempty" jsonschema:"la línea de la definición, si en el archivo hay más de una"`
	Org     string `json:"org,omitempty" jsonschema:"mirar solo los proyectos de esta organización"`
	In      string `json:"in,omitempty" jsonschema:"mirar solo este otro proyecto (org/proyecto)"`
	After   string `json:"after,omitempty" jsonschema:"cursor de la respuesta anterior"`
	textInput
}

type useLine struct {
	Line int    `json:"line"`
	Text string `json:"text"`
}

func (s *session) symbolUses(ctx context.Context, in symbolUsesInput) (string, error) {
	if _, err := projectPath(in.Project); err != nil {
		return "", err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return "", errors.New("falta «name», el nombre que buscas")
	}
	q := url.Values{"project": {strings.TrimSpace(in.Project)}, "name": {name}}
	if in.Path != "" {
		q.Set("path", in.Path)
	}
	if in.Line > 0 {
		q.Set("line", strconv.Itoa(in.Line))
	}
	if in.Org != "" {
		q.Set("org", strings.TrimSpace(in.Org))
	}
	if in.In != "" {
		q.Set("in", strings.TrimSpace(in.In))
	}
	if in.After != "" {
		q.Set("after", in.After)
	}
	var d struct {
		Symbol struct {
			Path    string `json:"path"`
			Line    int    `json:"line"`
			Tx      uint64 `json:"tx"`
			Package string `json:"package"`
		} `json:"symbol"`
		Note     string `json:"note"`
		Projects []struct {
			Org     string `json:"org"`
			Project string `json:"project"`
			Tx      uint64 `json:"tx"`
			Files   []struct {
				Path      string    `json:"path"`
				Certainty string    `json:"certainty"`
				Why       []string  `json:"why"`
				Imports   []useLine `json:"imports"`
				Lines     []useLine `json:"lines"`
				Count     int       `json:"count"`
			} `json:"files"`
			MoreFiles int  `json:"more_files"`
			Partial   bool `json:"partial"`
			Pending   int  `json:"pending"`
		} `json:"projects"`
		Unsearched []struct {
			Org     string `json:"org"`
			Project string `json:"project"`
			Reason  string `json:"reason"`
		} `json:"unsearched"`
		Searched int    `json:"searched"`
		Stopped  string `json:"stopped"`
		Next     string `json:"next"`
	}
	if err := s.get(ctx, "/api/v1/search/uses?"+q.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if d.Note != "" {
		t.line("No se buscó. %s", d.Note)
		return t.finish(), nil
	}
	// Rutas, módulos y código son texto ajeno.
	t.open()
	t.line("Definido en %s:%d (@%d). Se importa: %s", t.path(d.Symbol.Path), d.Symbol.Line, d.Symbol.Tx, t.inline(d.Symbol.Package, 200))
	t.close()
	complete := d.Next == "" && d.Stopped == "" && len(d.Unsearched) == 0
	for _, p := range d.Projects {
		complete = complete && !p.Partial && p.Pending == 0
	}
	switch {
	case len(d.Projects) == 0 && complete:
		t.line("Ningún otro proyecto a tu alcance lo importa. Se miraron %d.", d.Searched)
	case len(d.Projects) == 0:
		t.line("Sin usos en lo que se miró (%d proyectos); no se miró todo.", d.Searched)
	default:
		t.line("Lo usan %d de los %d proyectos mirados.", len(d.Projects), d.Searched)
	}
	next := d.Next
	for i, p := range d.Projects {
		if i > 0 && t.b.Len() >= searchOutput {
			next = d.Projects[i-1].Org + "/" + d.Projects[i-1].Project
			t.line("\nPor el tamaño de la respuesta faltan por enseñar %d proyectos con usos.", len(d.Projects)-i)
			break
		}
		t.line("\n%s/%s @%d", p.Org, p.Project, p.Tx)
		t.open()
		for _, f := range p.Files {
			head := t.path(f.Path) + ": " + strconv.Itoa(f.Count) + " uso(s), "
			if f.Certainty == "sure" {
				head += "SEGURO"
			} else {
				head += "posible (" + t.inline(strings.Join(f.Why, "; "), 300) + ")"
			}
			t.line("%s", head)
			for _, l := range f.Imports {
				t.line("  importa %d: %s", l.Line, clip(t.path(l.Text), searchLine))
			}
			for _, l := range f.Lines {
				t.line("  %d: %s", l.Line, clip(t.path(l.Text), searchLine))
			}
		}
		t.close()
		if p.MoreFiles > 0 {
			t.line("(%d archivos más con usos)", p.MoreFiles)
		}
		if p.Partial {
			t.line("(no se miraron todos sus archivos)")
		}
		if p.Pending > 0 {
			t.line("(%d archivos aún sin indexar)", p.Pending)
		}
	}
	if len(d.Unsearched) > 0 {
		t.line("\nSin mirar:")
		for _, x := range d.Unsearched {
			t.line("- %s/%s: %s", x.Org, x.Project, x.Reason)
		}
	}
	switch d.Stopped {
	case "time":
		t.line("\nNo se llegó a todos los proyectos: se acabó el tiempo.")
	case "files":
		t.line("\nNo se llegó a todos los proyectos: se leyó el máximo de archivos.")
	}
	if next != "" {
		t.line("\nQuedan proyectos: repite la llamada con after=%q.", next)
	}
	return t.finish(), nil
}
