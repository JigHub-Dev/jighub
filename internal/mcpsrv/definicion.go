package mcpsrv

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
)

// external_definition: de un nombre escrito en un archivo, su definición en otro proyecto. Es GET /api/v1/search/definition:
// qué proyectos se miran lo decide ella con el alcance del token. Aquí solo se pasa a texto.

type externalDefinitionInput struct {
	Project string `json:"project" jsonschema:"org/proyecto del archivo en el que ves el nombre"`
	Path    string `json:"path" jsonschema:"ese archivo"`
	Name    string `json:"name" jsonschema:"el identificador, tal como está escrito ahí"`
	Line    int    `json:"line,omitempty" jsonschema:"la línea en la que lo ves: descarta lo que no tiene que ver con ella"`
	Change  uint64 `json:"change,omitempty" jsonschema:"mirar el archivo en @N; sin él, la punta del tronco"`
	Org     string `json:"org,omitempty" jsonschema:"mirar solo los proyectos de esta organización"`
	In      string `json:"in,omitempty" jsonschema:"mirar solo este otro proyecto (org/proyecto)"`
	After   string `json:"after,omitempty" jsonschema:"cursor de la respuesta anterior"`
	textInput
}

func (s *session) externalDefinition(ctx context.Context, in externalDefinitionInput) (string, error) {
	if _, err := projectPath(in.Project); err != nil {
		return "", err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || in.Path == "" {
		return "", errors.New("faltan «path», el archivo, y «name», el nombre escrito en él")
	}
	q := url.Values{"project": {strings.TrimSpace(in.Project)}, "path": {in.Path}, "name": {name}}
	if in.Line > 0 {
		q.Set("line", strconv.Itoa(in.Line))
	}
	if in.Change > 0 {
		q.Set("ref", strconv.FormatUint(in.Change, 10))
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
		Note        string `json:"note"`
		Definitions []struct {
			Org        string            `json:"org"`
			Project    string            `json:"project"`
			Tx         uint64            `json:"tx"`
			Name       string            `json:"name"`
			Kind       string            `json:"kind"`
			Path       string            `json:"path"`
			Line       int               `json:"line"`
			Scope      string            `json:"scope"`
			Sig        string            `json:"sig"`
			Package    string            `json:"package"`
			Certainty  string            `json:"certainty"`
			Why        []string          `json:"why"`
			Imports    []useLine         `json:"imports"`
			LastChange *symbolLastChange `json:"last_change"`
		} `json:"definitions"`
		Unsearched []struct {
			Org     string `json:"org"`
			Project string `json:"project"`
			Reason  string `json:"reason"`
		} `json:"unsearched"`
		Searched int    `json:"searched"`
		Stopped  string `json:"stopped"`
		Next     string `json:"next"`
	}
	if err := s.get(ctx, "/api/v1/search/definition?"+q.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if d.Note != "" {
		t.line("No se buscó. %s", d.Note)
		return t.finish(), nil
	}
	switch {
	case len(d.Definitions) > 0:
		t.line("%d definiciones en otros proyectos que el archivo importa (%d mirados):", len(d.Definitions), d.Searched)
	case d.Next == "" && d.Stopped == "" && len(d.Unsearched) == 0:
		t.line("Ningún otro proyecto a tu alcance define lo que el archivo importa con ese nombre. Se miraron %d.", d.Searched)
	default:
		t.line("No se encontró en lo que se miró (%d proyectos); no se miró todo.", d.Searched)
	}
	for _, x := range d.Definitions {
		certainty := "SEGURO"
		if x.Certainty != "sure" {
			certainty = "posible"
		}
		t.line("\n%s/%s @%d: %s", x.Org, x.Project, x.Tx, certainty)
		t.open()
		t.symbolLine(symbolItem{Name: x.Name, Kind: x.Kind, Path: x.Path, Line: x.Line, Scope: x.Scope, Sig: x.Sig}, true)
		if x.Package != "" {
			t.line("  se importa como %s", t.inline(x.Package, 200))
		}
		if len(x.Why) > 0 {
			t.line("  posible porque %s", t.inline(strings.Join(x.Why, "; "), 300))
		}
		for _, l := range x.Imports {
			t.line("  tu archivo, línea %d: %s", l.Line, clip(t.path(l.Text), searchLine))
		}
		if c := x.LastChange; c != nil {
			who := t.inline(c.Junto(c.Agent), 200)
			if c.Human != "" && c.Human != c.Agent {
				who += " (de " + t.inline(c.Human, 80) + ")"
			}
			t.line("  último cambio @%d por %s: %s", c.Tx, who, t.inline(c.Motive, 300))
		}
		t.close()
	}
	if len(d.Definitions) > 0 {
		t.line("\nPara ver quién la usa: symbol_uses con su project, name y path.")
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
		t.line("\nNo se llegó a todos los proyectos: se llegó al máximo de la búsqueda.")
	}
	if d.Next != "" {
		t.line("\nQuedan proyectos: repite la llamada con after=%q.", d.Next)
	}
	return t.finish(), nil
}
