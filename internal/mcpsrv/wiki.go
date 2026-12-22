package mcpsrv

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"jighub/internal/issues"
)

// La wiki del proyecto para un agente: buscar, leer y escribir, sobre las mismas rutas de la API. Todo lo escrito en una página
// (título, motivo, autor y texto) va entre las marcas de texto ajeno.

// wikiChunk es cuánto texto de una página se entrega por llamada; el resto se pide con `offset`.
const wikiChunk = 40000

type wikiSearchInput struct {
	Project string `json:"project" jsonschema:"organización/proyecto"`
	Query   string `json:"query,omitempty" jsonschema:"lo que se busca en títulos y textos (2 a 100 caracteres); vacío: el índice"`
	textInput
}

type wikiReadInput struct {
	Project string `json:"project" jsonschema:"organización/proyecto"`
	Page    string `json:"page" jsonschema:"dirección de la página (la da wiki_search)"`
	Rev     int    `json:"rev,omitempty" jsonschema:"una versión anterior"`
	History bool   `json:"history,omitempty" jsonschema:"true: en vez del texto, la historia de versiones"`
	Offset  int    `json:"offset,omitempty" jsonschema:"desde qué carácter seguir leyendo una página larga"`
	textInput
}

type wikiWriteInput struct {
	Project string  `json:"project" jsonschema:"organización/proyecto"`
	Page    string  `json:"page,omitempty" jsonschema:"dirección de la página que se edita; vacío: se crea una nueva"`
	BaseRev int     `json:"base_rev,omitempty" jsonschema:"al editar, el rev que dio wiki_read"`
	PageID  string  `json:"page_id,omitempty" jsonschema:"al editar, el page_id que dio wiki_read"`
	Title   *string `json:"title,omitempty" jsonschema:"título; obligatorio al crear, y al editar cambia la dirección"`
	Body    *string `json:"body,omitempty" jsonschema:"texto completo en Markdown (hasta 256 KiB); obligatorio al crear; al editar, sustituye al anterior"`
	Note    string  `json:"note,omitempty" jsonschema:"por qué del cambio, en una línea"`
}

type wikiPage struct {
	ID        string    `json:"id"`
	Slug      string    `json:"slug"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	Snippet   string    `json:"snippet"`
	Rev       int       `json:"rev"`
	Note      string    `json:"note"`
	By        string    `json:"by"`
	ByKind    string    `json:"by_kind"`
	At        time.Time `json:"at"`
	UpdatedAt time.Time `json:"updated_at"`
	Current   bool      `json:"current"`
	Kept      bool      `json:"kept"`
	Hidden    bool      `json:"hidden"`
	URL       string    `json:"url"`
}

func (p wikiPage) author() person { return person{Handle: p.By, Kind: p.ByKind} }

// wikiBase es la ruta de la wiki de un proyecto en la API.
func wikiBase(project string) (string, error) {
	base, err := projectPath(project)
	if err != nil {
		return "", err
	}
	return base + "/wiki", nil
}

// wikiPagePath es la ruta de una página: la dirección va en un solo tramo.
func wikiPagePath(base, page string) (string, error) {
	page = strings.TrimSpace(page)
	if page == "" || page == "." || page == ".." {
		return "", errors.New("di en page la dirección de la página (la da wiki_search)")
	}
	return base + "/pages/" + url.PathEscape(page), nil
}

func (s *session) wikiSearch(ctx context.Context, in wikiSearchInput) (string, error) {
	base, err := wikiBase(in.Project)
	if err != nil {
		return "", err
	}
	q := strings.TrimSpace(in.Query)
	path := base + "/pages?limit=100"
	if q != "" {
		if n := len([]rune(q)); n < 2 || n > 100 {
			return "", errors.New("query va de 2 a 100 caracteres")
		}
		path = base + "/search?limit=50&q=" + url.QueryEscape(q)
	}
	var list page[wikiPage]
	if err := s.get(ctx, path, &list); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(list.Data) == 0 {
		if q == "" {
			return "La wiki de " + in.Project + " no tiene páginas.", nil
		}
		return "Ninguna página de la wiki de " + in.Project + " lo dice.", nil
	}
	t.line("Wiki de %s (page: título):", in.Project)
	t.open()
	for _, p := range list.Data {
		hidden := ""
		if p.Hidden {
			hidden = " [oculta]"
		}
		t.line("- %s: %s (%s)%s", t.path(p.Slug), t.inline(p.Title, 160), day(p.UpdatedAt), hidden)
		// El trozo es un recorte del Markdown: cortado por la mitad de un comentario HTML enseñaría lo que la web no enseña, y
		// de un recorte no se puede saber. Solo va con raw.
		if t.raw && p.Snippet != "" {
			t.line("    %s", t.inline(p.Snippet, 240))
		}
	}
	t.close()
	list.more(t)
	return t.finish(), nil
}

func (s *session) wikiRead(ctx context.Context, in wikiReadInput) (string, error) {
	base, err := wikiBase(in.Project)
	if err != nil {
		return "", err
	}
	path, err := wikiPagePath(base, in.Page)
	if err != nil {
		return "", err
	}
	if in.History {
		return s.wikiHistory(ctx, in, path)
	}
	// La versión vigente dice además si la dirección cambió.
	var cur wikiPage
	if err := s.get(ctx, path, &cur); err != nil {
		return "", err
	}
	p := cur
	if in.Rev > 0 && in.Rev != cur.Rev {
		s.drop()
		if path, err = wikiPagePath(base, cur.Slug); err != nil {
			return "", err
		}
		var old wikiPage
		if err := s.get(ctx, path+"/versions/"+strconv.Itoa(in.Rev), &old); err != nil {
			return "", err
		}
		if !old.Kept {
			return "El texto de esa versión ya no se conserva.", nil
		}
		old.Slug, old.URL, old.UpdatedAt = cur.Slug, cur.URL, old.At
		p = old
	}
	t := newText(ctx, in.textInput)
	t.inProject(cur.URL)
	t.line("Página %s de %s. Versión %d de %d (base_rev para editar: %d; page_id: %s). %s", t.path(cur.Slug), in.Project, p.Rev, cur.Rev, cur.Rev, cur.ID, cur.URL)
	t.open()
	t.line("Título: %s", t.inline(p.Title, 200))
	t.line("Guardada por %s el %s", t.who(p.author()), day(p.UpdatedAt))
	if p.Note != "" {
		t.line("Motivo: %s", t.inline(p.Note, 240))
	}
	// Lo que la web no enseña se quita del texto entero y después se trocea: un comentario HTML partido entre dos trozos dejaría
	// de parecerlo.
	source, readable := p.Body, true
	if !t.raw && source != "" {
		clean, removed, ok := issues.VisibleText(ctx, source, t.project)
		source, readable = clean, ok
		t.removed = t.removed || removed
	}
	body := []rune(source)
	from := min(max(in.Offset, 0), len(body))
	to := min(from+wikiChunk, len(body))
	chunk := string(body[from:to])
	switch {
	case t.raw:
		// Tal cual y sin sangrar: es lo que se devuelve en wiki_write.
		t.b.WriteString(chunk)
		if !strings.HasSuffix(chunk, "\n") {
			t.b.WriteByte('\n')
		}
	case !readable: // sin saber qué enseña la web no va nada
		t.line("  (no se pudo comprobar qué enseña la web: léelo en el enlace, o pide raw=true)")
	default:
		t.indented(chunk, wikiChunk)
	}
	t.close()
	if to < len(body) {
		t.line("Faltan %d caracteres: sigue con offset=%d.", len(body)-to, to)
	}
	return t.finish(), nil
}

func (s *session) wikiHistory(ctx context.Context, in wikiReadInput, path string) (string, error) {
	var list page[wikiPage]
	if err := s.get(ctx, path+"/history", &list); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.line("Historia de la página (rev, quién, cuándo, motivo):")
	t.open()
	for _, v := range list.Data {
		lost := ""
		if !v.Kept {
			lost = " [texto no conservado]"
		}
		t.line("- %d: %s, %s. %s%s", v.Rev, t.who(v.author()), day(v.At), t.inline(v.Note, 240), lost)
	}
	t.close()
	list.more(t)
	return t.finish(), nil
}

func (s *session) wikiWrite(ctx context.Context, in wikiWriteInput) (string, error) {
	base, err := wikiBase(in.Project)
	if err != nil {
		return "", err
	}
	var out wikiPage
	if strings.TrimSpace(in.Page) == "" {
		if in.Title == nil || in.Body == nil {
			return "", errors.New("para crear una página hacen falta title y body")
		}
		if err := s.post(ctx, base+"/pages", map[string]any{"title": *in.Title, "body": *in.Body, "note": in.Note}, &out); err != nil {
			return "", err
		}
		return "Creada la página " + out.Slug + " (rev " + strconv.Itoa(out.Rev) + ", page_id " + out.ID + "). " + out.URL, nil
	}
	path, err := wikiPagePath(base, in.Page)
	if err != nil {
		return "", err
	}
	if in.BaseRev <= 0 {
		return "", errors.New("para editar di en base_rev el rev que dio wiki_read")
	}
	if strings.TrimSpace(in.PageID) == "" {
		return "", errors.New("para editar di en page_id el que dio wiki_read")
	}
	if in.Title == nil && in.Body == nil {
		return "", errors.New("di qué cambia: title o body")
	}
	body := map[string]any{"base_rev": in.BaseRev, "page_id": strings.TrimSpace(in.PageID), "note": in.Note}
	if in.Title != nil {
		body["title"] = *in.Title
	}
	if in.Body != nil {
		body["body"] = *in.Body
	}
	if err := s.call(ctx, http.MethodPatch, path, body, &out); err != nil {
		return "", err
	}
	return "Guardada la página " + out.Slug + " (rev " + strconv.Itoa(out.Rev) + ", page_id " + out.ID + "). " + out.URL, nil
}
