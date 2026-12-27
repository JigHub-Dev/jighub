package migrate

// La wiki de GitLab, Gitea y Forgejo, que se lee por su API (la de GitHub y la de Bitbucket solo existen como
// repositorio git, y el servidor no clona). Entran las páginas en markdown, con los enlaces entre ellas cambiados a las
// direcciones de aquí, y sus imágenes se copian (copiar.go). Una página que ya existe no se toca.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"strings"
	"unicode/utf8"

	"jighub/internal/authz"
	"jighub/internal/issueimport"
	"jighub/internal/md"
	"jighub/internal/wiki"
)

// maxWikiBytes es el texto que se junta de una wiki antes de guardarla.
const maxWikiBytes = 32 << 20

// SourcePage es una página de la wiki del origen.
type SourcePage struct {
	Path  string // su dirección en la wiki del origen: «home», «guia/instalar», «Otra-Pagina»
	Title string
	Body  string
	Why   string // por qué no se puede traer; vacío si se puede
}

// WikiSource lo cumple un Provider que sabe leer la wiki por la API.
type WikiSource interface {
	// WikiVisibility dice quién lee la wiki en el origen (public, internal o private); vacío es que no hay wiki.
	WikiVisibility(ctx context.Context) (string, error)
	WikiPages(ctx context.Context, fn func(SourcePage) error) error
}

// ---- GitLab ----

// WikiVisibility implementa WikiSource.
func (g *GitLab) WikiVisibility(ctx context.Context) (string, error) {
	in, err := g.projectInfo(ctx)
	if err != nil {
		return "", err
	}
	if (in.WikiEnabled != nil && !*in.WikiEnabled) || in.WikiAccess == "disabled" {
		return "", nil
	}
	if in.WikiAccess == "private" { // solo los miembros, aunque el proyecto sea público
		return "private", nil
	}
	if in.Visibility == "public" || in.Visibility == "internal" {
		return in.Visibility, nil
	}
	return "private", nil
}

// WikiPages implementa WikiSource: la lista sin texto y, de cada página, la suya.
func (g *GitLab) WikiPages(ctx context.Context, fn func(SourcePage) error) error {
	type entry struct {
		Slug   string `json:"slug"`
		Title  string `json:"title"`
		Format string `json:"format"`
	}
	var list []entry
	// GitLab entrega la lista entera de una vez.
	err := g.gl.List(ctx, "/wikis", wiki.MaxPages*4, func(raw json.RawMessage) error {
		var p entry
		if err := json.Unmarshal(raw, &p); err != nil {
			return err
		}
		list = append(list, p)
		return nil
	})
	if errors.Is(err, issueimport.ErrNotFound) {
		return nil
	}
	if err != nil {
		return wrap(err)
	}
	for _, p := range list {
		out := SourcePage{Path: issueimport.Clip(p.Slug, 300), Title: issueimport.Clip(p.Title, 500)}
		switch {
		case p.Format != "" && p.Format != "markdown":
			out.Why = "está escrita en " + issueimport.Clip(p.Format, 20) + " y la wiki de aquí es markdown" // idioma: no (informe de la migración, se guarda)
		case !safePagePath(p.Slug):
			out.Why = "su dirección no es válida" // idioma: no (informe de la migración, se guarda)
		default:
			var page struct {
				Content string `json:"content"`
			}
			err := g.gl.GetJSON(ctx, "/wikis/"+url.PathEscape(p.Slug), nil, &page)
			switch {
			case errors.Is(err, issueimport.ErrNotFound), errors.Is(err, issueimport.ErrLimit) && !errors.Is(err, issueimport.ErrBudget):
				out.Why = "no se pudo leer" // idioma: no (informe de la migración, se guarda)
			case err != nil:
				return wrap(err)
			}
			out.Body = page.Content
		}
		if err := fn(out); err != nil {
			return err
		}
	}
	return nil
}

// safePagePath rechaza lo que, puesto en una dirección de la API, podría llevar a otra parte.
func safePagePath(p string) bool {
	if p == "" || len(p) > 300 || strings.ContainsRune(p, '\\') {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// ---- Gitea y Forgejo ----

// WikiVisibility implementa WikiSource.
func (g *Gitea) WikiVisibility(ctx context.Context) (string, error) {
	in, err := g.repository(ctx)
	if err != nil {
		return "", err
	}
	if off(in.HasWiki) || off(in.HasWikiContents) || in.ExternalWiki != nil {
		return "", nil
	}
	return in.Visibility(), nil
}

// WikiPages implementa WikiSource.
func (g *Gitea) WikiPages(ctx context.Context, fn func(SourcePage) error) error {
	type entry struct {
		Title string `json:"title"`
		Sub   string `json:"sub_url"`
	}
	var list []entry
	err := g.gt.Items(ctx, "/wiki/pages", nil, func(raw json.RawMessage) error {
		var p entry
		if err := json.Unmarshal(raw, &p); err != nil {
			return err
		}
		if len(list) <= wiki.MaxPages*4 {
			list = append(list, p)
		}
		return nil
	})
	if errors.Is(err, issueimport.ErrNotFound) { // una wiki sin páginas
		return nil
	}
	if err != nil {
		return wrap(err)
	}
	for _, p := range list {
		name, uerr := url.PathUnescape(p.Sub)
		out := SourcePage{Path: issueimport.Clip(name, 300), Title: issueimport.Clip(p.Title, 500)}
		if uerr != nil || !safePagePath(name) || strings.Contains(name, "/") {
			out.Why = "su dirección no es válida" // idioma: no (informe de la migración, se guarda)
		} else {
			var page struct {
				Content string `json:"content_base64"`
			}
			err := g.gt.GetJSON(ctx, "/wiki/page/"+url.PathEscape(name), nil, &page)
			switch {
			case errors.Is(err, issueimport.ErrNotFound), errors.Is(err, issueimport.ErrLimit) && !errors.Is(err, issueimport.ErrBudget):
				out.Why = "no se pudo leer" // idioma: no (informe de la migración, se guarda)
			case err != nil:
				return wrap(err)
			default:
				b, derr := base64.StdEncoding.DecodeString(page.Content)
				if derr != nil {
					out.Why = "no se pudo leer" // idioma: no (informe de la migración, se guarda)
				}
				out.Body = string(b)
			}
		}
		if err := fn(out); err != nil {
			return err
		}
	}
	return nil
}

// ---- la pieza ----

// wikiKey deja una dirección o un nombre de página del origen como se comparan: sin mayúsculas, con guiones por espacios.
func wikiKey(p string) string {
	p = strings.Trim(strings.TrimPrefix(strings.TrimSpace(p), "./"), "/")
	return strings.ToLower(strings.ReplaceAll(p, " ", "-"))
}

// wikiTitles da a cada página un título con una dirección que no tenga otra del mismo lote: dos «instalar» de carpetas
// distintas no pueden quedar en una.
func wikiTitles(pages []SourcePage) []string {
	taken := map[string]bool{}
	out := make([]string, len(pages))
	for i, p := range pages {
		title := strings.Join(strings.Fields(p.Title), " ")
		if title == "" {
			title = strings.ReplaceAll(path.Base(p.Path), "-", " ")
		}
		fit := func(t string, room int) string {
			if utf8.RuneCountInString(t) > room {
				t = strings.TrimSpace(string([]rune(t)[:room]))
			}
			return t
		}
		t := fit(title, wiki.MaxTitle)
		if taken[md.WikiSlug(t)] {
			t = fit(strings.ReplaceAll(strings.ReplaceAll(p.Path, "-", " "), "/", " - "), wiki.MaxTitle)
		}
		for n := 2; taken[md.WikiSlug(t)] && n < wiki.MaxPages+2; n++ {
			t = fmt.Sprintf("%s %d", fit(title, wiki.MaxTitle-6), n)
		}
		taken[md.WikiSlug(t)] = true
		out[i] = t
	}
	return out
}

// wikiTarget busca a qué página de la wiki apunta un enlace escrito en la página from.
func wikiTarget(dest, from string, known map[string]string) (title, fragment string, ok bool) {
	dest, fragment, _ = strings.Cut(dest, "#")
	if fragment != "" {
		fragment = "#" + fragment
	}
	// Las direcciones completas no se tocan; las que empiezan por «/» solo si son las de la propia wiki.
	if dest == "" || strings.HasPrefix(dest, "//") || strings.Contains(dest, ":") {
		return "", "", false
	}
	if strings.HasPrefix(dest, "/") {
		at := -1
		for _, mark := range []string{"/-/wikis/", "/wikis/", "/wiki/"} {
			if i := strings.Index(dest, mark); i >= 0 {
				at = i + len(mark)
				break
			}
		}
		if at < 0 {
			return "", "", false
		}
		dest, from = dest[at:], ""
	}
	if d, err := url.PathUnescape(dest); err == nil {
		dest = d
	}
	dest = strings.TrimSuffix(dest, ".md")
	for _, k := range []string{wikiKey(path.Join(path.Dir(from), dest)), wikiKey(dest)} {
		if t, found := known[k]; found {
			return t, fragment, true
		}
	}
	return "", "", false
}

// rewriteWiki cambia los enlaces entre páginas a las direcciones de aquí; lo demás queda como estaba.
func rewriteWiki(ctx context.Context, body, from string, known map[string]string) (string, error) {
	refs, err := md.WikiRefs(ctx, body)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	done := 0
	for _, ref := range refs {
		var with string
		switch ref.Kind {
		case md.WikiRefDest:
			t, frag, ok := wikiTarget(ref.Text, from, known)
			if !ok {
				continue
			}
			with = md.WikiSlug(t) + frag
		case md.WikiRefBrackets:
			// El origen escribe [[texto|página]] y aquí es [[Página|texto]].
			text, target, piped := strings.Cut(ref.Text, "|")
			if !piped {
				target, text = text, ""
			}
			t, _, ok := wikiTarget(strings.TrimSpace(target), from, known)
			if !ok || strings.ContainsAny(t, "[]|") {
				continue
			}
			with = "[[" + t + "]]"
			if text = strings.TrimSpace(text); text != "" && text != t {
				with = "[[" + t + "|" + text + "]]"
			}
		default:
			continue
		}
		b.WriteString(body[done:ref.Start])
		b.WriteString(with)
		done = ref.End
	}
	b.WriteString(body[done:])
	return b.String(), nil
}

var errWikiFull = errors.New("la wiki no cabe entera") // idioma: no (informe de la migración, se guarda)

func (r *runner) wikiPiece(ctx context.Context, pr *progress) error {
	src, ok := r.prov.(WikiSource)
	if !ok || r.s.Wiki == nil || r.user == nil {
		pr.detail = "No hay wiki que traer por la API de este origen" // idioma: no (informe de la migración, se guarda)
		return nil
	}
	proj, err := r.s.Q.GetProjectByID(ctx, r.proj.ID)
	if err != nil {
		return err
	}
	// Un token que no llega a la wiki no tumba el resto. Sin token, la pieza se omite y lo dice (skipWithoutToken).
	denied := func(err error) error {
		var pe *PermanentError
		if !errors.As(err, &pe) || r.m.TokenSealed == nil {
			return err
		}
		pr.detail = "No se trajo la wiki: " + r.label() + " no dejó leerla. " + oneLine(pe.Msg) // idioma: no (informe de la migración, se guarda)
		r.addNote(ctx, PieceWiki, "", pr.detail, "", "")
		return nil
	}
	origin, err := src.WikiVisibility(ctx)
	if err != nil {
		return denied(err)
	}
	if origin == "" {
		pr.detail = "El origen no tiene wiki" // idioma: no (informe de la migración, se guarda)
		return nil
	}
	if wouldExpose(proj.Visibility, origin) {
		pr.detail = "No se trajo la wiki: en " + r.label() + " la lee menos gente que este proyecto" // idioma: no (informe de la migración, se guarda)
		r.addNote(ctx, PieceWiki, "", pr.detail+".", "", "")
		return nil
	}
	var pages []SourcePage
	bytes := 0
	err = src.WikiPages(ctx, func(p SourcePage) error {
		pr.total++
		switch {
		case p.Why == "" && len(p.Body) > wiki.MaxBody:
			p.Why = "pasa de 256 KiB" // idioma: no (informe de la migración, se guarda)
		case p.Why == "" && strings.TrimSpace(p.Body) == "":
			p.Why = "está vacía" // idioma: no (informe de la migración, se guarda)
		}
		if p.Why != "" {
			pr.failed++
			r.addNote(ctx, PieceWiki, p.Path, "No se trajo: "+p.Why+".", "", "") // idioma: no (informe de la migración, se guarda)
			return pr.tick(ctx)
		}
		if len(pages) >= wiki.MaxPages || bytes+len(p.Body) > maxWikiBytes {
			return errWikiFull
		}
		bytes += len(p.Body)
		p.Body = strings.ToValidUTF8(strings.ReplaceAll(p.Body, "\x00", ""), "\uFFFD")
		pages = append(pages, p)
		return pr.tick(ctx)
	})
	if errors.Is(err, errWikiFull) {
		r.addNote(ctx, PieceWiki, "", fmt.Sprintf("Quedó fuera: solo caben %d páginas o %d MiB de texto.", wiki.MaxPages, maxWikiBytes>>20), "", "") // idioma: no (informe de la migración, se guarda)
	} else if err != nil {
		return denied(err)
	}
	if len(pages) == 0 {
		return nil
	}
	titles := wikiTitles(pages)
	known := map[string]string{}
	drafts := make([]wiki.Draft, len(pages))
	for i, p := range pages {
		known[wikiKey(p.Path)] = titles[i]
		drafts[i] = wiki.Draft{Title: titles[i], Body: p.Body, Note: "Importada de " + r.label(), Source: r.m.Source} // idioma: no (informe de la migración, se guarda)
	}
	for i, p := range pages { // «[[Nombre de página]]» nombra por el título
		if k := wikiKey(p.Title); known[k] == "" {
			known[k] = titles[i]
		}
	}
	u, err := r.s.Q.GetUser(ctx, *r.user)
	if err != nil {
		return err
	}
	who := wiki.Who{User: u, Actor: authz.ActorOf(u)}
	// Las que ya estaban como vinieron pueden tener imágenes sin copiar (un corte, una espera del origen): se completan
	// antes de traer las demás, para no pedir dos veces las de las nuevas.
	completed, err := r.s.Wiki.Complete(ctx, r.proj, who, r.m.Source, func(ctx context.Context, title, body string) (string, error) {
		if err := pr.tick(ctx); err != nil {
			return "", err
		}
		return r.wikiAssets(ctx, who, title, body), nil
	})
	var denial *wiki.Error
	if err != nil && !errors.As(err, &denial) { // sin permiso lo dice la importación, que viene ahora
		return err
	}
	res, err := r.s.Wiki.Import(ctx, r.proj, who, drafts, func(ctx context.Context, i int, body string) (string, error) {
		body, err := rewriteWiki(ctx, body, pages[i].Path, known)
		if err != nil {
			return "", err
		}
		return r.wikiAssets(ctx, who, pages[i].Path, body), nil
	})
	pr.created, pr.existing = res.Created, res.Existing
	pr.failed += len(res.Skipped)
	for _, s := range res.Skipped {
		r.addNote(ctx, PieceWiki, s.Title, "No se trajo: "+oneLine(s.Why), "", "") // idioma: no (informe de la migración, se guarda)
	}
	var we *wiki.Error
	if errors.As(err, &we) { // sin permiso de wiki, archivado o llena: las demás piezas siguen
		r.addNote(ctx, PieceWiki, "", "La wiki no entró entera: "+we.Msg, "", "") // idioma: no (informe de la migración, se guarda)
		pr.detail = we.Msg
		return nil
	}
	if err == nil {
		pr.detail = "Las imágenes y los archivos que enlazan sus páginas se copian; lo que no entra sigue en el origen y queda anotado" // idioma: no (informe de la migración, se guarda)
		if completed > 0 {
			pr.detail += fmt.Sprintf(". Se completaron copias que faltaban en %d %s", completed, pluralWord(completed, "página que ya estaba", "páginas que ya estaban")) // idioma: no (informe de la migración, se guarda)
		}
	}
	return err
}
