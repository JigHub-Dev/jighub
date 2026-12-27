package mcpsrv

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"jighub/internal/issues"
	"jighub/internal/md"
)

// La wiki del proyecto para un agente: buscar, leer y escribir, sobre las mismas rutas de la API. Todo lo escrito en una página
// (título, motivo, autor y texto) va entre las marcas de texto ajeno.

// wikiChunk es cuánto texto de una página se entrega por llamada; el resto se pide con `offset`.
const wikiChunk = 40000

type wikiSearchInput struct {
	Project string `json:"project,omitempty" jsonschema:"org/proyecto; vacío (con query): las wikis de todos los proyectos que alcanza el token"`
	Org     string `json:"org,omitempty" jsonschema:"sin project: solo las wikis de los proyectos de esa organización"`
	Query   string `json:"query,omitempty" jsonschema:"2 a 100 caracteres; todas las palabras o «frase»; vacío: el índice"`
	Deleted bool   `json:"deleted,omitempty" jsonschema:"true: las páginas borradas que puedes restaurar; sin query ni folder"`
	Folder  string `json:"folder,omitempty" jsonschema:"en el índice (sin query): solo las páginas de esa carpeta, la de los títulos «carpeta / nombre»"`
	cursorInput
	textInput
}

type wikiReadInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Page    string `json:"page" jsonschema:"dirección de la página (la da wiki_search)"`
	Rev     int    `json:"rev,omitempty" jsonschema:"una versión anterior"`
	History bool   `json:"history,omitempty" jsonschema:"true: en vez del texto, la historia de versiones"`
	Offset  int    `json:"offset,omitempty" jsonschema:"desde qué carácter seguir leyendo una página larga"`
	Section string `json:"section,omitempty" jsonschema:"solo ese apartado: el texto de un encabezado o su ancla"`
	cursorInput
	textInput
}

type wikiWriteInput struct {
	Project string  `json:"project" jsonschema:"org/proyecto"`
	Page    string  `json:"page,omitempty" jsonschema:"dirección de la página que se edita; vacío: se crea una nueva"`
	BaseRev int     `json:"base_rev,omitempty" jsonschema:"al editar, el rev que dio wiki_read"`
	PageID  string  `json:"page_id,omitempty" jsonschema:"al editar, el page_id que dio wiki_read"`
	Title   *string `json:"title,omitempty" jsonschema:"título; obligatorio al crear, y al editar cambia la dirección"`
	Body    *string `json:"body,omitempty" jsonschema:"texto completo en Markdown (hasta 256 KiB); obligatorio al crear; al editar, sustituye al anterior"`
	Append  *string `json:"append,omitempty" jsonschema:"al editar, texto que se añade al final sin reenviar la página; no va junto a body"`
	// Edits ahorra reenviar una página larga para cambiar unas líneas.
	Edits []writeEdit `json:"edits,omitempty" jsonschema:"al editar, en vez de body: cambiar trozos de la página sin reenviarla, en orden (copia old de wiki_read con raw=true)"`
	// Section cambia un apartado sin reenviar el resto.
	Section string `json:"section,omitempty" jsonschema:"al editar, cambiar solo ese apartado (título o ancla): body es su texto nuevo"`
	Note    string `json:"note,omitempty" jsonschema:"por qué del cambio, en una línea"`
	idemInput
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
	Pinned    bool      `json:"pinned"`
	URL       string    `json:"url"`
	Headings  []struct {
		ID   string `json:"id"`
		Text string `json:"text"`
		Sub  bool   `json:"sub"`
	} `json:"headings"`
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
	if strings.TrimSpace(in.Project) == "" {
		return s.wikiSearchAll(ctx, in)
	}
	base, err := wikiBase(in.Project)
	if err != nil {
		return "", err
	}
	if in.Deleted {
		if strings.TrimSpace(in.Query) != "" || strings.TrimSpace(in.Folder) != "" {
			return "", errors.New("las borradas se listan enteras: deleted=true va sin query ni folder")
		}
		return s.wikiDeletedList(ctx, in, base)
	}
	q := strings.TrimSpace(in.Query)
	path := base + "/pages?limit=100"
	if f := strings.TrimSpace(in.Folder); f != "" {
		path += "&folder=" + url.QueryEscape(f)
	}
	if q != "" {
		if n := len([]rune(q)); n < 2 || n > 100 {
			return "", errors.New("query va de 2 a 100 caracteres")
		}
		path = base + "/search?limit=50&q=" + url.QueryEscape(q)
	}
	var list page[wikiPage]
	if err := s.get(ctx, withCursor(path, in.Cursor), &list); err != nil {
		return "", err
	}
	t := s.sheet(ctx, in.textInput)
	if len(list.Data) == 0 {
		if q == "" {
			return fmt.Sprintf(t.dice("La wiki de %s no tiene páginas."), in.Project), nil
		}
		return fmt.Sprintf(t.dice("Ninguna página de la wiki de %s lo dice."), in.Project), nil
	}
	t.line("Wiki de %s (page: título):", in.Project)
	t.open()
	for _, p := range list.Data {
		hidden := ""
		if p.Hidden {
			hidden = t.dice(" [oculta]")
		}
		if p.Pinned {
			hidden += t.dice(" [fijada]")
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
	if q != "" && list.Next == "" && len(list.Data) == 50 { // la búsqueda de un proyecto no da más
		t.line("(salen como mucho 50 páginas: añade palabras para acotar)")
	}
	return t.finish(), nil
}

// wikiSearchAll es wiki_search sin project: las wikis de todos los proyectos que alcanza el token.
func (s *session) wikiSearchAll(ctx context.Context, in wikiSearchInput) (string, error) {
	query := strings.TrimSpace(in.Query)
	if in.Deleted || query == "" {
		return "", errors.New("sin project solo se busca: di en query qué buscas (el índice y las borradas piden project)")
	}
	q := url.Values{"q": {query}, "limit": {"30"}}
	if v := strings.TrimSpace(in.Org); v != "" {
		q.Set("org", v)
	}
	var list page[struct {
		wikiPage
		Org     string `json:"org"`
		Project string `json:"project"`
	}]
	if err := s.get(ctx, withCursor("/api/v1/search/wiki?"+q.Encode(), in.Cursor), &list); err != nil {
		return "", err
	}
	t := s.sheet(ctx, in.textInput)
	if len(list.Data) == 0 {
		return t.dice("Ninguna página de las wikis a tu alcance lo dice."), nil
	}
	t.line("Páginas de wiki (proyecto, page, título); se leen con wiki_read(project, page):")
	t.open()
	for _, p := range list.Data {
		t.line("- %s/%s %s: %s (%s)", p.Org, p.Project, t.path(p.Slug), t.inline(p.Title, 160), day(p.UpdatedAt))
		if t.raw && p.Snippet != "" { // como en la de un proyecto: el trozo, solo con raw
			t.line("    %s", t.inline(p.Snippet, 240))
		}
	}
	t.close()
	t.moreAfter(list.Next)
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
	if in.History || in.Cursor != "" { // el cursor solo lo da la historia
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
			return s.ficha("El texto de esa versión ya no se conserva."), nil
		}
		old.Slug, old.URL, old.UpdatedAt = cur.Slug, cur.URL, old.At
		p = old
	}
	t := s.sheet(ctx, in.textInput)
	t.inProject(cur.URL)
	t.line("Página %s de %s. Versión %d de %d (base_rev para editar: %d; page_id: %s). %s", t.path(cur.Slug), in.Project, p.Rev, cur.Rev, cur.Rev, cur.ID, cur.URL)
	t.open()
	t.line("Título: %s", t.inline(p.Title, 200))
	t.line("Guardada por %s el %s", t.who(p.author()), day(p.UpdatedAt))
	if p.Note != "" {
		t.line("Motivo: %s", t.inline(p.Note, 240))
	}
	// El índice es de la versión vigente y va al empezar a leer: con él se enlaza a un apartado.
	if len(cur.Headings) > 0 && p.Rev == cur.Rev && in.Offset <= 0 {
		t.line("Apartados (el ancla va tras la dirección de la página):")
		for _, h := range cur.Headings[:min(len(cur.Headings), 60)] {
			sangria := ""
			if h.Sub {
				sangria = "  "
			}
			t.line("  %s- %s (#%s)", sangria, t.inline(h.Text, 120), t.inline(h.ID, 120))
		}
	}
	// Lo que la web no enseña se quita del texto entero y después se trocea: un comentario HTML partido entre dos trozos dejaría
	// de parecerlo.
	source, readable := p.Body, true
	if !t.raw && source != "" {
		clean, removed, ok := issues.VisibleText(ctx, source, t.project)
		source, readable = clean, ok
		t.removed = t.removed || removed
	}
	// El apartado se corta del texto ya limpio, por lo mismo que los trozos.
	if name := strings.TrimSpace(in.Section); name != "" && readable {
		all := md.SourceSections(source)
		found := md.FindSection(all, name)
		if len(found) != 1 {
			t.close()
			t.line("Ningún apartado, o más de uno, se llama así (coinciden %d). Los de la página:", len(found))
			t.open()
			for _, sec := range all[:min(len(all), 60)] {
				t.line("%s %s", strings.Repeat("#", sec.Level), t.inline(sec.Title, 120))
			}
			t.close()
			t.line("Di en section uno de ellos; con dos iguales, su ancla (el segundo acaba en «-1»).")
			return t.finish(), nil
		}
		t.line("  (solo el apartado pedido; para cambiarlo: wiki_write con section y body)")
		source = source[found[0].Start:found[0].End]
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
		if name := strings.TrimSpace(in.Section); name != "" {
			t.line("Faltan %d caracteres del apartado: sigue con section=%q y offset=%d (offset cuenta dentro del apartado).", len(body)-to, t.inline(name, 120), to)
		} else {
			t.line("Faltan %d caracteres: sigue con offset=%d.", len(body)-to, to)
		}
	}
	return t.finish(), nil
}

func (s *session) wikiHistory(ctx context.Context, in wikiReadInput, path string) (string, error) {
	var list page[wikiPage]
	if err := s.get(ctx, withCursor(path+"/history", in.Cursor), &list); err != nil {
		return "", err
	}
	t := s.sheet(ctx, in.textInput)
	t.line("Historia de la página (rev, quién, cuándo, motivo):")
	t.open()
	for _, v := range list.Data {
		lost := ""
		if !v.Kept {
			lost = t.dice(" [texto no conservado]")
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
		if len(in.Edits) > 0 {
			return "", errors.New("edits cambia una página que ya existe: di page, o crea la página con title y body")
		}
		if in.Title == nil || in.Body == nil {
			return "", errors.New("para crear una página hacen falta title y body")
		}
		if err := s.post(ctx, base+"/pages", map[string]any{"title": *in.Title, "body": *in.Body, "note": in.Note}, &out); err != nil {
			return "", err
		}
		return "Creada la página " + out.Slug + " (rev " + strconv.Itoa(out.Rev) + ", page_id " + out.ID + "). " + out.URL + s.deshacer("wiki_delete la quita (se recupera con wiki_restore)"), nil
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
	if in.Section != "" && (in.Body == nil || in.Append != nil || len(in.Edits) > 0) {
		return "", errors.New("con section, el texto nuevo del apartado va en body, sin append ni edits")
	}
	if in.Title == nil && in.Body == nil && in.Append == nil && len(in.Edits) == 0 {
		return "", errors.New("di qué cambia: title, body, append o edits")
	}
	body := map[string]any{"base_rev": in.BaseRev, "page_id": strings.TrimSpace(in.PageID), "note": in.Note}
	if in.Title != nil {
		body["title"] = *in.Title
	}
	if in.Body != nil {
		body["body"] = *in.Body
	}
	if in.Append != nil {
		body["append"] = *in.Append
	}
	if len(in.Edits) > 0 {
		body["edits"] = in.Edits
	}
	if in.Section != "" {
		body["section"] = in.Section
	}
	if err := s.call(ctx, http.MethodPatch, path, body, &out); err != nil {
		return "", wikiConflict(err, in.Page, in.BaseRev)
	}
	moved := ""
	if out.Slug != "" && out.Slug != strings.TrimSpace(in.Page) {
		moved = "\nSu dirección es ahora " + out.Slug + " (la anterior sigue llevando a ella). Las páginas que la enlazan siguen con el nombre viejo: " +
			"wiki_update_links con page " + out.Slug + " las cambia."
	}
	return "Guardada la página " + out.Slug + " (rev " + strconv.Itoa(out.Rev) + ", page_id " + out.ID + "). " + out.URL + moved +
		s.deshacer("wiki_restore con rev="+strconv.Itoa(in.BaseRev)+" y base_rev="+strconv.Itoa(out.Rev)+" vuelve a como estaba"), nil
}

// wikiConflict añade a un choque de versiones de una página cómo ver qué cambió y seguir.
func wikiConflict(err error, page string, baseRev int) error {
	var ae *apiError
	if !errors.As(err, &ae) || ae.Code != "version_changed" {
		return err
	}
	return fmt.Errorf("%w\nPara ver qué cambió: wiki_compare con page %q y from=%d. Después, wiki_read con raw=true y repite con el rev y el page_id de ahora",
		err, strings.TrimSpace(page), baseRev)
}
