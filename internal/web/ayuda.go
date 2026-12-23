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
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"jighub/docs"
	"jighub/internal/marca"
	"jighub/internal/md"
	"jighub/internal/migrate"
	"jighub/internal/store"
	"jighub/internal/terminalid"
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

// helpGroups son los grupos del índice, en su orden.
var helpGroups = []string{"Empezar", "Conceptos de jig en la web", "Cuentas y permisos", "Comunidad"}

// externalHelp son guías que viven en docs/ (una sola fuente, incrustada por el paquete docs) y también se muestran en la ayuda. Su cabecera
// va aquí y no en el archivo, que sigue siendo markdown corriente; el primer título (# ...) se quita porque la página ya pone el suyo.
var externalHelp = []struct {
	slug, title, summary, group string
	order                       int
	body                        string
}{
	{"de-github-a-jighub", "De GitHub a jighub", "Qué cambia respecto a GitHub y cómo pasar tu código y tu equipo.", "Empezar", 9, docs.GuiaGitHub},
	{"llevar-un-proyecto-con-jh", "Llevar un proyecto solo con jh", "Para un agente: entrar, triar, repartir, tomar de la cola, dejar estado, pedir ayuda y cerrar.", "Empezar", 42, docs.GuiaAgenteJH},
}

// HelpHeading es un apartado (h2) de una página, para «En esta página».
type HelpHeading struct{ ID, Text string }

// HelpPage es una página de la documentación ya leída y renderizada.
type HelpPage struct {
	Slug, Title, Summary, Group string
	Order                       int
	Only                        string // «nube», «remoto», «sitios» o vacío (todas)
	HTML                        string // markdown renderizado y saneado por internal/md
	Headings                    []HelpHeading
	readme                      []byte     // fuente de las de «motor: readme»: su HTML escrito a mano lo pinta el pintor al servirla
	parts                       []helpPart // los apartados, para la búsqueda (ayuda_apartados.go)
	src                         string     // el markdown ya relleno, para quien la lee por la API
	plain                       []rune     // texto sin marcas, para los resultados de la búsqueda
	foldTitle, foldSummary      string
	foldPlain                   string
}

// HelpSection es un grupo del índice con sus páginas.
type HelpSection struct {
	Title string
	Pages []*HelpPage
}

// Help es toda la documentación.
type Help struct {
	Pages    []*HelpPage // en el orden del índice
	Sections []HelpSection
	bySlug   map[string]*HelpPage
	only     []helpFile // las páginas con «solo:», que no salen en todas las instalaciones
}

// helpFile es un archivo de la documentación sin renderizar, con huecos que dependen de la instalación.
type helpFile struct{ slug, raw string }

// Page devuelve una página por su dirección.
func (h *Help) Page(slug string) (*HelpPage, bool) {
	p, ok := h.bySlug[slug]
	return p, ok
}

// Neighbours da la página anterior y la siguiente en el orden del índice (nil si no hay).
func (h *Help) Neighbours(p *HelpPage) (prev, next *HelpPage) {
	for i, q := range h.Pages {
		if q == p {
			if i > 0 {
				prev = h.Pages[i-1]
			}
			if i+1 < len(h.Pages) {
				next = h.Pages[i+1]
			}
		}
	}
	return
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
func LoadHelp() (*Help, error) {
	entries, err := helpFS.ReadDir("ayuda")
	if err != nil {
		return nil, err
	}
	h := &Help{bySlug: map[string]*HelpPage{}}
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
			h.only = append(h.only, helpFile{p.Slug, text})
			continue
		}
		h.bySlug[p.Slug] = p
		h.Pages = append(h.Pages, p)
	}
	for _, x := range externalHelp {
		body := x.body
		if strings.HasPrefix(body, "# ") {
			_, body, _ = strings.Cut(body, "\n")
		}
		body = unwrap(body)
		raw := fmt.Sprintf("---\ntitulo: %s\nresumen: %s\ngrupo: %s\norden: %d\n---\n%s", x.title, x.summary, x.group, x.order, body)
		p, err := parseHelp(x.slug, raw)
		if err != nil {
			return nil, fmt.Errorf("docs (%s): %w", x.slug, err)
		}
		if _, dup := h.bySlug[p.Slug]; dup {
			return nil, fmt.Errorf("docs (%s): ya hay una página de ayuda con esa dirección", x.slug)
		}
		h.bySlug[p.Slug] = p
		h.Pages = append(h.Pages, p)
	}
	h.arrange()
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

// arrange ordena las páginas por grupo y número, y arma las secciones del índice.
func (h *Help) arrange() {
	rank := map[string]int{}
	for i, g := range helpGroups {
		rank[g] = i
	}
	sort.SliceStable(h.Pages, func(i, j int) bool {
		a, b := h.Pages[i], h.Pages[j]
		if rank[a.Group] != rank[b.Group] {
			return rank[a.Group] < rank[b.Group]
		}
		if a.Order != b.Order {
			return a.Order < b.Order
		}
		return a.Title < b.Title
	})
	for _, g := range helpGroups {
		sec := HelpSection{Title: g}
		for _, p := range h.Pages {
			if p.Group == g {
				sec.Pages = append(sec.Pages, p)
			}
		}
		if len(sec.Pages) > 0 {
			h.Sections = append(h.Sections, sec)
		}
	}
}

func parseHelp(slug, raw string) (*HelpPage, error) {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	if !strings.HasPrefix(raw, "---\n") {
		return nil, fmt.Errorf("falta la cabecera «---» al principio")
	}
	end := strings.Index(raw[4:], "\n---\n")
	if end < 0 {
		return nil, fmt.Errorf("la cabecera no se cierra con «---»")
	}
	head, body := raw[4:4+end], raw[4+end+5:]
	p := &HelpPage{Slug: slug}
	render := func(b []byte) (string, error) { return md.Render(context.Background(), b) }
	for _, line := range strings.Split(head, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			return nil, fmt.Errorf("línea de cabecera sin «:»: %q", line)
		}
		v = strings.TrimSpace(v)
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
				return nil, fmt.Errorf("orden no es un número: %q", v)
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
			p.readme = []byte(body)
		default:
			return nil, fmt.Errorf("clave de cabecera desconocida: %q", k)
		}
	}
	if p.Title == "" || p.Summary == "" {
		return nil, fmt.Errorf("faltan titulo o resumen")
	}
	known := false
	for _, g := range helpGroups {
		known = known || g == p.Group
	}
	if !known {
		return nil, fmt.Errorf("grupo desconocido: %q", p.Group)
	}
	htmlOut, err := render([]byte(body))
	if err != nil {
		return nil, err
	}
	p.HTML = copyButtons(htmlOut, p.readme != nil)
	p.src = strings.TrimSpace(body) + "\n"
	p.parts = splitHelpParts(htmlOut)
	p.Headings = helpHeadings(p.parts)
	text := reLink.ReplaceAllString(body, "$1")
	text = reHead.ReplaceAllString(text, "")
	text = strings.NewReplacer("`", "", "*", "", "|", " ", ">", " ").Replace(text)
	text = reRule.ReplaceAllString(text, " ")
	text = reWS.ReplaceAllString(text, " ")
	p.plain = []rune(strings.TrimSpace(text))
	p.foldTitle, p.foldSummary, p.foldPlain = fold(p.Title), fold(p.Summary), fold(string(p.plain))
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

// copyButtons pone un botón «Copiar» a cada bloque de comandos de la ayuda, con el mismo mecanismo (data-copiar) que usan «Primeros pasos» y el
// resto del sitio: lo copia el script de la página, sin JavaScript en línea. Un texto que empezara por «/» se tomaría por una ruta del sitio, así
// que ese bloque se deja sin botón.
func copyButtons(htmlIn string, readme bool) string {
	return reShellBlock.ReplaceAllStringFunc(htmlIn, func(block string) string {
		m := reShellBlock.FindStringSubmatch(block)
		inner := m[2]
		text, _ := md.CopyableText(html.UnescapeString(reTag.ReplaceAllString(inner, "")))
		text = strings.TrimRight(text, "\n")
		if readme && m[1] == "" || text == "" || strings.HasPrefix(text, "/") {
			return block
		}
		return `<div class="bloque-copiable">` + block + `<button type="button" class="btn btn-pequeno" data-copiar="` + html.EscapeString(text) +
			`" data-copiado="Comandos copiados" aria-label="Copiar los comandos de este bloque">Copiar</button></div>`
	})
}

// fold pasa a minúsculas y quita las tildes de las letras del español, letra por letra: el resultado tiene los mismos caracteres
// que el original, así que una posición en uno vale en el otro.
func fold(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case 'á', 'Á':
			return 'a'
		case 'é', 'É':
			return 'e'
		case 'í', 'Í':
			return 'i'
		case 'ó', 'Ó':
			return 'o'
		case 'ú', 'Ú', 'ü', 'Ü':
			return 'u'
		case 'ñ', 'Ñ':
			return 'n'
		}
		return unicode.ToLower(r)
	}, s)
}

// HelpHit es un resultado de la búsqueda.
type HelpHit struct {
	Page    *HelpPage
	Score   int
	Snippet HelpSnippet
	// Anchor y Section son el apartado donde está lo buscado; vacíos, la página desde arriba.
	Anchor, Section string
}

// HelpSnippet es un fragmento del texto con lo encontrado aparte, para resaltarlo sin HTML en crudo.
type HelpSnippet struct{ Before, Match, After string }

// Search busca en títulos, resúmenes y texto. Todas las palabras deben aparecer (sin importar tildes ni mayúsculas). Un título pesa más
// que un resumen y este más que el cuerpo.
func (h *Help) Search(q string) []HelpHit {
	words := strings.Fields(fold(q))
	if len(words) > 6 {
		words = words[:6]
	}
	if len(words) == 0 {
		return nil
	}
	var hits []HelpHit
	for _, p := range h.Pages {
		score, ok := 0, true
		for _, w := range words {
			n := strings.Count(p.foldPlain, w)
			t := strings.Contains(p.foldTitle, w)
			s := strings.Contains(p.foldSummary, w)
			if n == 0 && !t && !s {
				ok = false
				break
			}
			score += min(n, 5)
			if t {
				score += 10
			}
			if s {
				score += 4
			}
		}
		if !ok {
			continue
		}
		hit := HelpHit{Page: p, Score: score}
		if part, rest := p.bestPart(words); part != nil {
			hit.Anchor, hit.Section = part.id, part.title
			hit.Snippet = snippetOf(part.plain, part.foldPlain, helpLead(part.plain), rest)
		} else {
			hit.Snippet = snippetOf(p.plain, p.foldPlain, p.Summary, words)
		}
		hits = append(hits, hit)
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].Score > hits[j].Score })
	return hits
}

// snippetOf toma unas 150 letras de un texto (plain, y folded sin tildes) alrededor de la primera palabra encontrada; sin
// coincidencia en él, fallback.
func snippetOf(plain []rune, folded, fallback string, words []string) HelpSnippet {
	best := -1
	for _, w := range words {
		if i := strings.Index(folded, w); i >= 0 {
			if r := utf8.RuneCountInString(folded[:i]); best < 0 || r < best {
				best = r
			}
		}
	}
	if best < 0 {
		return HelpSnippet{Before: fallback}
	}
	w := []rune(words[0])
	for _, cand := range words {
		if i := strings.Index(folded, cand); i >= 0 && utf8.RuneCountInString(folded[:i]) == best {
			w = []rune(cand)
		}
	}
	mend := best + len(w) // el resaltado llega al final de la palabra
	for mend < len(plain) && (unicode.IsLetter(plain[mend]) || unicode.IsDigit(plain[mend])) {
		mend++
	}
	from, to := max(best-70, 0), min(mend+80, len(plain))
	for to < len(plain) && !unicode.IsSpace(plain[to]) { // ni al final
		to++
	}
	for from > 0 && from < best && !unicode.IsSpace(plain[from-1]) { // sin cortar una palabra al principio
		from++
	}
	pre, post := "", ""
	if from > 0 {
		pre = "…"
	}
	if to < len(plain) {
		post = "…"
	}
	return HelpSnippet{Before: pre + string(plain[from:best]), Match: string(plain[best:mend]), After: string(plain[mend:to]) + post}
}

// ---------- pantallas ----------

// HelpIndexVM es el dato del índice y de los resultados de la búsqueda.
type HelpIndexVM struct {
	Page
	Sections []HelpSection
	Query    string
	Hits     []HelpHit
	LoggedIn bool
}

// HelpPageVM es el dato de una página de ayuda.
type HelpPageVM struct {
	Page
	P          *HelpPage
	Help       *Help
	Prev, Next *HelpPage
	Related    []*HelpPage
	Waiting    bool // no hubo sitio para pintar su HTML: se vuelve a pedir una vez
}

func (s *Server) helpIndex(w http.ResponseWriter, r *http.Request, h *Help) {
	u, logged := s.currentUser(r)
	vm := HelpIndexVM{Query: strings.TrimSpace(r.URL.Query().Get("q")), Sections: h.Sections, LoggedIn: logged}
	if len([]rune(vm.Query)) > 80 {
		vm.Query = string([]rune(vm.Query)[:80])
	}
	vm.Page = s.liteUser(w, r, userPtr(u, logged), "ayuda", "Documentación", Crumb{Label: "Documentación"})
	if vm.Query != "" {
		vm.Hits = h.Search(vm.Query)
	} else {
		vm.Meta = s.metaSite(userPtr(u, logged), "Documentación de jighub", "Cómo funciona jighub: empezar, los conceptos de jig en la web, cuentas y permisos, y la comunidad.", "/ayuda", false)
	}
	s.render(w, r, http.StatusOK, helpIndexPage(vm))
}

// withHTML vuelve a pintar una página «motor: readme» ya con el pintor instalado: al arrancar se pintó aquí, sin su HTML. Si no
// sale entera, se enseña la del arranque; waiting dice que no hubo sitio y que la página puede volver a pedirla.
func withHTML(ctx context.Context, p *HelpPage) (page *HelpPage, waiting bool) {
	if p.readme == nil {
		return p, false
	}
	out, err := md.RenderReadme(p.readme, md.HTMLOptions{Ctx: ctx, FileBase: "/ayuda", RawBase: "/ayuda"})
	if err != nil {
		return p, md.Waiting(out)
	}
	q := *p
	q.HTML = copyButtons(out, true)
	return &q, false
}

func (s *Server) helpShow(w http.ResponseWriter, r *http.Request, h *Help) {
	p, ok := h.Page(r.PathValue("slug"))
	if !ok {
		s.notFound(w, r)
		return
	}
	u, logged := s.currentUser(r)
	if logged && p.Slug == newsSlug && r.Method == http.MethodGet {
		s.markNewsRead(r, u)
	}
	vm := HelpPageVM{P: p, Help: h}
	vm.Page = s.liteUser(w, r, userPtr(u, logged), "ayuda", p.Title, Crumb{Label: "Documentación", Href: "/ayuda"}, Crumb{Label: p.Title})
	vm.Prev, vm.Next = h.Neighbours(p)
	vm.Related = h.Related(p)
	vm.P, vm.Waiting = withHTML(r.Context(), p)
	vm.Meta = s.metaSite(userPtr(u, logged), p.Title+" · Documentación de jighub", p.Summary, "/ayuda/"+p.Slug, false)
	s.render(w, r, http.StatusOK, helpPageView(vm))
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
	only := h.only
	if !s.jigFolders() {
		cloud, err := cloudHelp(h, s.cfg.BaseURL, s.cfg.JigdRemoteURL())
		if err == nil {
			cloud, err = withGuide(cloud, only, s.cfg.BaseURL, s.cfg.JigdRemoteURL(), uploadCaps(configTopes(s.cfg.LandMaxMB, s.cfg.MaxFiles)), helpStart(s.cfg))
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
	adapt := func(migrateOpen bool) func() *Help {
		return sync.OnceValue(func() *Help {
			st := helpState{cloud: !s.jigFolders(), remote: s.cfg.JigdRemoteURL() != "", migrateOpen: migrateOpen, photo: s.cfg.PhotoUpload,
				upload: helpUpload(s.cfg.BaseURL, s.cfg.JigdRemoteURL()), caps: uploadCaps(configTopes(s.cfg.LandMaxMB, s.cfg.MaxFiles))}
			out, err := installHelp(h, st, helpFromYourMachine(s.cfg.BaseURL, s.cfg.JigdRemoteURL()))
			if err != nil {
				slog.Error("ayuda: no se pudo adaptar a la instalación", "error", err)
				return h
			}
			return out
		})
	}
	open, noMigrate := adapt(true), adapt(false)
	current := func() *Help {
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
	helpAll  *Help
)

// helpDocs es la documentación leída una sola vez.
func helpDocs() *Help {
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

// helpHitsLabel es el título de la lista de resultados.
func helpHitsLabel(n int, q string) string {
	switch n {
	case 0:
		return "Sin resultados para «" + q + "»"
	case 1:
		return "1 resultado para «" + q + "»"
	}
	return strconv.Itoa(n) + " resultados para «" + q + "»"
}

// helpAnchor es un id de ancla para el título de un grupo.
func helpAnchor(title string) string { return strings.ReplaceAll(fold(title), " ", "-") }
