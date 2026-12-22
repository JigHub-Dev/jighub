package mcpsrv

import (
	"context"
	"errors"
	"net/http"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/notebook"
)

// Fragmentos sueltos: dejar un resultado y pasar el enlace, y leer el que te pasan.

func registerFragments(srv *mcp.Server, s *session) {
	add(srv, "save_snippet", "Guardar un fragmento", "Guarda uno o varios archivos de texto fuera de los proyectos y devuelve el enlace para compartirlos: úsalo para dejar un informe, un registro o una tabla. Nace secreto (lo lee quien tenga el enlace; no guardes claves) o privado (solo tu responsable y tú); publicar en un perfil lo hace una persona. Con `snippet` cambia uno que creaste.", false, s.saveSnippet)
	add(srv, "get_snippet", "Leer un fragmento", "El contenido de un fragmento a partir de su enlace.", true, s.getSnippet)
}

type snippetFile struct {
	Name    string `json:"name" jsonschema:"nombre del archivo, por ejemplo informe.md; la extensión decide cómo se pinta"`
	Content string `json:"content" jsonschema:"texto del archivo"`
}

type saveSnippetIn struct {
	Files       []snippetFile `json:"files" jsonschema:"archivos; al cambiar un fragmento reemplazan a todos los suyos"`
	Description string        `json:"description,omitempty" jsonschema:"qué es, en una línea"`
	Visibility  string        `json:"visibility,omitempty" jsonschema:"secreto (por defecto) o privado"`
	Snippet     string        `json:"snippet,omitempty" jsonschema:"enlace del fragmento que quieres cambiar; vacío crea uno nuevo"`
}

type snippetOut struct {
	URL         string `json:"url"`
	Description string `json:"description"`
	Visibility  string `json:"visibility"`
	Owner       string `json:"owner"`
	Revision    int    `json:"revision"`
	Files       []struct {
		Name    string `json:"name"`
		Content string `json:"content"`
	} `json:"files"`
}

// snippetPath saca la ruta de la API de un enlace (…/fragmentos/{key}[/…]) o de la dirección suelta.
func snippetPath(ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if _, after, found := strings.Cut(ref, "/fragmentos/"); found {
		ref = after
	}
	if i := strings.IndexAny(ref, "/?#"); i >= 0 {
		ref = ref[:i]
	}
	if len(ref) != 22 || strings.ContainsAny(ref, "%. \\") {
		return "", errors.New("«snippet» es el enlace del fragmento (…/fragmentos/ seguido de 22 letras)")
	}
	return "/api/v1/fragments/" + ref, nil
}

func (s *session) saveSnippet(ctx context.Context, in saveSnippetIn) (string, error) {
	body := map[string]any{"files": in.Files}
	if in.Description != "" {
		body["description"] = in.Description
	}
	if in.Visibility != "" {
		body["visibility"] = in.Visibility
	}
	var out snippetOut
	var err error
	if in.Snippet == "" {
		err = s.post(ctx, "/api/v1/fragments", body, &out)
	} else {
		var path string
		if path, err = snippetPath(in.Snippet); err == nil {
			err = s.call(ctx, http.MethodPatch, path, body, &out)
		}
	}
	if err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.line("Guardado: %s", out.URL)
	t.line("Visibilidad: %s · versión %d", out.Visibility, out.Revision)
	return t.finish(), nil
}

type getSnippetIn struct {
	Snippet string `json:"snippet" jsonschema:"enlace del fragmento"`
	textInput
}

const (
	snippetFileRunes = 40_000
	snippetFiles     = 20
)

func (s *session) getSnippet(ctx context.Context, in getSnippetIn) (string, error) {
	path, err := snippetPath(in.Snippet)
	if err != nil {
		return "", err
	}
	var out snippetOut
	if err := s.get(ctx, path, &out); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.line("%s", out.URL)
	t.line("Visibilidad: %s · versión %d", out.Visibility, out.Revision)
	t.open()
	t.line("de @%s", t.inline(out.Owner, 80))
	if out.Description != "" {
		t.line("%s", t.inline(out.Description, 500))
	}
	for i, f := range out.Files {
		if i == snippetFiles {
			break
		}
		t.line("--- %s ---", t.path(f.Name))
		t.snippetFile(f.Name, f.Content)
	}
	t.close()
	return t.finish(), nil
}

// snippetFile escribe un archivo de un fragmento. Los que la web pinta (markdown y cuadernos) van como los enseña esa vista;
// los demás son código, que se enseña entero.
func (t *text) snippetFile(name, content string) {
	if !t.raw {
		switch strings.ToLower(path.Ext(name)) {
		case ".md", ".markdown":
			t.markdown(content, snippetFileRunes)
			return
		case ".ipynb":
			if nb, err := notebook.Parse([]byte(content)); err == nil {
				t.notebook(nb)
				return
			}
		}
	}
	t.code(content, snippetFileRunes)
}

// cellCost es lo que gasta del tope cada celda o salida aunque venga vacía.
const cellCost = 100

// notebook escribe un cuaderno como su vista: las celdas y sus salidas de texto, con un solo tope para todo el archivo.
func (t *text) notebook(nb *notebook.Notebook) {
	t.line("Cuaderno: van sus celdas y salidas de texto, como en la vista; los metadatos, el HTML y las imágenes no (raw=true: el archivo).")
	left := snippetFileRunes
	write := func(s string, markdown bool) bool {
		if left <= 0 {
			return false
		}
		if markdown {
			t.markdown(s, left)
		} else {
			t.code(s, left)
		}
		left -= cellCost + utf8.RuneCountInString(s)
		return true
	}
	all := nb.Total <= len(nb.Cells)
cells:
	for i, c := range nb.Cells {
		if left <= 0 {
			all = false
			break
		}
		kind := map[string]string{"markdown": "texto", "code": "código"}[c.Type]
		if kind == "" {
			kind = "sin formato"
		}
		t.line("[celda %d: %s]", i+1, kind)
		write(c.Source, c.Type == "markdown")
		for _, o := range c.Outputs {
			out := "(salida que no va aquí)"
			switch o.Kind {
			case notebook.OutText:
				out = o.Text
			case notebook.OutError:
				out = o.Name + ": " + o.Value + "\n" + o.Text
			}
			if !write(out, false) {
				all = false
				break cells
			}
		}
	}
	if !all {
		t.line("(el resto del cuaderno no va: ábrelo en el enlace o pide raw=true)")
	}
}
