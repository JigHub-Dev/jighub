package mcpsrv

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/firmado"
)

// Moverse por el código sin leer archivos enteros: dónde está definido un nombre, quién lo cambió y por qué, dónde se usa, y
// el esquema de un archivo. Es la misma API que usa cualquiera (/symbols), así que valen sus permisos y topes.

type findSymbolInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Name    string `json:"name" jsonschema:"el identificador, p. ej. ParseRange; si no hay ninguno exacto se enseñan los que lo contienen"`
	Path    string `json:"path,omitempty" jsonschema:"el archivo desde el que preguntas: ordena por cercanía"`
	Line    int    `json:"line,omitempty" jsonschema:"con path, la línea en la que está el nombre: un método sobre un valor de tipo conocido va primero"`
	Change  uint64 `json:"change,omitempty" jsonschema:"mirar el código de @N; sin él, la punta del tronco"`
	NoUses  bool   `json:"no_uses,omitempty" jsonschema:"true: solo las definiciones"`
	Trunk   string `json:"trunk,omitempty" jsonschema:"mirar un tronco de versión; sin él, principal"`
	textInput
}

type fileOutlineInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Path    string `json:"path" jsonschema:"ruta del archivo"`
	Change  uint64 `json:"change,omitempty" jsonschema:"mirar el archivo en @N; sin él, la punta del tronco"`
	Trunk   string `json:"trunk,omitempty" jsonschema:"mirar un tronco de versión; sin él, principal"`
	textInput
	restInput // corte.go
}

type searchSymbolsInput struct {
	Project string `json:"project,omitempty" jsonschema:"org/proyecto; sin él, todos los proyectos que puedes leer (para saber en cuál está algo)"`
	Org     string `json:"org,omitempty" jsonschema:"sin project: solo los de esta organización"`
	After   string `json:"after,omitempty" jsonschema:"sin project: cursor de la respuesta anterior"`
	Query   string `json:"query" jsonschema:"el nombre o parte de él, de 1 a 100 caracteres"`
	Kind    string `json:"kind,omitempty" jsonschema:"solo de un tipo: func, method, type, struct, interface, class, enum, trait, const, var, module, macro o templ"`
	Lang    string `json:"lang,omitempty" jsonschema:"solo de un lenguaje: go, typescript, javascript, python, rust, c, cpp, csharp, java, kotlin, swift, ruby, php, shell o templ"`
	Prefix  bool   `json:"prefix,omitempty" jsonschema:"true: solo los que empiezan así (sin él, los que lo contienen)"`
	Limit   int    `json:"limit,omitempty" jsonschema:"cuántos como mucho, de 1 a 100; sin él, 100"`
	Change  uint64 `json:"change,omitempty" jsonschema:"mirar el código de @N; sin él, la punta del tronco"`
	Trunk   string `json:"trunk,omitempty" jsonschema:"mirar un tronco de versión; sin él, principal"`
	textInput
}

func registerSymbolSearch(srv *mcp.Server, s *session) {
	add(srv, "search_symbols", "Buscar símbolos", "Definiciones cuyo nombre contiene un texto, en un proyecto o, sin project, en todos los que puedes leer. Un nombre exacto, con usos e historia: find_symbol.", true, s.searchSymbols)
}

func (s *session) searchSymbols(ctx context.Context, in searchSymbolsInput) (string, error) {
	query := strings.TrimSpace(in.Query)
	if query == "" {
		return "", errors.New("falta «query», el nombre o parte de él")
	}
	if strings.TrimSpace(in.Project) == "" {
		return s.searchSymbolsEverywhere(ctx, query, in) // simbolos_global.go
	}
	if in.Org != "" || in.After != "" {
		return "", errors.New("org y after van sin project")
	}
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	q := url.Values{"q": {query}}
	if in.Kind != "" {
		q.Set("kind", in.Kind)
	}
	if in.Lang != "" {
		q.Set("lang", in.Lang)
	}
	if in.Prefix {
		q.Set("match", "prefix")
	}
	if in.Limit > 0 {
		q.Set("limit", strconv.Itoa(in.Limit))
	}
	if in.Change > 0 {
		q.Set("ref", strconv.FormatUint(in.Change, 10))
	}
	trunkQuery(q, in.Trunk)
	var d struct {
		Tx         uint64       `json:"tx"`
		Symbols    []symbolItem `json:"symbols"`
		More       bool         `json:"more"`
		Index      symbolCover  `json:"index"`
		Incomplete bool         `json:"incomplete"`
	}
	if err := s.get(ctx, base+"/symbols?"+q.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.onTrunk(in.Trunk)
	if len(d.Symbols) == 0 {
		t.line("Ninguna definición coincide en @%d.", d.Tx)
	} else {
		t.line("%d definiciones en @%d (archivo:línea, tipo, nombre):", len(d.Symbols), d.Tx)
		t.open()
		for _, sy := range d.Symbols {
			t.symbolLine(sy, true)
		}
		t.close()
		if d.More {
			t.line("(hay más: afina el texto o filtra con kind o lang)")
		}
	}
	d.Index.warn(t, d.Incomplete)
	return t.finish(), nil
}

type symbolItem struct {
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Path  string `json:"path"`
	Line  int    `json:"line"`
	Scope string `json:"scope"`
	Sig   string `json:"sig"`
}

type symbolLastChange struct {
	Tx        uint64 `json:"tx"`
	Agent     string `json:"agent"`
	Human     string `json:"human"`
	Motive    string `json:"motive"`
	WholeFile bool   `json:"whole_file"`
	firmado.Otros
}

type symbolCover struct {
	Pending   int `json:"pending"`
	Over      int `json:"over"`
	Skipped   int `json:"skipped"`
	Truncated int `json:"truncated"`
}

// warn dice lo que el índice no tiene: sin esto, «no hay más» podría no ser verdad.
func (c symbolCover) warn(t *text, incomplete bool) {
	var parts []string
	for _, p := range []struct {
		n    int
		what string
	}{{c.Pending, "sin indexar todavía"}, {c.Over, "fuera por el tope del proyecto"}, {c.Skipped, "que no se indexan (grandes, generados o ilegibles)"}, {c.Truncated, "indexados solo en parte"}} {
		if p.n > 0 {
			parts = append(parts, strconv.Itoa(p.n)+" "+p.what)
		}
	}
	if len(parts) > 0 {
		t.line("Ojo, archivos %s: puede faltar algo.", strings.Join(parts, "; "))
	}
	if incomplete {
		t.line("El índice todavía no llega a este @N; vuelve a preguntar en unos segundos.")
	}
}

// trunkQuery pide a la API el tronco de versión que se mira.
func trunkQuery(q url.Values, trunk string) {
	if v := strings.TrimSpace(trunk); v != "" {
		q.Set("trunk", v)
	}
}

// onTrunk dice de qué tronco son los @N que siguen.
func (t *text) onTrunk(trunk string) {
	if v := strings.TrimSpace(trunk); v != "" {
		t.line("En el tronco %s (sus @N son de ese tronco):", t.inline(v, 64))
	}
}

func (t *text) symbolLine(s symbolItem, withPath bool) {
	name := s.Name
	if s.Scope != "" {
		name = s.Scope + "." + name
	}
	where := strconv.Itoa(s.Line)
	if withPath {
		where = t.path(s.Path) + ":" + where
	}
	line := where + " " + s.Kind + " " + t.inline(name, 200)
	if s.Sig != "" {
		line += "  |  " + t.inline(s.Sig, 200)
	}
	t.line("- %s", line)
}

func (s *session) findSymbol(ctx context.Context, in findSymbolInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return "", errors.New("falta «name», el nombre que buscas")
	}
	q := url.Values{"name": {name}}
	if in.Path != "" {
		q.Set("path", in.Path)
	}
	if in.Line > 0 {
		q.Set("line", strconv.Itoa(in.Line))
	}
	if in.Change > 0 {
		q.Set("ref", strconv.FormatUint(in.Change, 10))
	}
	if in.NoUses {
		q.Set("references", "false")
	}
	trunkQuery(q, in.Trunk)
	var d struct {
		Tx         uint64 `json:"tx"`
		Candidates []struct {
			symbolItem
			Match      string            `json:"match"`
			LastChange *symbolLastChange `json:"last_change"`
		} `json:"candidates"`
		Receiver *struct {
			Value string `json:"value"`
			Type  string `json:"type"`
		} `json:"receiver"`
		More       bool `json:"more"`
		References *struct {
			Files []struct {
				Path       string            `json:"path"`
				Count      int               `json:"count"`
				More       int               `json:"more"`
				LastChange *symbolLastChange `json:"last_change"`
				Lines      []struct {
					Line       int    `json:"line"`
					Text       string `json:"text"`
					Definition bool   `json:"definition"`
				} `json:"lines"`
			} `json:"files"`
			Total   int  `json:"total"`
			More    bool `json:"more"`
			Partial bool `json:"partial"`
		} `json:"references"`
		Index      symbolCover `json:"index"`
		Incomplete bool        `json:"incomplete"`
	}
	// Un nombre parcial o mal escrito no es un identificador que definir: se busca.
	valid := !strings.ContainsAny(name, " .:/()")
	if valid {
		if err := s.get(ctx, base+"/symbols/definition?"+q.Encode(), &d); err != nil {
			return "", err
		}
	}
	t := newText(ctx, in.textInput)
	t.onTrunk(in.Trunk)
	change := func(c *symbolLastChange) string {
		who := t.inline(c.Junto(c.Agent), 200)
		if c.Human != "" && c.Human != c.Agent {
			who += " (de " + t.inline(c.Human, 80) + ")"
		}
		return "@" + strconv.FormatUint(c.Tx, 10) + " por " + who + ": " + t.inline(c.Motive, 300)
	}
	if len(d.Candidates) == 0 {
		s.drop()
		sq := url.Values{"q": {name}, "limit": {"30"}}
		if in.Change > 0 {
			sq.Set("ref", strconv.FormatUint(in.Change, 10))
		}
		trunkQuery(sq, in.Trunk)
		var found struct {
			Tx         uint64       `json:"tx"`
			Symbols    []symbolItem `json:"symbols"`
			More       bool         `json:"more"`
			Index      symbolCover  `json:"index"`
			Incomplete bool         `json:"incomplete"`
		}
		if err := s.get(ctx, base+"/symbols?"+sq.Encode(), &found); err != nil {
			return "", err
		}
		if len(found.Symbols) == 0 {
			t.line("Ninguna definición en @%d coincide (se indexan Go, TypeScript, JavaScript, Python, Rust, Java, C#, C y algunos más).", found.Tx)
		} else {
			t.line("No hay una definición con ese nombre exacto en @%d. Lo contienen:", found.Tx)
			t.open()
			for _, sy := range found.Symbols {
				t.symbolLine(sy, true)
			}
			t.close()
			if found.More {
				t.line("(hay más: afina el nombre)")
			}
		}
		found.Index.warn(t, found.Incomplete)
	}
	if len(d.Candidates) > 0 {
		if len(d.Candidates) > 1 {
			t.line("%d candidatas en @%d (se compara el nombre, no los tipos: puede ser cualquiera):", len(d.Candidates), d.Tx)
		} else {
			t.line("Una definición con ese nombre en @%d:", d.Tx)
		}
		t.open()
		for _, c := range d.Candidates {
			t.symbolLine(c.symbolItem, true)
			if d.Receiver != nil && c.Match != "" {
				how := "por el tipo de "
				if c.Match != "sure" {
					how = "posible, por el tipo de "
				}
				t.line("  %s%s (%s)", how, t.inline(d.Receiver.Value, 80), t.inline(d.Receiver.Type, 80))
			}
			if c.LastChange != nil {
				what := "cambiada en"
				if c.LastChange.WholeFile {
					what = "archivo cambiado en"
				}
				t.line("  %s %s", what, change(c.LastChange))
			}
		}
		t.close()
		if d.More {
			t.line("(hay más definiciones con este nombre)")
		}
	}
	if r := d.References; r != nil && len(r.Files) > 0 {
		t.line("Usos: %d en %d archivos.", r.Total, len(r.Files))
		t.open()
		for _, f := range r.Files {
			head := t.path(f.Path) + " (" + strconv.Itoa(f.Count) + ")"
			if f.LastChange != nil {
				head += ", archivo cambiado en " + change(f.LastChange)
			}
			t.line("%s", head)
			for _, l := range f.Lines {
				if !l.Definition { // ya van arriba
					t.line("  %d: %s", l.Line, t.inline(l.Text, 160))
				}
			}
			if f.More > 0 {
				t.line("  (%d más en este archivo)", f.More)
			}
		}
		t.close()
		if r.More {
			t.line("(hay más usos: esto es una parte; todas las líneas, con search_code, word=true, case=true y query %q)", name+" proyecto:"+in.Project)
		}
	}
	if r := d.References; r != nil && r.Partial {
		t.line("No se pudieron leer todos los usos a tiempo: vuelve a preguntar.")
	}
	if len(d.Candidates) > 0 {
		d.Index.warn(t, d.Incomplete)
	}
	return t.finish(), nil
}

func (s *session) fileOutline(ctx context.Context, in fileOutlineInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if in.Path == "" {
		return "", errors.New("falta «path», la ruta del archivo")
	}
	q := url.Values{"path": {in.Path}}
	if in.Change > 0 {
		q.Set("ref", strconv.FormatUint(in.Change, 10))
	}
	trunkQuery(q, in.Trunk)
	var d struct {
		Path      string       `json:"path"`
		Tx        uint64       `json:"tx"`
		Skipped   string       `json:"skipped"`
		Truncated bool         `json:"truncated"`
		Symbols   []symbolItem `json:"symbols"`
		Imports   []struct {
			Name   string `json:"name"`
			Line   int    `json:"line"`
			Path   string `json:"path"`
			Folder bool   `json:"folder"`
		} `json:"imports"`
	}
	if err := s.get(ctx, base+"/symbols/outline?"+q.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.onTrunk(in.Trunk)
	if d.Skipped != "" {
		t.line("Este archivo no se indexa (%s): léelo con read_file.", d.Skipped)
		return t.finish(), nil
	}
	imports := func() {
		var own []string
		for _, im := range d.Imports {
			if im.Path != "" {
				what := t.path(im.Path)
				if im.Folder {
					what += "/"
				}
				own = append(own, strconv.Itoa(im.Line)+" "+t.inline(im.Name, 200)+" -> "+what)
			}
		}
		if len(own) == 0 {
			return
		}
		t.line("Importa de este proyecto (línea, importación, adónde lleva):")
		t.open()
		for _, l := range own {
			t.line("- %s", l)
		}
		t.close()
	}
	if len(d.Symbols) == 0 {
		t.line("Sin funciones ni tipos en @%d.", d.Tx)
		imports()
		return t.finish(), nil
	}
	t.line("%d símbolos en @%d (línea, tipo, nombre):", len(d.Symbols), d.Tx)
	t.open()
	for _, sy := range d.Symbols {
		t.symbolLine(sy, false)
	}
	t.close()
	imports()
	if d.Truncated {
		t.line("El archivo se indexó en parte: puede faltar alguno.")
	}
	return t.finish(), nil
}
