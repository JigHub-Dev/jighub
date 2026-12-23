package mcpsrv

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/enclaro"
	"jighub/internal/md"
	"jighub/internal/notebook"
)

// Fragmentos sueltos: dejar un resultado y pasar el enlace, y leer el que te pasan.

func registerFragments(srv *mcp.Server, s *session) {
	addCreate(srv, "save_snippet", "Guardar un fragmento", "Guarda archivos de texto fuera de los proyectos y devuelve el enlace (un informe, un registro). Secreto (lo lee quien tenga el enlace; no guardes claves) o privado. Con snippet cambia uno tuyo.", s.saveSnippet)
	add(srv, "get_snippet", "Leer un fragmento", "El contenido de un fragmento a partir de su enlace. Con history, su lista de versiones; con rev, cómo estaba en una; con comments, sus comentarios.", true, s.getSnippet)
	add(srv, "list_snippets", "Listar fragmentos", "Tus fragmentos; trashed, la papelera; user, los públicos de alguien; query, por texto.", true, s.listSnippets)
	add(srv, "delete_snippet", "Borrar un fragmento", "Manda a la papelera un fragmento que creaste: deja de verse y se recupera con restore_snippet. Eliminarlo de verdad es de una persona.", false, s.deleteSnippet)
	add(srv, "restore_snippet", "Recuperar un fragmento", "Saca de la papelera un fragmento que mandaste tú.", false, s.restoreSnippet)
	addCreate(srv, "copy_snippet", "Copiar un fragmento", "Guarda como tuyos los archivos de un fragmento que puedes ver; la copia nace secreta (o privada).", func(ctx context.Context, in snippetCopyIn) (string, error) {
		return s.copySnippet(ctx, in.snippetRefIn)
	})
	addCreate(srv, "comment_snippet", "Comentar un fragmento", "Comenta en un fragmento. No se puede borrar después: eso es de una persona.", s.commentSnippet)
}

type snippetFile struct {
	Name    string `json:"name" jsonschema:"nombre del archivo, por ejemplo informe.md; la extensión decide cómo se pinta"`
	Content string `json:"content" jsonschema:"texto del archivo"`
}

type saveSnippetIn struct {
	idemInput
	Files       []snippetFile `json:"files,omitempty" jsonschema:"obligatorios al crear; al cambiar reemplazan todos"`
	Description string        `json:"description,omitempty" jsonschema:"qué es, en una línea"`
	Visibility  string        `json:"visibility,omitempty" jsonschema:"secreto (por defecto) o privado"`
	Snippet     string        `json:"snippet,omitempty" jsonschema:"enlace del fragmento que quieres cambiar; vacío crea uno nuevo"`
	BaseRev     int           `json:"base_revision,omitempty" jsonschema:"al cambiar, la versión que leíste: si ya hay otra, no se cambia"`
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
	body := map[string]any{}
	if len(in.Files) > 0 {
		body["files"] = in.Files
	}
	if in.BaseRev > 0 {
		body["base_revision"] = in.BaseRev
	}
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
	t.line("Visibilidad: %s · versión %d", enclaro.Visibilidad(out.Visibility), out.Revision)
	if in.Snippet == "" {
		t.line("Para deshacerlo: delete_snippet con ese enlace lo manda a la papelera.")
	}
	return t.finish(), nil
}

type getSnippetIn struct {
	Snippet  string `json:"snippet" jsonschema:"enlace del fragmento"`
	Rev      int    `json:"rev,omitempty" jsonschema:"una versión anterior"`
	History  bool   `json:"history,omitempty" jsonschema:"true: en vez del contenido, la lista de versiones"`
	Comments bool   `json:"comments,omitempty" jsonschema:"true: en vez del contenido, los comentarios"`
	Cursor   string `json:"cursor,omitempty" jsonschema:"cursor de la respuesta anterior"`
	textInput
	textFromInput
}

const (
	snippetFileRunes = 40_000
	snippetFiles     = 20
	// snippetTotal es lo que gastan entre todos los archivos de una respuesta.
	snippetTotal = 60_000
)

func (s *session) getSnippet(ctx context.Context, in getSnippetIn) (string, error) {
	path, err := snippetPath(in.Snippet)
	if err != nil {
		return "", err
	}
	switch {
	case in.TextFrom != "" && in.Comments:
		return s.snippetCommentRest(ctx, in, path)
	case in.History:
		return s.snippetHistory(ctx, in, path)
	case in.Comments:
		return s.snippetComments(ctx, in, path)
	}
	// Una versión anterior trae lo suyo, sin dirección ni dueño: se lee por su ruta.
	at := path
	if in.Rev > 0 {
		at += "/versions/" + strconv.Itoa(in.Rev)
	}
	var out snippetOut
	if err := s.get(ctx, at, &out); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if in.TextFrom != "" {
		name, from, err := splitTextFrom(in.TextFrom)
		if err != nil {
			return "", err
		}
		for _, f := range out.Files {
			if t.path(f.Name) != name && f.Name != name {
				continue
			}
			t.line("Archivo, desde el carácter %d:", from)
			t.open()
			t.line("--- %s ---", t.path(f.Name))
			t.snippetFile(name, f.Content, from, restChunk)
			t.close()
			return t.finish(), nil
		}
		return "", errors.New("el fragmento no tiene ese archivo: usa el valor de «text_from» tal como lo dio el aviso")
	}
	if in.Rev == 0 {
		t.line("%s", out.URL)
		t.line("Visibilidad: %s · versión %d", enclaro.Visibilidad(out.Visibility), out.Revision)
	} else {
		t.line("Versión %d", out.Revision)
	}
	t.open()
	if in.Rev == 0 {
		t.line("de @%s", t.inline(out.Owner, 80))
	}
	if out.Description != "" {
		t.line("%s", t.inline(out.Description, 500))
	}
	left := snippetTotal
	for i, f := range out.Files {
		name := t.path(f.Name)
		if i >= snippetFiles || left <= 0 {
			t.line("--- %s --- (no va aquí: repite con text_from=%q)", name, name+"@0")
			continue
		}
		t.line("--- %s ---", name)
		t.snippetFile(name, f.Content, 0, min(snippetFileRunes, left))
		left -= utf8.RuneCountInString(f.Content)
	}
	t.close()
	return t.finish(), nil
}

// snippetCursor añade a path la página que se pide.
func snippetCursor(path, cursor string) string {
	if cursor == "" {
		return path
	}
	return path + "&cursor=" + url.QueryEscape(cursor)
}

func (t *text) moreSnippets(next string) {
	if next != "" {
		t.line("Hay más: cursor %s", next)
	}
}

func (s *session) snippetHistory(ctx context.Context, in getSnippetIn, path string) (string, error) {
	var list page[struct {
		Revision    int       `json:"revision"`
		Description string    `json:"description"`
		By          string    `json:"by"`
		CreatedAt   time.Time `json:"created_at"`
	}]
	if err := s.get(ctx, snippetCursor(path+"/versions?limit=100", in.Cursor), &list); err != nil {
		return "", err
	}
	if len(list.Data) == 0 {
		return "No hay versiones.", nil
	}
	t := newText(ctx, in.textInput)
	t.open()
	for _, v := range list.Data {
		t.line("- versión %d, @%s, %s: %s", v.Revision, t.inline(v.By, 80), day(v.CreatedAt), t.inline(v.Description, 200))
	}
	t.close()
	t.moreSnippets(list.Next)
	return t.finish(), nil
}

func (s *session) snippetComments(ctx context.Context, in getSnippetIn, path string) (string, error) {
	var list page[struct {
		ID        string    `json:"id"`
		Author    string    `json:"author"`
		Body      string    `json:"body"`
		CreatedAt time.Time `json:"created_at"`
	}]
	if err := s.get(ctx, snippetCursor(path+"/comments?limit=50", in.Cursor), &list); err != nil {
		return "", err
	}
	if len(list.Data) == 0 {
		return "No hay comentarios.", nil
	}
	t := newText(ctx, in.textInput)
	t.open()
	for _, c := range list.Data {
		t.line("- @%s, %s:", t.inline(c.Author, 80), day(c.CreatedAt))
		t.longMarkdown(c.Body, 0, 4000, c.ID)
	}
	t.close()
	t.moreSnippets(list.Next)
	return t.finish(), nil
}

// snippetCommentRest sigue un comentario cortado: «text_from» lleva su id.
func (s *session) snippetCommentRest(ctx context.Context, in getSnippetIn, path string) (string, error) {
	id, from, err := splitTextFrom(in.TextFrom)
	if err != nil {
		return "", err
	}
	cursor := ""
	for pages := 0; pages < 100; pages++ {
		var list page[struct {
			ID     string `json:"id"`
			Author string `json:"author"`
			Body   string `json:"body"`
		}]
		s.drop()
		if err := s.get(ctx, snippetCursor(path+"/comments?limit=50", cursor), &list); err != nil {
			return "", err
		}
		for _, c := range list.Data {
			if c.ID != id {
				continue
			}
			t := newText(ctx, in.textInput)
			t.line("Comentario %s, desde el carácter %d:", t.inline(c.ID, 80), from)
			t.open()
			t.line("de @%s:", t.inline(c.Author, 80))
			t.longMarkdown(c.Body, from, restChunk, id)
			t.close()
			return t.finish(), nil
		}
		if cursor = list.Next; cursor == "" {
			break
		}
	}
	return "", errors.New("el fragmento no tiene ningún comentario con ese id")
}

type listSnippetsIn struct {
	Trashed bool   `json:"trashed,omitempty" jsonschema:"true: la papelera"`
	User    string `json:"user,omitempty" jsonschema:"nombre de usuario: sus fragmentos públicos en vez de los tuyos"`
	Query   string `json:"query,omitempty" jsonschema:"texto que deben llevar en la descripción, el nombre o el contenido de un archivo"`
	Cursor  string `json:"cursor,omitempty" jsonschema:"cursor de la respuesta anterior"`
	textInput
}

func (s *session) listSnippets(ctx context.Context, in listSnippetsIn) (string, error) {
	path := "/api/v1/fragments?limit=50"
	if user := strings.TrimPrefix(strings.TrimSpace(in.User), "@"); user != "" {
		if in.Trashed {
			return "", errors.New("la papelera es la tuya: usa trashed o user, no los dos")
		}
		if user == "." || user == ".." {
			return "", errors.New("«user» es un nombre de usuario")
		}
		path = "/api/v1/users/" + url.PathEscape(user) + "/fragments?limit=50"
	} else if in.Trashed {
		path += "&trashed=true"
	}
	query, empty := strings.TrimSpace(in.Query), "No hay fragmentos."
	if query != "" {
		path, empty = path+"&q="+url.QueryEscape(query), "Ningún fragmento de esta lista lleva ese texto."
	}
	var list page[struct {
		URL         string    `json:"url"`
		Description string    `json:"description"`
		Visibility  string    `json:"visibility"`
		UpdatedAt   time.Time `json:"updated_at"`
		Files       []struct {
			Name string `json:"name"`
		} `json:"files"`
	}]
	if err := s.get(ctx, snippetCursor(path, in.Cursor), &list); err != nil {
		return "", err
	}
	if len(list.Data) == 0 {
		return empty, nil
	}
	t := newText(ctx, in.textInput)
	t.open()
	for _, f := range list.Data {
		names := make([]string, len(f.Files))
		for i, x := range f.Files {
			names[i] = t.path(x.Name)
		}
		t.line("- %s (%s, %s): %s. %s", f.URL, enclaro.Visibilidad(f.Visibility), day(f.UpdatedAt), strings.Join(names, ", "), t.inline(f.Description, 200))
	}
	t.close()
	t.moreSnippets(list.Next)
	return t.finish(), nil
}

type snippetRefIn struct {
	Snippet string `json:"snippet" jsonschema:"enlace del fragmento"`
}

// snippetCopyIn es snippetRefIn con la clave de «copy_snippet», que crea; las demás que lo usan no la admiten.
type snippetCopyIn struct {
	snippetRefIn
	idemInput
}

func (s *session) deleteSnippet(ctx context.Context, in snippetRefIn) (string, error) {
	path, err := snippetPath(in.Snippet)
	if err != nil {
		return "", err
	}
	if err := s.call(ctx, http.MethodDelete, path+"?trash=true", nil, nil); err != nil {
		return "", err
	}
	return "En la papelera. Se recupera con restore_snippet.", nil
}

func (s *session) restoreSnippet(ctx context.Context, in snippetRefIn) (string, error) {
	return s.snippetAction(ctx, in, "/restore", "Recuperado")
}

func (s *session) copySnippet(ctx context.Context, in snippetRefIn) (string, error) {
	return s.snippetAction(ctx, in, "/copy", "Copia guardada")
}

func (s *session) snippetAction(ctx context.Context, in snippetRefIn, action, done string) (string, error) {
	path, err := snippetPath(in.Snippet)
	if err != nil {
		return "", err
	}
	var out snippetOut
	if err := s.post(ctx, path+action, nil, &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.line("%s: %s", done, out.URL)
	t.line("Visibilidad: %s · versión %d", enclaro.Visibilidad(out.Visibility), out.Revision)
	return t.finish(), nil
}

type commentSnippetIn struct {
	Snippet string `json:"snippet" jsonschema:"enlace del fragmento"`
	Body    string `json:"body" jsonschema:"texto del comentario, en Markdown"`
	idemInput
}

func (s *session) commentSnippet(ctx context.Context, in commentSnippetIn) (string, error) {
	path, err := snippetPath(in.Snippet)
	if err != nil {
		return "", err
	}
	var out postedComment
	if err := s.post(ctx, path+"/comments", map[string]any{"body": in.Body}, &out); err != nil {
		return "", err
	}
	return "Comentado." + out.ids("", false) + out.after("get_snippet con comments=true enseña la conversación."), nil
}

// snippetFile escribe un archivo de un fragmento desde from, limit caracteres. Los que la web pinta (markdown y cuadernos) van
// como los enseña esa vista; los demás son código, que se enseña entero.
func (t *text) snippetFile(name, content string, from, limit int) {
	if !t.raw {
		ext := strings.ToLower(path.Ext(name))
		if md.IsFile(name) {
			ext = ".md"
		}
		switch ext {
		case ".md":
			t.longMarkdown(content, from, limit, name)
			return
		case ".ipynb":
			if nb, err := notebook.Parse([]byte(content)); err == nil {
				if from > 0 {
					t.line("(un cuaderno se sigue por caracteres solo con raw=true)")
					return
				}
				t.notebook(nb)
				return
			}
		}
	}
	t.longCode(content, from, limit, name)
}

// cellCost es lo que gasta del tope cada celda o salida aunque venga vacía.
const cellCost = 100

// notebook escribe un cuaderno como su vista: las celdas y sus salidas de texto, con un solo tope para todo el archivo.
func (t *text) notebook(nb *notebook.Notebook) {
	t.line("Cuaderno: van sus celdas y salidas de texto, como en la vista; los metadatos, el HTML y las imágenes no (raw=true: el archivo).")
	left, short := snippetFileRunes, false
	write := func(s string, markdown bool) bool {
		if left <= 0 {
			return false
		}
		short = short || utf8.RuneCountInString(s) > left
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
	if !all || short {
		t.line("(el resto del cuaderno no va: ábrelo en el enlace o pide raw=true)")
	}
}
