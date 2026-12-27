package issues

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"runtime/debug"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
	"gopkg.in/yaml.v3"

	"jighub/internal/ajeno"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/yamlguard"
)

// Plantillas de issue. Viven en el proyecto, versionadas con el código (docs/diseno/COMUNIDAD.md): cada archivo
// `.jighub/ISSUE_TEMPLATE/<nombre>.md` es una plantilla. Empiezan con un encabezado simple entre `---`:
//
//	---
//	name: Algo no funciona
//	about: Cuenta qué hiciste, qué esperabas y qué pasó
//	title: "[fallo] "
//	kind: issue            # issue | pregunta | idea
//	type: Error            # tipo de issue de la organización
//	labels: bug, apto para agentes
//	---
//	## Qué pasó
//
// Un archivo `<nombre>.yml` es una plantilla con formulario (forms.go). Un proyecto sin plantillas válidas ofrece tres de
// fábrica (fallo, idea, pregunta), escritas en ese mismo formato (plantillas/*.yml). `config.yml` decide si se admiten
// issues en blanco y qué enlaces de contacto se muestran al final del selector. Un archivo que no se entiende no rompe
// la página: se ignora y se avisa a quien mantiene el proyecto.

// Template es una plantilla de issue.
type Template struct {
	Slug   string // nombre del archivo sin extensión; vacío en la plantilla en blanco
	Name   string
	About  string
	Title  string // prefijo del título
	Kind   string
	Type   string // tipo de issue (tipos.go); si la organización no lo tiene, no se pone
	Labels []string
	Body   string // plantilla de markdown: el texto inicial de la descripción
	Source string // ruta en el proyecto, vacío si es de fábrica

	Form      bool    // plantilla con formulario: no hay Body, la descripción se compone de las respuestas
	Fields    []Field // los campos del formulario, en orden
	Assignees []string
}

const templateDir = ".jighub/ISSUE_TEMPLATE"

//go:embed plantillas/*.yml plantillas_en/*.yml
var defaultFiles embed.FS

// DefaultTemplates son las que ofrece un proyecto que no escribió las suyas.
func DefaultTemplates() []Template { return builtIn("plantillas") }

// CatalogIn pone las plantillas de fábrica de cat en el idioma de ctx; las del proyecto no se tocan. cat puede ser el de la
// caché: se copia antes de cambiarlo.
func CatalogIn(ctx context.Context, cat Catalog) Catalog {
	if idioma.Actual(ctx) == idioma.ES {
		return cat
	}
	english := map[string]Template{}
	for _, t := range builtIn("plantillas_en") {
		english[t.Slug] = t
	}
	cat.Templates = slices.Clone(cat.Templates)
	for i, t := range cat.Templates {
		if en, ok := english[t.Slug]; ok && t.Source == "" {
			cat.Templates[i] = en
		}
	}
	return cat
}

func builtIn(dir string) []Template {
	entries, err := defaultFiles.ReadDir(dir)
	if err != nil {
		panic(err)
	}
	var out []Template
	for _, e := range entries {
		b, err := defaultFiles.ReadFile(dir + "/" + e.Name())
		if err != nil {
			panic(err)
		}
		t, probs := ParseForm(strings.TrimSuffix(e.Name(), ".yml"), b)
		if len(probs) > 0 {
			panic("plantilla de fábrica " + e.Name() + ": " + strings.Join(probs, "; "))
		}
		out = append(out, t)
	}
	return out
}

// Blank es la plantilla vacía: siempre se puede abrir un issue sin plantilla.
func Blank() Template { return BlankIn(textos.IssuesEEspanol()) }

// BlankIn es Blank con el nombre en el idioma de ctx.
func BlankIn(ctx context.Context) Template {
	return Template{Name: textos.IssuesEEnBlanco.T(ctx), About: textos.IssuesESinPlantilla.T(ctx), Kind: "issue"}
}

// ContactLink es un enlace de `config.yml` que el selector muestra después de las plantillas.
type ContactLink struct {
	Name  string
	URL   string
	About string
}

// Warning es un archivo de `.jighub/ISSUE_TEMPLATE/` que no se pudo usar, con lo que está mal.
type Warning struct {
	Source   string
	Problems []string
	phrases  []textos.IssuesEFrase // Problems antes de decirlos en un idioma
}

// ProblemsIn son Problems en el idioma de ctx.
func (w Warning) ProblemsIn(ctx context.Context) []string {
	if w.phrases == nil {
		return w.Problems
	}
	out := make([]string, len(w.phrases))
	for i, p := range w.phrases {
		out[i] = p(ctx)
	}
	return out
}

func warning(source string, problems ...textos.IssuesEFrase) Warning {
	return Warning{Source: source, Problems: textos.IssuesEEnEspanol(problems), phrases: problems}
}

// Catalog es lo que el proyecto ofrece al abrir un issue.
type Catalog struct {
	Templates    []Template
	BlankEnabled bool // false: no se ofrece «Issue en blanco» ni se acepta abrir uno sin plantilla
	Links        []ContactLink
	Warnings     []Warning
	Unread       []string // plantillas que están y esta vez no se pudieron leer: que falten no es que no existan
	// Own: el proyecto trae archivos en `.jighub/ISSUE_TEMPLATE/`; con uno solo ya no hereda nada.
	Own bool
	// From es «org/perfil» cuando lo que se ofrece es del proyecto `perfil` de la organización.
	From string
}

// Inherited es el catálogo de un proyecto que no trae el suyo: el del proyecto `perfil` (from) de su organización, si ese sí
// lo trae. Quien llama comprueba antes que se pueda leer `perfil`. Los avisos de sus archivos son de quien lo mantiene.
func Inherited(own, profile Catalog, from string) Catalog {
	if own.Own || !profile.Own {
		return own
	}
	profile.From, profile.Own, profile.Warnings = from, false, nil
	return profile
}

// DefaultCatalog es el de un proyecto sin `.jighub/ISSUE_TEMPLATE/`.
func DefaultCatalog() Catalog { return Catalog{Templates: DefaultTemplates(), BlankEnabled: true} }

// El catálogo lo dispara cualquiera (el selector, abrir un issue en la web, por la API o por /mcp) y la carpeta la llena quien
// escribe en el proyecto: lo que se lee tiene tope, se carga una sola vez a la vez por proyecto y vale catalogTTL para todos.
const (
	maxTemplateFiles = 50
	maxTemplateBytes = 1 << 20
	maxTemplateFile  = 64 << 10
	maxYAMLKeys      = 1000 // claves de un diccionario de una plantilla o de config.yml

	catalogTTL   = 20 * time.Second
	catalogBytes = 16 << 20 // lo que pesan, como mucho, los archivos de los catálogos guardados
)

// Los topes de una carpeta de plantillas valen también para las de discusión (community.DiscussionTemplates).
const (
	MaxTemplateFiles = maxTemplateFiles
	MaxTemplateBytes = maxTemplateBytes
	MaxTemplateFile  = maxTemplateFile
)

var catalogs struct {
	load  singleflight.Group
	mu    sync.Mutex
	kept  map[string]keptCatalog
	bytes int
}

type keptCatalog struct {
	cat   Catalog
	bytes int
	at    time.Time
}

// LoadCatalog da las plantillas y la configuración del proyecto en la punta del tronco; sin ninguna plantilla válida, las de
// fábrica. Un directorio ausente no es un error. Lo devuelto se comparte: no se modifica.
func LoadCatalog(ctx context.Context, jd *jigd.Client, p store.Project) (Catalog, error) {
	jigdProject := p.JigdProject
	// Por la fila y no solo por el nombre: quien crea un proyecto con el nombre de uno recién borrado vería sus plantillas.
	key := jd.Key() + "\x00" + jigd.ProjectKey(p.ID, p.JigdProject, p.JigdCreatedMs)
	catalogs.mu.Lock()
	k, found := catalogs.kept[key]
	catalogs.mu.Unlock()
	if found && time.Since(k.at) < catalogTTL {
		return k.cat, nil
	}
	shared := catalogs.load.DoChan(key, func() (_ any, failed error) {
		// Esta goroutine es de singleflight: un pánico al analizar una plantilla ajena no lo para el recoverer de la petición y
		// tumbaría el proceso.
		defer func() {
			if v := recover(); v != nil {
				slog.Error("pánico al leer las plantillas de issue", "proyecto", jigdProject, "panico", v, "traza", string(debug.Stack()))
				failed = fmt.Errorf("plantillas de issue: pánico al analizarlas: %v", v)
			}
		}()
		// La lectura la comparten varias peticiones: que se vaya una no la corta para las demás.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		cat, read, err := readCatalog(ctx, jd, jigdProject)
		if err != nil {
			return nil, err
		}
		keepCatalog(key, keptCatalog{cat: cat, bytes: read, at: time.Now()})
		return cat, nil
	})
	select {
	case r := <-shared:
		if r.Err != nil {
			return Catalog{}, r.Err
		}
		return r.Val.(Catalog), nil
	case <-ctx.Done():
		return Catalog{}, ctx.Err()
	}
}

func keepCatalog(key string, k keptCatalog) {
	catalogs.mu.Lock()
	defer catalogs.mu.Unlock()
	if catalogs.kept == nil {
		catalogs.kept = map[string]keptCatalog{}
	}
	catalogs.bytes += k.bytes - catalogs.kept[key].bytes
	catalogs.kept[key] = k
	for other, o := range catalogs.kept {
		if other != key && (catalogs.bytes > catalogBytes || time.Since(o.at) >= catalogTTL) {
			catalogs.bytes -= o.bytes
			delete(catalogs.kept, other)
		}
	}
}

// readCatalog lee como mucho maxTemplateFiles archivos (config.yml primero, el resto por nombre) y maxTemplateBytes, analizando
// y soltando uno a uno. Devuelve también cuánto leyó.
func readCatalog(ctx context.Context, jd *jigd.Client, jigdProject string) (Catalog, int, error) {
	tree, err := jd.Tree(ctx, jigdProject, 0, templateDir)
	if err != nil {
		if jigd.IsNotFound(err) {
			return DefaultCatalog(), 0, nil
		}
		return Catalog{}, 0, err
	}
	var paths []string
	for _, e := range tree.Entries {
		if e.Kind == "file" && isTemplateFile(e.Name) {
			paths = append(paths, e.Path)
		}
	}
	config := func(p string) bool { return isConfigFile(p[strings.LastIndex(p, "/")+1:]) }
	sort.Slice(paths, func(i, j int) bool {
		if a, b := config(paths[i]), config(paths[j]); a != b {
			return a
		}
		return paths[i] < paths[j]
	})
	build := newCatalogBuilder()
	build.cat.Own = len(paths) > 0
	total, left := 0, false
	for i, p := range paths {
		if i == maxTemplateFiles {
			left = true
			break
		}
		b, _, err := jd.ReadFile(ctx, jigdProject, 0, p, maxTemplateFile)
		if err != nil {
			// Sin saber qué dice config.yml no se ofrece nada como si no existiera.
			if config(p) || ctx.Err() != nil {
				return Catalog{}, 0, err
			}
			name := p[strings.LastIndex(p, "/")+1:]
			build.cat.Unread = append(build.cat.Unread, strings.TrimSuffix(name, fileExt(name)))
			continue
		}
		if total+len(b) > maxTemplateBytes {
			left = true
			break
		}
		total += len(b)
		build.add(p, b)
	}
	cat := build.catalog()
	if left {
		cat.Warnings = append(cat.Warnings, warning(templateDir, func(ctx context.Context) string {
			return textos.IssuesETopeArchivos.T(ctx, maxTemplateFiles, maxTemplateBytes>>10)
		}))
	}
	return cat, total, nil
}

func isTemplateFile(name string) bool {
	ext := fileExt(name)
	return ext == ".md" || ext == ".yml" || ext == ".yaml"
}

func isConfigFile(name string) bool {
	base := strings.ToLower(strings.TrimSuffix(name, fileExt(name)))
	return base == "config"
}

func fileExt(name string) string {
	if i := strings.LastIndex(name, "."); i >= 0 {
		return strings.ToLower(name[i:])
	}
	return ""
}

type catalogBuilder struct {
	cat  Catalog
	seen map[string]string // nombre de plantilla -> archivo que lo usa
}

func newCatalogBuilder() *catalogBuilder {
	return &catalogBuilder{cat: Catalog{BlankEnabled: true}, seen: map[string]string{}}
}

func (b *catalogBuilder) add(path string, src []byte) {
	defer ajeno.Red("plantillas", nil)
	b.addHere(path, src)
}

func (b *catalogBuilder) addHere(path string, src []byte) {
	name := path[strings.LastIndex(path, "/")+1:]
	if isConfigFile(name) {
		if ext := fileExt(name); ext == ".yml" || ext == ".yaml" {
			b.cat.applyConfig(path, src)
		}
		return
	}
	slug := strings.TrimSuffix(name, fileExt(name))
	var t Template
	if fileExt(name) == ".md" {
		t = ParseTemplate(slug, string(src))
	} else {
		var probs []textos.IssuesEFrase
		if t, probs = parseForm(slug, src); len(probs) > 0 {
			b.cat.Warnings = append(b.cat.Warnings, warning(path, probs...))
			return
		}
	}
	if other, dup := b.seen[slug]; dup {
		b.cat.Warnings = append(b.cat.Warnings, warning(path, func(ctx context.Context) string { return textos.IssuesENombreUsado.T(ctx, slug, other) }))
		return
	}
	b.seen[slug] = path
	t.Source = path
	b.cat.Templates = append(b.cat.Templates, t)
}

func (b *catalogBuilder) catalog() Catalog {
	cat := b.cat
	if len(cat.Templates) == 0 {
		cat.Templates = DefaultTemplates()
	}
	sort.SliceStable(cat.Templates, func(i, j int) bool { return cat.Templates[i].Slug < cat.Templates[j].Slug })
	return cat
}

type rawConfig struct {
	BlankIssuesEnabled *bool `yaml:"blank_issues_enabled"`
	ContactLinks       []struct {
		Name  string `yaml:"name"`
		URL   string `yaml:"url"`
		About string `yaml:"about"`
	} `yaml:"contact_links"`
}

// applyConfig lee `config.yml`. Si no vale, se ignora entero y queda un aviso.
func (c *Catalog) applyConfig(path string, src []byte) {
	var raw rawConfig
	dec := yaml.NewDecoder(bytes.NewReader(src))
	dec.KnownFields(true)
	_, err := yamlguard.Parse(src, maxYAMLKeys)
	if err == nil {
		err = dec.Decode(&raw)
	}
	if err != nil {
		if !errors.Is(err, io.EOF) {
			c.Warnings = append(c.Warnings, warning(path, yamlProblems(err)...))
		}
		return
	}
	var probs []textos.IssuesEFrase
	var links []ContactLink
	for i, l := range raw.ContactLinks {
		name, about, link := oneLine(l.Name), oneLine(l.About), strings.TrimSpace(l.URL)
		u, err := url.Parse(link)
		switch {
		case name == "" || link == "":
			probs = append(probs, func(ctx context.Context) string { return textos.IssuesEEnlaceFaltan.T(ctx, i+1) })
		case err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "":
			probs = append(probs, func(ctx context.Context) string { return textos.IssuesEEnlaceURL.T(ctx, name) })
		default:
			links = append(links, ContactLink{Name: name, URL: link, About: about})
		}
	}
	if len(probs) > 0 {
		c.Warnings = append(c.Warnings, warning(path, probs...))
	}
	c.Links = links
	if raw.BlankIssuesEnabled != nil {
		c.BlankEnabled = *raw.BlankIssuesEnabled
	}
}

// ParseTemplate lee un archivo de plantilla. Un archivo sin encabezado es solo el cuerpo.
func ParseTemplate(slug, src string) (out Template) {
	defer ajeno.Red("plantilla", func(error) { out = Template{Slug: slug, Name: slug, Kind: "issue"} })
	return parseTemplateHere(slug, src)
}

// headList lee una lista de la cabecera, separada por comas y con o sin corchetes: «bug, urgente» o «[bug, urgente]».
func headList(v string) (out []string) {
	if in, ok := strings.CutPrefix(v, "["); ok {
		v = strings.TrimSuffix(in, "]")
	}
	for _, x := range strings.Split(v, ",") {
		if x = strings.TrimSpace(strings.Trim(strings.TrimSpace(x), `"'`)); x != "" {
			out = append(out, x)
		}
	}
	return out
}

func parseTemplateHere(slug, src string) Template {
	t := Template{Slug: slug, Name: slug, Kind: "issue"}
	src = strings.ReplaceAll(src, "\r\n", "\n")
	if rest, ok := strings.CutPrefix(src, "---\n"); ok {
		if head, body, ok := strings.Cut(rest, "\n---"); ok {
			body = strings.TrimPrefix(body, "\n")
			for _, line := range strings.Split(head, "\n") {
				k, v, ok := strings.Cut(line, ":")
				if !ok {
					continue
				}
				v = strings.Trim(strings.TrimSpace(v), `"'`)
				switch strings.ToLower(strings.TrimSpace(k)) {
				case "name", "nombre":
					if v != "" {
						t.Name = v
					}
				case "about", "descripcion", "descripción":
					t.About = v
				case "title", "titulo", "título":
					t.Title = v
				case "type", "tipo":
					t.Type = v
				case "kind":
					if has(Kinds, strings.ToLower(v)) {
						t.Kind = strings.ToLower(v)
					}
				case "labels", "etiquetas":
					t.Labels = append(t.Labels, headList(v)...)
				case "assignees", "asignados", "responsables":
					t.Assignees = append(t.Assignees, headList(v)...)
				}
			}
			src = body
		}
	}
	t.Body = strings.TrimLeft(src, "\n")
	return t
}

// FindTemplate busca por su slug entre las que ofrece el proyecto.
func FindTemplate(list []Template, slug string) (Template, bool) {
	for _, t := range list {
		if t.Slug == slug {
			return t, true
		}
	}
	return Template{}, false
}
