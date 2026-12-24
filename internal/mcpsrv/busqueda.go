package mcpsrv

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/firmado"
)

// search_code: la búsqueda de texto en el código de todos los proyectos que el TOKEN alcanza. Es GET /api/v1/search/code, la
// misma función que /buscar/codigo (codesearch.Everywhere): qué proyectos se miran lo decide ella antes de buscar, con el
// alcance del token, y gasta el hueco, la memoria y la cuota de cualquier búsqueda. Aquí solo se pasa a texto corto.

const (
	searchOutput = 40_000 // bytes de resultados por llamada; lo que no cabe se pide con `after`
	searchLine   = 300    // caracteres de una línea
)

type searchCodeInput struct {
	Query string `json:"query" jsonschema:"texto; filtros org:, proyecto:, ruta:, archivo:, lenguaje:, agente: (con - excluyen); tronco:v1 con proyecto:"`
	Regex bool   `json:"regex,omitempty" jsonschema:"true: query es una expresión regular RE2"`
	Case  bool   `json:"case,omitempty" jsonschema:"true: distinguir mayúsculas"`
	Word  bool   `json:"word,omitempty" jsonschema:"true: solo palabras completas"`
	After string `json:"after,omitempty" jsonschema:"cursor de la respuesta anterior"`
	Skip  int    `json:"skip,omitempty" jsonschema:"solo con proyecto: en la consulta: cuántos archivos con coincidencias saltar (lo dice la respuesta anterior)"`
	Ref   string `json:"ref,omitempty" jsonschema:"solo con proyecto: en la consulta: @N, marcador o tronco (35, verde, v1@tip)"`
	// FilesOnly ahorra contexto cuando solo interesa saber dónde.
	FilesOnly bool `json:"files_only,omitempty" jsonschema:"true: solo los archivos y cuántas coincidencias tiene cada uno, sin las líneas"`
	Context   int  `json:"context,omitempty" jsonschema:"líneas de alrededor de cada coincidencia, 1 o 2 (ahorra un read_file)"`
	MaxLines  int  `json:"max_lines,omitempty" jsonschema:"tope de líneas coincidentes en la respuesta"`
	textInput
}

type searchResult struct {
	Projects   []searchProject `json:"projects"`
	Unsearched []struct {
		Org     string `json:"org"`
		Project string `json:"project"`
		Reason  string `json:"reason"`
	} `json:"unsearched"`
	Searched  int    `json:"searched"`
	Matches   int    `json:"matches"`
	Stopped   string `json:"stopped"`
	Next      string `json:"next"`
	Truncated bool   `json:"truncated"`
	Hint      string `json:"hint"`
}

type searchProject struct {
	Org     string `json:"org"`
	Project string `json:"project"`
	Tx      uint64 `json:"tx"`
	Trunk   string `json:"trunk"`
	Files   []struct {
		Path    string `json:"path"`
		Matches int    `json:"matches"`
		Lines   []struct {
			Line    int    `json:"line"`
			Text    string `json:"text"`
			Match   bool   `json:"match"`
			Clipped bool   `json:"clipped"`
		} `json:"lines"`
		Last *struct {
			Tx     uint64 `json:"tx"`
			Agent  string `json:"agent"`
			Motive string `json:"motive"`
			firmado.Otros
		} `json:"last"`
	} `json:"files"`
	MoreFiles int  `json:"more_files"`
	NextSkip  int  `json:"next_skip"`
	Cut       bool `json:"cut"`
	Partial   bool `json:"partial"`
}

func (p searchProject) name() string { return p.Org + "/" + p.Project }

var searchStops = map[string]string{
	"time": "se acabó el tiempo de esta búsqueda", "lines": "se llegó al tope de líneas", "busy": "el servidor está ocupado",
	"quota": "gastaste tu tiempo de búsqueda de este minuto",
}

func (s *session) searchCode(ctx context.Context, in searchCodeInput) (string, error) {
	query := strings.TrimSpace(in.Query)
	if query == "" {
		return "", errors.New("falta «query», el texto que buscas")
	}
	if in.Context < 0 || in.Context > 2 {
		return "", errors.New("«context» es 1 o 2; para ver más, read_file con offset y limit")
	}
	if in.MaxLines < 0 {
		return "", errors.New("«max_lines» no puede ser negativo")
	}
	q := url.Values{"q": {query}}
	for name, on := range map[string]bool{"regex": in.Regex, "case": in.Case, "word": in.Word} {
		if on {
			q.Set(name, "true")
		}
	}
	if in.After != "" {
		q.Set("after", in.After)
	}
	if in.Skip > 0 {
		q.Set("skip", strconv.Itoa(in.Skip))
	}
	if ref := strings.TrimSpace(in.Ref); ref != "" {
		q.Set("ref", ref)
	}
	var d searchResult
	if err := s.get(ctx, "/api/v1/search/code?"+q.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.line("%s", d.headline(in.After != ""))
	if d.Hint != "" {
		t.line("%s", t.inline(d.Hint, 400))
	}
	next := d.Next
	view := &searchShow{filesOnly: in.FilesOnly, context: in.Context, left: in.MaxLines}
	if in.MaxLines == 0 {
		view.left = -1
	}
	for i, p := range d.Projects {
		if i > 0 && t.b.Len() >= searchOutput {
			next = d.Projects[i-1].name()
			t.line("\nPor el tamaño de la respuesta faltan por enseñar %d proyectos con coincidencias.", len(d.Projects)-i)
			break
		}
		if view.left == 0 {
			view.cut = true
			break
		}
		t.searchProject(p, view)
	}
	if view.cut {
		// Sin «after»: seguiría por los proyectos de después y lo cortado no volvería a salir.
		next = ""
		t.line("\nCortado por max_lines: acota con proyecto: o ruta:, usa files_only o sube max_lines.")
	}
	if d.Truncated {
		t.line("\nAlgunas líneas no cabían en la respuesta: acota con proyecto: o ruta:.")
	}
	if len(d.Unsearched) > 0 {
		t.line("\nSin mirar:")
		for _, x := range d.Unsearched {
			t.line("- %s/%s: %s", x.Org, x.Project, x.Reason)
		}
	}
	if why := searchStops[d.Stopped]; why != "" {
		t.line("\nNo se llegó a todos los proyectos: %s.", why)
	}
	if next != "" {
		t.line("\nQuedan proyectos: repite la misma búsqueda con after=%q.", next)
	}
	return t.finish(), nil
}

// headline no dice «sin coincidencias» a secas si algo quedó sin mirar. Las cifras son de esta llamada.
func (d searchResult) headline(following bool) string {
	complete := d.Next == "" && d.Stopped == "" && len(d.Unsearched) == 0 && !d.Truncated
	for _, p := range d.Projects {
		complete = complete && !p.Cut && !p.Partial
	}
	looked := "Se buscó en " + strconv.Itoa(d.Searched) + " proyecto(s)"
	if following {
		looked += " en esta tanda"
	}
	found := strconv.Itoa(d.Matches) + " coincidencia(s) en " + strconv.Itoa(len(d.Projects)) + " proyecto(s)"
	switch {
	case d.Searched == 0 && len(d.Unsearched) == 0:
		return "No hay proyectos a tu alcance donde buscar con esa consulta."
	case d.Matches == 0 && complete:
		return "Sin coincidencias. " + looked + "."
	case d.Matches == 0:
		return "Sin coincidencias en lo que se miró. " + looked + "."
	case !complete:
		return "Al menos " + found + " (no se miró todo). " + looked + "."
	}
	return found + ". " + looked + "."
}

// searchShow es cuánto se enseña de cada coincidencia.
type searchShow struct {
	filesOnly bool
	context   int  // líneas de alrededor
	left      int  // líneas coincidentes que aún caben; -1: sin tope
	cut       bool // se llegó al tope
}

// searchProject escribe las líneas que coinciden de un proyecto y, con context, las de alrededor. Rutas y código son texto
// ajeno.
func (t *text) searchProject(p searchProject, view *searchShow) {
	filesOnly := view.filesOnly
	t.line("\n%s %s@%d", p.name(), t.inline(p.Trunk, 100), p.Tx)
	switch {
	case p.NextSkip > 0:
		t.line("(%d archivos más con coincidencias: repite la misma búsqueda con skip=%d)", p.MoreFiles, p.NextSkip)
	case p.MoreFiles > 0:
		t.line("(%d archivos más con coincidencias: añade proyecto:%s para verlos, o acota con ruta:)", p.MoreFiles, p.name())
	}
	if p.Cut {
		t.line("(se dejó de buscar al llegar a su parte de las líneas: puede haber más)")
	}
	if p.Partial {
		t.line("(no se miró entero)")
	}
	t.open()
	defer t.close()
	for _, f := range p.Files {
		shown := 0
		for _, l := range f.Lines {
			if l.Match {
				shown++
			}
		}
		count := strconv.Itoa(f.Matches) + " coincidencia(s)"
		if shown < f.Matches && !filesOnly {
			count += ", se ven " + strconv.Itoa(shown)
		}
		t.line("%s (%s)", t.path(f.Path), count)
		if filesOnly {
			continue
		}
		if f.Last != nil {
			t.line("  último cambio @%d, %s: %s", f.Last.Tx, t.path(f.Last.Junto(f.Last.Agent)), clip(t.path(f.Last.Motive), searchLine))
		}
		var hits []int // las coincidencias que se enseñan
		for _, l := range f.Lines {
			if !l.Match {
				continue
			}
			if view.left == 0 {
				view.cut = true
				break
			}
			view.left--
			hits = append(hits, l.Line)
		}
		for _, l := range f.Lines {
			near := slices.ContainsFunc(hits, func(n int) bool { return l.Line >= n-view.context && l.Line <= n+view.context })
			if !near || l.Match && !slices.Contains(hits, l.Line) {
				continue
			}
			if t.b.Len() >= searchOutput {
				t.line("(aquí se cortó por tamaño: acota con proyecto:%s y ruta:)", p.name())
				return
			}
			line := clip(t.path(l.Text), searchLine)
			if l.Clipped {
				line += "…"
			}
			mark := ":"
			if !l.Match {
				mark = "-"
			}
			t.line("  %d%s %s", l.Line, mark, line)
		}
	}
}
