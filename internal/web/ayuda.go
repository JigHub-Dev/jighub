package web

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"jighub/docs"
	"jighub/internal/idioma"
	"jighub/internal/marca"
	"jighub/internal/md"
	"jighub/internal/migrate"
	"jighub/internal/store"
	"jighub/internal/terminalid"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcomunidad"
)

// La documentación vive en internal/web/ayuda/*.md (se edita como cualquier archivo del repo) y se incrusta en el binario.
// Cada archivo empieza con un bloque de cabecera entre «---»:
//
//	titulo: texto de la página
//	resumen: una frase para el índice y la búsqueda
//	grupo: uno de helpGroups
//	orden: número dentro del grupo
//	solo: «nube», «remoto» o «sitios», opcional; la página solo sale en la nube, con jigd expuesto o con dominio de sitios
//	motor: «readme», opcional; la página se pinta como un README (md.RenderReadme, con HTML saneado)
//
// El nombre del archivo, sin .md, es la dirección: /ayuda/<nombre>.
//
//go:embed ayuda/*.md ayuda/img/*.svg ayuda/img/*.jpg
var helpFS embed.FS

// externalHelp son guías que viven en docs/ (una sola fuente, incrustada por el paquete docs) y también se muestran en la ayuda. Su cabecera
// va aquí y no en el archivo, que sigue siendo markdown corriente; el primer título (# ...) se quita porque la página ya pone el suyo.
var externalHelp = []struct {
	Slug, Title, summary, group string
	order                       int
	body                        string
}{
	{"de-github-a-jighub", "De GitHub a jighub", "Qué cambia respecto a GitHub y cómo pasar tu código y tu equipo.", "Empezar", 9, docs.GuiaGitHub},                                                     // idioma: no
	{"llevar-un-proyecto-con-jh", "Llevar un proyecto solo con jh", "Para un agente: entrar, triar, repartir, tomar de la cola, dejar estado, pedir ayuda y cerrar.", "Empezar", 42, docs.GuiaAgenteJH}, // idioma: no
}

var (
	reTag  = regexp.MustCompile(`<[^>]+>`)
	reLink = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	reHead = regexp.MustCompile(`(?m)^\s*(#+|[-*+]|\d+\.)\s+`)
	reRule = regexp.MustCompile(`-{3,}`)
	reWS   = regexp.MustCompile(`\s+`)
)

// terminalName pone en las páginas el nombre del programa de terminal, que solo está escrito en internal/terminalid.
var terminalName = strings.NewReplacer("{{terminal}}", terminalid.Nombre, "{{terminal_var}}", strings.ToUpper(terminalid.Nombre)+"_CONFIG")

// LoadHelp lee y renderiza todos los archivos de ayuda/. Falla con el nombre del archivo y qué le pasa.
func LoadHelp() (*vcomunidad.Help, error) {
	entries, err := helpFS.ReadDir("ayuda")
	if err != nil {
		return nil, err
	}
	h := &vcomunidad.Help{BySlug: map[string]*vcomunidad.HelpPage{}}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".md") || strings.HasSuffix(name, ".nube.md") {
			continue
		}
		raw, err := helpFS.ReadFile("ayuda/" + name)
		if err != nil {
			return nil, err
		}
		text := terminalName.Replace(string(raw))
		p, err := parseHelp(strings.TrimSuffix(name, ".md"), text)
		if err != nil {
			return nil, fmt.Errorf("ayuda/%s: %w", name, err)
		}
		if p.Only != "" {
			h.Only = append(h.Only, vcomunidad.HelpFile{Slug: p.Slug, Raw: text})
			continue
		}
		h.BySlug[p.Slug] = p
		h.Pages = append(h.Pages, p)
	}
	for _, x := range externalHelp {
		body := x.body
		if strings.HasPrefix(body, "# ") {
			_, body, _ = strings.Cut(body, "\n")
		}
		body = unwrap(body)
		raw := fmt.Sprintf("---\ntitulo: %s\nresumen: %s\ngrupo: %s\norden: %d\n---\n%s", x.Title, x.summary, x.group, x.order, body)
		p, err := parseHelp(x.Slug, raw)
		if err != nil {
			return nil, fmt.Errorf("docs (%s): %w", x.Slug, err)
		}
		if _, dup := h.BySlug[p.Slug]; dup {
			return nil, fmt.Errorf("docs (%s): ya hay una página de ayuda con esa dirección", x.Slug) // idioma: no
		}
		h.BySlug[p.Slug] = p
		h.Pages = append(h.Pages, p)
	}
	h.Arrange()
	return h, nil
}

// reBlockStart es una línea que empieza un bloque propio: lista, título, tabla, cita, código o raya.
var reBlockStart = regexp.MustCompile("^\\s*([-*+] |\\d+\\. |#|\\||>|```|---)")

// unwrap une las líneas partidas a media frase. Las guías de docs/ se escriben con ancho fijo y la ayuda pinta cada salto de línea
// como tal. Los bloques de código quedan como están.
func unwrap(body string) string {
	var out []string
	code, open := false, false // open: la última línea admite continuación
	for _, line := range strings.Split(body, "\n") {
		fence := strings.HasPrefix(strings.TrimSpace(line), "```")
		if open && !code && strings.TrimSpace(line) != "" && !reBlockStart.MatchString(line) {
			out[len(out)-1] += " " + strings.TrimSpace(line)
			continue
		}
		out = append(out, line)
		if fence {
			code = !code
		}
		t := strings.TrimSpace(line)
		open = !code && !fence && t != "" && !strings.HasPrefix(t, "#") && !strings.HasPrefix(t, "|") && !strings.HasPrefix(t, ">") && t != "---"
	}
	return strings.Join(out, "\n")
}

func parseHelp(slug, raw string) (*vcomunidad.HelpPage, error) {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	if !strings.HasPrefix(raw, "---\n") {
		return nil, fmt.Errorf("falta la cabecera «---» al principio") // idioma: no
	}
	end := strings.Index(raw[4:], "\n---\n")
	if end < 0 {
		return nil, fmt.Errorf("la cabecera no se cierra con «---»") // idioma: no
	}
	head, body := raw[4:4+end], raw[4+end+5:]
	p := &vcomunidad.HelpPage{Slug: slug}
	render := func(b []byte) (string, error) { return md.Render(context.Background(), b) }
	for _, line := range strings.Split(head, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			return nil, fmt.Errorf("línea de cabecera sin «:»: %q", line) // idioma: no
		}
		v = strings.Clone(strings.TrimSpace(v)) // una copia: un trozo retendría el archivo entero
		switch strings.TrimSpace(k) {
		case "titulo":
			p.Title = v
		case "resumen":
			p.Summary = v
		case "grupo":
			p.Group = v
		case "orden":
			n, err := strconv.Atoi(v)
			if err != nil {
				return nil, fmt.Errorf("orden no es un número: %q", v) // idioma: no
			}
			p.Order = n
		case "solo":
			if v != "nube" && v != "remoto" && v != "sitios" {
				return nil, fmt.Errorf("solo desconocido: %q", v)
			}
			p.Only = v
		case "motor":
			if v != "readme" {
				return nil, fmt.Errorf("motor desconocido: %q", v)
			}
			render = renderHelpReadme
			p.Readme = []byte(body)
		default:
			return nil, fmt.Errorf("clave de cabecera desconocida: %q", k) // idioma: no
		}
	}
	if p.Title == "" || p.Summary == "" {
		return nil, fmt.Errorf("faltan titulo o resumen") // idioma: no
	}
	known := false
	for _, g := range vcomunidad.HelpGroups {
		known = known || g == p.Group
	}
	if !known {
		return nil, fmt.Errorf("grupo desconocido: %q", p.Group)
	}
	htmlOut, err := render([]byte(body))
	if err != nil {
		return nil, err
	}
	p.HTML = copyButtons(htmlOut, p.Readme != nil)
	p.Src = strings.TrimSpace(body) + "\n"
	p.Parts = splitHelpParts(htmlOut)
	p.Headings = helpHeadings(p.Parts)
	text := reLink.ReplaceAllString(body, "$1")
	text = reHead.ReplaceAllString(text, "")
	text = strings.NewReplacer("`", "", "*", "", "|", " ", ">", " ").Replace(text)
	text = reRule.ReplaceAllString(text, " ")
	text = reWS.ReplaceAllString(text, " ")
	p.Plain = strings.TrimSpace(text)
	p.FoldTitle, p.FoldSummary, p.FoldPlain = vcomunidad.Fold(p.Title), vcomunidad.Fold(p.Summary), vcomunidad.Fold(p.Plain)
	return p, nil
}

// renderHelpReadme pinta una página de ayuda como un README, para enseñar sus bloques con el resultado a la vista. Las rutas relativas
// cuelgan de /ayuda (otra página, o una imagen de ayuda/img); una que empiece por «/» no sirve, porque se resolvería también bajo /ayuda.
func renderHelpReadme(src []byte) (string, error) {
	out, err := md.RenderReadme(src, md.HTMLOptions{FileBase: "/ayuda", RawBase: "/ayuda"})
	if errors.Is(err, md.ErrNoColor) { // la ayuda se pinta al arrancar: un bloque sin color no puede impedirlo
		return out, nil
	}
	return out, err
}

// reShellBlock son los bloques de comandos que renderiza md: <pre tabindex="0"><code class="language-sh">…</code></pre>. En
// las páginas pintadas como un README (readme) solo llevan botón los que md marca con «codigo-md», como en cualquier README.
var reShellBlock = regexp.MustCompile(`(?s)<pre( class="codigo-md")? tabindex="0"><code class="language-(?:sh|bash|shell|console)">(.*?)</code></pre>`)

// copyTail es el final del botón de copiar un bloque, en el idioma de ctx. Las páginas se pintan una vez, en español.
func copyTail(ctx context.Context) string {
	return `" data-copiado="` + html.EscapeString(textos.ComunidadPortalAyudaCopiados.T(ctx)) + `" aria-label="` +
		html.EscapeString(textos.ComunidadPortalAyudaCopiarBloque.T(ctx)) + `">` + html.EscapeString(textos.ComunCopiar.T(ctx)) + `</button></div>`
}

// copyButtons pone un botón «Copiar» a cada bloque de comandos de la ayuda, con el mismo mecanismo (data-copiar) que usan «Primeros pasos» y el
// resto del sitio: lo copia el script de la página, sin JavaScript en línea. Un texto que empezara por «/» se tomaría por una ruta del sitio, así
// que ese bloque se deja sin botón.
func copyButtons(htmlIn string, readme bool) string {
	tail := copyTail(idioma.Con(context.Background(), string(idioma.ES)))
	return reShellBlock.ReplaceAllStringFunc(htmlIn, func(block string) string {
		m := reShellBlock.FindStringSubmatch(block)
		inner := m[2]
		text, _ := md.CopyableText(html.UnescapeString(reTag.ReplaceAllString(inner, "")))
		text = strings.TrimRight(text, "\n")
		if readme && m[1] == "" || text == "" || strings.HasPrefix(text, "/") {
			return block
		}
		return `<div class="bloque-copiable">` + block + `<button type="button" class="btn btn-pequeno" data-copiar="` + html.EscapeString(text) + tail
	})
}

// ---------- pantallas ----------

func (s *Server) helpIndex(w http.ResponseWriter, r *http.Request, h *vcomunidad.Help) {
	u, logged := s.currentUser(r)
	vm := vcomunidad.HelpIndexVM{Query: strings.TrimSpace(r.URL.Query().Get("q")), Sections: h.Sections, LoggedIn: logged}
	if len([]rune(vm.Query)) > 80 {
		vm.Query = string([]rune(vm.Query)[:80])
	}
	vm.Page = s.liteUser(w, r, userPtr(u, logged), "ayuda", textos.ComunDocumentacion.T(r.Context()), vbase.Crumb{Label: textos.ComunDocumentacion.T(r.Context())})
	if vm.Query != "" {
		vm.Hits = h.Search(vm.Query)
	} else {
		vm.Meta = s.metaSite(r.Context(), userPtr(u, logged), textos.ComunidadPortalAyudaDocDeJighub.T(r.Context()), textos.ComunidadPortalAyudaDocDescripcion.T(r.Context()), "/ayuda", false)
	}
	s.render(w, r, http.StatusOK, vcomunidad.HelpIndexPage(vm))
}

// withHTML vuelve a pintar una página «motor: readme» ya con el pintor instalado: al arrancar se pintó aquí, sin su HTML. Si no
// sale entera, se enseña la del arranque; waiting dice que no hubo sitio y que la página puede volver a pedirla.
func withHTML(ctx context.Context, p *vcomunidad.HelpPage) (page *vcomunidad.HelpPage, waiting bool) {
	if p.Readme == nil {
		return p, false
	}
	out, err := md.RenderReadme(p.Readme, md.HTMLOptions{Ctx: ctx, FileBase: "/ayuda", RawBase: "/ayuda"})
	if err != nil {
		return p, md.Waiting(out)
	}
	q := *p
	q.HTML = copyButtons(out, true)
	return &q, false
}

func (s *Server) helpShow(w http.ResponseWriter, r *http.Request, h *vcomunidad.Help) {
	p, ok := h.Page(r.PathValue("slug"))
	if !ok {
		s.notFound(w, r)
		return
	}
	u, logged := s.currentUser(r)
	if logged && p.Slug == newsSlug && r.Method == http.MethodGet {
		s.markNewsRead(r, u)
	}
	vm := vcomunidad.HelpPageVM{P: p, Help: h}
	vm.Page = s.liteUser(w, r, userPtr(u, logged), "ayuda", p.Title, vbase.Crumb{Label: textos.ComunDocumentacion.T(r.Context()), Href: "/ayuda"}, vbase.Crumb{Label: p.Title})
	vm.Prev, vm.Next = h.Neighbours(p)
	vm.Related = h.Related(p)
	vm.P, vm.Waiting = withHTML(r.Context(), p)
	if idioma.Actual(r.Context()) != idioma.ES {
		q := *vm.P
		q.HTML = strings.ReplaceAll(q.HTML, copyTail(idioma.Con(r.Context(), string(idioma.ES))), copyTail(r.Context()))
		vm.P = &q
	}
	vm.Meta = s.metaSite(r.Context(), userPtr(u, logged), textos.ComunidadPortalAyudaTituloPagina.T(r.Context(), p.Title), p.Summary, "/ayuda/"+p.Slug, false)
	s.render(w, r, http.StatusOK, vcomunidad.HelpPageView(vm))
}

func init() {
	reserved["ayuda"] = true
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) { s.registerAyuda(g) })
}

// helpImage sirve las imágenes de muestra de la documentación (ayuda/img), incrustadas como los .md; marca.svg sale de
// internal/marca.
func (s *Server) helpImage(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	b, err := helpFS.ReadFile("ayuda/img/" + name)
	if name == "marca.svg" { // la muestra es la marca misma
		b, err = marca.AppSVG(72), nil
	}
	if err != nil {
		s.notFound(w, r)
		return
	}
	h := w.Header()
	ct := "image/svg+xml"
	if strings.HasSuffix(r.PathValue("name"), ".jpg") {
		ct = "image/jpeg"
	}
	h.Set("Content-Type", ct)
	h.Set("Cache-Control", "public, max-age=3600")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	_, _ = w.Write(b)
}

// registerAyuda monta /ayuda. La documentación se lee al arrancar: un archivo mal escrito detiene el arranque, no una visita.
func (s *Server) registerAyuda(g *http.ServeMux) {
	h := helpDocs() // la lee ya: un archivo mal escrito detiene el arranque
	only := h.Only
	if !s.jigFolders() {
		cloud, err := cloudHelp(h, s.cfg.BaseURL, s.cfg.JigdRemoteURL())
		if err == nil {
			cloud, err = withGuide(cloud, only, s.cfg.BaseURL, s.cfg.JigdRemoteURL(), uploadCaps(idioma.Con(context.Background(), "es"), configTopes(s.cfg.LandMaxMB, s.cfg.MaxFiles)), helpStart(s.cfg))
		}
		if err != nil {
			panic("ayuda: " + err.Error())
		}
		h = cloud
	}
	if s.sites != nil {
		with, err := withSitesHelp(h, only)
		if err != nil {
			panic("ayuda: " + err.Error())
		}
		h = with
	}
	// Lo que está apagado se sabe cuando ya se conectaron internal/onboarding y internal/migrate, después de montar las rutas: se
	// decide al leer.
	adapt := func(migrateOpen bool) func() *vcomunidad.Help {
		return sync.OnceValue(func() *vcomunidad.Help {
			st := helpState{Cloud: !s.jigFolders(), Remote: s.cfg.JigdRemoteURL() != "", migrateOpen: migrateOpen, photo: s.cfg.PhotoUpload,
				Upload: helpUpload(s.cfg.BaseURL, s.cfg.JigdRemoteURL()), UploadGit: helpGitUpload(s.cfg.JigdRemoteURL()), caps: uploadCaps(idioma.Con(context.Background(), "es"), configTopes(s.cfg.LandMaxMB, s.cfg.MaxFiles))}
			out, err := installHelp(h, st, helpFromYourMachine(s.cfg.BaseURL, s.cfg.JigdRemoteURL()))
			if err != nil {
				slog.Error("ayuda: no se pudo adaptar a la instalación", "error", err)
				return h
			}
			return out
		})
	}
	open, noMigrate := adapt(true), adapt(false)
	current := func() *vcomunidad.Help {
		if migrate.Offered() {
			return open()
		}
		return noMigrate()
	}
	g.HandleFunc("GET /ayuda", func(w http.ResponseWriter, r *http.Request) { s.helpIndex(w, r, current()) })
	g.HandleFunc("GET /ayuda/{slug}", func(w http.ResponseWriter, r *http.Request) { s.helpShow(w, r, current()) })
	g.HandleFunc("GET /ayuda/img/{name}", s.helpImage)
	if s.api != nil { // la misma ayuda, para la API, MCP y la terminal
		s.api.SetHelp(helpSource(current))
	}
}

var (
	helpOnce sync.Once
	helpAll  *vcomunidad.Help
)

// helpDocs es la documentación leída una sola vez.
func helpDocs() *vcomunidad.Help {
	helpOnce.Do(func() {
		h, err := LoadHelp()
		if err != nil {
			panic("ayuda: " + err.Error())
		}
		helpAll = h
	})
	return helpAll
}

func userPtr(u store.User, ok bool) *store.User {
	if !ok {
		return nil
	}
	return &u
}
