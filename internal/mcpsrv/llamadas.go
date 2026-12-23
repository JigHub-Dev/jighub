package mcpsrv

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"jighub/internal/md"
)

// La jerarquía de llamadas y la lectura de una sola función, por la misma API que usa cualquiera (/symbols/calls y
// /symbols/source): valen sus permisos y topes.

type symbolCallsInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Name    string `json:"name" jsonschema:"el nombre de la función"`
	Path    string `json:"path,omitempty" jsonschema:"el archivo donde está definida, si hay varias"`
	Line    int    `json:"line,omitempty" jsonschema:"con path, su línea"`
	Callees bool   `json:"callees,omitempty" jsonschema:"true: a qué llama; sin él, quién la llama"`
	Change  uint64 `json:"change,omitempty" jsonschema:"mirar el código de @N; sin él, la punta del tronco"`
	Trunk   string `json:"trunk,omitempty" jsonschema:"mirar un tronco de versión; sin él, principal"`
	textInput
}

type readSymbolInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Path    string `json:"path" jsonschema:"ruta del archivo"`
	Name    string `json:"name" jsonschema:"la función o el tipo, con o sin «Tipo.» delante"`
	Line    int    `json:"line,omitempty" jsonschema:"si el nombre se repite, la de esa línea"`
	Change  uint64 `json:"change,omitempty" jsonschema:"mirar el archivo en @N; sin él, la punta del tronco"`
	Trunk   string `json:"trunk,omitempty" jsonschema:"mirar un tronco de versión; sin él, principal"`
	textInput
}

func (s *session) symbolCalls(ctx context.Context, in symbolCallsInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return "", errors.New("falta «name», el nombre de la función")
	}
	q := url.Values{"name": {name}}
	if in.Path != "" {
		q.Set("path", in.Path)
	}
	if in.Line > 0 {
		q.Set("line", strconv.Itoa(in.Line))
	}
	if in.Callees {
		q.Set("direction", "callees")
	}
	if in.Change > 0 {
		q.Set("ref", strconv.FormatUint(in.Change, 10))
	}
	trunkQuery(q, in.Trunk)
	type call struct {
		symbolItem
		Others    []symbolItem `json:"others"`
		Certainty string       `json:"certainty"`
		Why       string       `json:"why"`
		Count     int          `json:"count"`
		Sites     []struct {
			Line int    `json:"line"`
			Text string `json:"text"`
		} `json:"sites"`
	}
	var d struct {
		Tx         uint64       `json:"tx"`
		Symbol     *symbolItem  `json:"symbol"`
		Candidates []symbolItem `json:"candidates"`
		Calls      []call       `json:"calls"`
		Outside    []string     `json:"outside"`
		More       bool         `json:"more"`
		Partial    bool         `json:"partial"`
		Index      symbolCover  `json:"index"`
		Incomplete bool         `json:"incomplete"`
	}
	if err := s.get(ctx, base+"/symbols/calls?"+q.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.onTrunk(in.Trunk)
	if len(d.Candidates) == 0 {
		t.line("Ninguna función se llama así en @%d. Para buscar por parte del nombre, search_symbols.", d.Tx)
		d.Index.warn(t, d.Incomplete)
		return t.finish(), nil
	}
	t.open()
	if d.Symbol == nil {
		t.line("Hay %d definiciones con ese nombre; di cuál con path y line:", len(d.Candidates))
		for _, c := range d.Candidates {
			t.symbolLine(c, true)
		}
	} else {
		t.symbolLine(*d.Symbol, true)
	}
	switch {
	case len(d.Calls) == 0 && in.Callees:
		if d.Symbol != nil {
			t.line("No llama a nada definido en el proyecto (@%d).", d.Tx)
		}
	case len(d.Calls) == 0:
		t.line("No se ve quién la llama en @%d. Pasarla como valor no cuenta: find_symbol enseña todos sus usos.", d.Tx)
	case in.Callees:
		t.line("Llama a (en orden; las líneas son de la función preguntada):")
	default:
		t.line("La llaman:")
	}
	for _, c := range d.Calls {
		mark := ""
		if c.Certainty != "sure" {
			mark = "posible: "
		}
		if c.Name == "" {
			t.line("- %s%s, fuera de una función", mark, t.path(c.Path))
		} else {
			t.line("- %s%s", mark, t.callName(c.symbolItem))
		}
		if c.Why != "" {
			t.line("  (%s)", t.inline(c.Why, 200))
		}
		for _, o := range c.Others {
			t.line("  o %s", t.callName(o))
		}
		for _, x := range c.Sites {
			t.line("  %d: %s", x.Line, t.inline(x.Text, 160))
		}
		if c.Count > len(c.Sites) {
			t.line("  (%d llamadas en total)", c.Count)
		}
	}
	if len(d.Outside) > 0 {
		t.line("Sin definición en el proyecto: %s", t.inline(strings.Join(d.Outside, ", "), 600))
	}
	t.close()
	if d.More {
		t.line("(hay más de lo que se miró: la lista no está completa)")
	}
	if d.Partial {
		t.line("Algún archivo no se pudo leer a tiempo: vuelve a preguntar.")
	}
	if len(d.Calls) > 0 {
		t.line("Para seguir un nivel, symbol_calls con el name, path y line de la entrada; para leerla, read_symbol.")
	}
	d.Index.warn(t, d.Incomplete)
	return t.finish(), nil
}

// source es un trozo de código con su sangría tal cual, también la de la primera línea.
func (t *text) source(s string) {
	if !t.raw {
		clean, removed := md.CopyableText(s)
		s, t.removed = clean, t.removed || removed
	}
	for l := range strings.SplitSeq(s, "\n") {
		t.line("  %s", l)
	}
}

// callName es `archivo:línea tipo Ámbito.nombre`.
func (t *text) callName(s symbolItem) string {
	name := s.Name
	if s.Scope != "" {
		name = s.Scope + "." + name
	}
	return t.path(s.Path) + ":" + strconv.Itoa(s.Line) + " " + s.Kind + " " + t.inline(name, 200)
}

func (s *session) readSymbol(ctx context.Context, in readSymbolInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if in.Path == "" || strings.TrimSpace(in.Name) == "" {
		return "", errors.New("faltan «path», la ruta del archivo, y «name», la función o el tipo")
	}
	q := url.Values{"path": {in.Path}, "name": {strings.TrimSpace(in.Name)}}
	if in.Line > 0 {
		q.Set("line", strconv.Itoa(in.Line))
	}
	if in.Change > 0 {
		q.Set("ref", strconv.FormatUint(in.Change, 10))
	}
	trunkQuery(q, in.Trunk)
	var d struct {
		Path    string `json:"path"`
		Tx      uint64 `json:"tx"`
		Matches []struct {
			StartLine int    `json:"start_line"`
			EndLine   int    `json:"end_line"`
			Text      string `json:"text"`
			Truncated bool   `json:"truncated"`
		} `json:"matches"`
		More bool `json:"more"`
	}
	if err := s.get(ctx, base+"/symbols/source?"+q.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.onTrunk(in.Trunk)
	t.open()
	for _, m := range d.Matches {
		t.line("%s líneas %d-%d en @%d:", t.path(d.Path), m.StartLine, m.EndLine, d.Tx)
		t.source(m.Text)
		if m.Truncated {
			t.line("(cortado: el resto, con read_file y offset)")
		}
	}
	t.close()
	if d.More {
		t.line("(hay más definiciones con ese nombre: acota con «Tipo.» o line)")
	}
	return t.finish(), nil
}
