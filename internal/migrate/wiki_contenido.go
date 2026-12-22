package migrate

// Las imágenes y los enlaces de las páginas de una wiki (docs/diseno/WIKI.md, «Al migrar»). Entran solo las imágenes que
// están dentro del repositorio de la wiki y que alguna página muestra, por el mismo camino que una subida
// (gallery.PreparePicture y los topes de la wiki): nada de fuera se descarga. Las rutas solo se comparan con la lista de
// archivos del clon, así que ninguna llega al disco.

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"
	"unicode"

	"jighub/internal/accounts"
	"jighub/internal/gallery"
	"jighub/internal/imaging"
	"jighub/internal/md"
	"jighub/internal/onboarding"
	"jighub/internal/quota"
	"jighub/internal/wiki"
)

const (
	wikiImagesMax   = 300       // imágenes que se traen de una wiki en una migración
	wikiImagesBytes = 100 << 20 // y lo que pueden pesar en el origen, todas juntas
)

const (
	wikiOtherWhy  = "No son páginas de Markdown ni imágenes"
	wikiSVGWhy    = "Los SVG no se admiten"
	wikiUnusedWhy = "Ninguna página recién traída las muestra"
)

type wikiTarget struct{ title, slug string }

type wikiContent struct {
	r     *runner
	pr    *progress
	src   *onboarding.Wiki
	who   wiki.Who
	bases []string              // comienzos de dirección del origen que apuntan dentro de la wiki
	files map[string]int        // ruta → índice en src.Files de lo que no es Markdown
	dirs  []string              // carpeta de cada página, en el orden de las páginas
	links map[string]wikiTarget // cómo se puede nombrar una página → cuál es
	done  map[int]string        // índice → dirección de la imagen en jighub; "" si no entró
	why   map[int]string        // índice → por qué no entró
	count int
	bytes int64
	added int
	full  string // por qué ya no entra ninguna más
}

// wikiBases son los comienzos de las direcciones con las que una página de GitHub, GitLab o Gitea nombra un archivo de su
// propia wiki.
func wikiBases(cloneURL string) []string {
	web := strings.TrimSuffix(cloneURL, ".git")
	roots := []string{web}
	var out []string
	if u, err := url.Parse(web); err == nil && u.Path != "" {
		roots = append(roots, u.Path)
		if u.Host == "github.com" {
			out = append(out, "https://raw.githubusercontent.com/wiki"+u.Path+"/")
		}
	}
	for _, root := range roots {
		out = append(out, root+"/wiki/raw/", root+"/wiki/", root+"/-/wikis/")
	}
	return out
}

func rasterImage(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		return true
	}
	return false
}

func imageExt(name string) bool {
	return rasterImage(name) || strings.EqualFold(path.Ext(name), ".svg")
}

// find es el archivo de la wiki al que apunta dest desde una página de la carpeta dir. Lo que sale de la wiki (otra web, un
// esquema, `..`) no es ninguno.
func (c *wikiContent) find(dest, dir string) (int, bool) {
	dest = strings.TrimSpace(dest)
	if i := strings.IndexAny(dest, "?#"); i >= 0 {
		dest = dest[:i]
	}
	for _, base := range c.bases {
		if rest, ok := strings.CutPrefix(dest, base); ok {
			dest = "/" + rest
			break
		}
	}
	if i := strings.IndexByte(dest, ':'); i >= 0 && !strings.Contains(dest[:i], "/") {
		return 0, false
	}
	if v, err := url.PathUnescape(dest); err == nil {
		dest = v
	}
	if dest == "" || strings.HasPrefix(dest, "//") || strings.Contains(dest, `\`) || strings.ContainsFunc(dest, unicode.IsControl) ||
		slices.Contains(strings.Split(dest, "/"), "..") {
		return 0, false
	}
	if dir != "" && !strings.HasPrefix(dest, "/") {
		if i, ok := c.files[path.Join(dir, dest)]; ok {
			return i, true
		}
	}
	i, ok := c.files[path.Clean(strings.TrimPrefix(dest, "/"))]
	return i, ok
}

// index apunta la carpeta de cada página y cómo se la puede nombrar: por su título, por su ruta o por el nombre de su
// archivo, en ese orden de preferencia.
func (c *wikiContent) index(pages []wiki.Draft, paths []string) {
	c.dirs = make([]string, len(paths))
	names := []func(int) string{
		func(i int) string { return pages[i].Title },
		func(i int) string { return strings.TrimSuffix(paths[i], path.Ext(paths[i])) },
		func(i int) string { return strings.TrimSuffix(path.Base(paths[i]), path.Ext(paths[i])) },
	}
	for i, p := range paths {
		if d := path.Dir(p); d != "." {
			c.dirs[i] = d
		}
	}
	for _, name := range names {
		for i := range pages {
			key, slug := md.WikiSlug(name(i)), md.WikiSlug(pages[i].Title)
			if _, ok := c.links[key]; !ok && key != "" && slug != "" {
				c.links[key] = wikiTarget{title: pages[i].Title, slug: slug}
			}
		}
	}
}

// wikiPrepare es gallery.PreparePicture esperando a que haya turno.
func wikiPrepare(ctx context.Context, data []byte) (gallery.Picture, error) {
	wait := 100 * time.Millisecond
	for try := 1; ; try++ {
		pic, err := gallery.PreparePicture(ctx, data)
		if !errors.Is(err, imaging.ErrBusy) || try == 8 {
			return pic, err
		}
		select {
		case <-ctx.Done():
			return pic, ctx.Err()
		case <-time.After(wait):
		}
		wait = min(2*wait, 5*time.Second)
	}
}

// image guarda la imagen i si no lo está ya y devuelve cómo se escribe en una página; "" si no entra.
func (c *wikiContent) image(ctx context.Context, i int) (string, error) {
	if v, ok := c.done[i]; ok {
		return v, nil
	}
	f := c.src.Files[i]
	leave := func(why string) (string, error) {
		c.done[i], c.why[i] = "", why
		return "", nil
	}
	switch {
	case !rasterImage(f.Path):
		return leave(wikiSVGWhy)
	case c.full != "":
		return leave(c.full)
	case f.Size > gallery.MaxUploadBytes:
		return leave(gallery.ErrTooBig.Error())
	case c.count >= wikiImagesMax || c.bytes+f.Size > wikiImagesBytes:
		return leave(fmt.Sprintf("Pasan del tope de %d imágenes o %d MiB por migración", wikiImagesMax, wikiImagesBytes>>20))
	}
	data, err := c.src.Read(ctx, i)
	if err != nil {
		return "", err
	}
	pic, err := wikiPrepare(ctx, data)
	var bad imaging.Error // los rechazos de gallery son de este mismo tipo
	switch {
	case errors.Is(err, imaging.ErrBusy):
		return "", err // se reintenta: lo ya guardado no se repite
	case errors.As(err, &bad):
		return leave(err.Error())
	case err != nil:
		return "", err
	}
	name := strings.TrimSuffix(path.Base(f.Path), path.Ext(f.Path))
	id, added, err := c.r.s.Wiki.ImportImage(ctx, c.r.proj, c.who, name, pic)
	var we *wiki.Error
	var refused *accounts.Error
	var space *quota.Exceeded
	switch {
	case errors.As(err, &we), errors.As(err, &refused), errors.As(err, &space):
		c.full = oneLine(err.Error())
		return leave(c.full)
	case err != nil:
		return "", err
	}
	c.count++
	c.bytes += f.Size
	if added {
		c.added++
	}
	c.done[i] = wiki.ImagePath(id)
	return c.done[i], nil
}

// adapt es wiki.Adapt: pone en la página n las imágenes ya subidas y los enlaces como los escribe jighub.
func (c *wikiContent) adapt(ctx context.Context, n int, body string) (string, error) {
	if err := c.pr.tick(ctx); err != nil {
		return "", err
	}
	refs, err := md.WikiRefs(ctx, body)
	if errors.Is(err, md.ErrUnreadable) {
		return body, nil // tampoco se pinta con formato
	}
	if err != nil {
		return "", err
	}
	var b strings.Builder
	prev := 0
	for _, ref := range refs {
		var out string
		switch ref.Kind {
		case md.WikiRefDest, md.WikiRefImg:
			i, isFile := c.find(ref.Text, c.dirs[n])
			switch {
			case isFile && imageExt(c.src.Files[i].Path):
				if out, err = c.image(ctx, i); err != nil {
					return "", err
				}
				if out != "" && ref.Kind == md.WikiRefImg {
					out = ref.Before + "![" + wikiAlt(ref.Alt) + "](" + out + ")" + ref.After
				}
			case !isFile && ref.Kind == md.WikiRefDest:
				out = c.pageLink(ref.Text, c.dirs[n])
			}
		case md.WikiRefBrackets:
			// Dentro de una tabla la barra va escapada: si no, parte la celda.
			line := body[strings.LastIndexByte(body[:ref.Start], '\n')+1 : ref.Start]
			if out, err = c.brackets(ctx, ref.Text, c.dirs[n], strings.HasPrefix(strings.TrimSpace(line), "|")); err != nil {
				return "", err
			}
		}
		if out == "" {
			continue
		}
		b.WriteString(body[prev:ref.Start])
		b.WriteString(out)
		prev = ref.End
	}
	b.WriteString(body[prev:])
	return b.String(), nil
}

// wikiAnchor escribe un `#sección` como el id que jighub da a los encabezados.
func wikiAnchor(v string) string {
	return url.PathEscape(strings.ToLower(strings.Join(strings.Fields(strings.NewReplacer("(", "", ")", "").Replace(v)), "-")))
}

// pageLink es el destino de un enlace Markdown relativo a otra página de la wiki (`Otra-Pagina`, `./Guia.md#uso`), escrito
// como jighub lo resuelve; "" lo deja como está. Una dirección completa, un ancla suelta y lo que no es una página de las que
// vienen no se tocan.
func (c *wikiContent) pageLink(dest, dir string) string {
	rest := strings.TrimSpace(dest)
	for _, base := range c.bases { // solo las que son rutas: `/dueño/repo/wiki/Página`
		if v, ok := strings.CutPrefix(rest, base); ok && strings.HasPrefix(base, "/") {
			rest = "/" + v
			break
		}
	}
	name, anchor, _ := strings.Cut(rest, "#")
	if name == "" || strings.HasPrefix(name, "//") || strings.ContainsAny(name, `?\`) {
		return ""
	}
	if i := strings.IndexByte(name, ':'); i >= 0 && !strings.Contains(name[:i], "/") {
		return "" // con esquema: https, mailto…
	}
	if v, err := url.PathUnescape(name); err == nil {
		name = v
	}
	tries := []string{path.Clean(strings.TrimPrefix(name, "/"))}
	if dir != "" && !strings.HasPrefix(name, "/") {
		tries = []string{path.Join(dir, name), tries[0]}
	}
	for _, t := range tries {
		if t == ".." || strings.HasPrefix(t, "../") {
			continue
		}
		if onboarding.IsMarkdown(t) {
			t = strings.TrimSuffix(t, path.Ext(t))
		}
		page, ok := c.links[md.WikiSlug(t)]
		if !ok {
			continue
		}
		out := page.slug
		if v, err := url.PathUnescape(anchor); err == nil {
			anchor = v
		}
		if anchor != "" {
			out += "#" + wikiAnchor(anchor)
		}
		if out == dest {
			return ""
		}
		return out
	}
	return ""
}

// wikiAlt deja un texto que cabe entre los corchetes de una imagen o un enlace.
func wikiAlt(v string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune("[]\\`<>", r) {
			return ' '
		}
		return r
	}, v))
}

// brackets traduce un `[[…]]` de GitHub, GitLab o Gitea, donde con barra va primero el texto y después la página
// (`[[texto|Página]]`; en jighub, al revés), o es una imagen (`[[foto.png|alt=Foto]]`). "" lo deja como está.
func (c *wikiContent) brackets(ctx context.Context, inner, dir string, table bool) (string, error) {
	if strings.HasPrefix(inner, "_") {
		return "", nil // `[[_TOC_]]` y parecidos
	}
	first, second, piped := strings.Cut(inner, "|")
	clean := func(v string) string { return strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(v), `\`)) }
	first, second = clean(first), clean(second)
	picture := func(i int, alt string) (string, error) {
		if !imageExt(c.src.Files[i].Path) {
			return "", nil
		}
		link, err := c.image(ctx, i)
		if link == "" || err != nil {
			return "", err
		}
		return "![" + wikiAlt(alt) + "](" + link + ")", nil
	}
	if i, ok := c.find(first, dir); ok {
		alt := ""
		for _, o := range strings.Split(second, "|") {
			if v, ok := strings.CutPrefix(strings.TrimSpace(o), "alt="); ok {
				alt = strings.Trim(v, `"'`)
			}
		}
		return picture(i, alt)
	}
	target, label := first, first
	if piped && second != "" {
		if i, ok := c.find(second, dir); ok {
			return picture(i, first)
		}
		target = second
		if label == "" {
			label = second
		}
	}
	lower := strings.ToLower(target)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "mailto:") {
		if strings.ContainsAny(target, "<>") {
			return "", nil
		}
		if !piped && imageExt(target) {
			return "![](<" + target + ">)", nil
		}
		return "[" + wikiAlt(label) + "](<" + target + ">)", nil
	}
	if !piped && imageExt(target) {
		return "", nil // una imagen que la wiki no trae
	}
	name, anchor, _ := strings.Cut(target, "#")
	if onboarding.IsMarkdown(name) {
		name = strings.TrimSuffix(name, path.Ext(name))
	}
	anchor = strings.ToLower(strings.Join(strings.Fields(strings.NewReplacer("(", "", ")", "").Replace(anchor)), "-"))
	if name == "" {
		if anchor == "" {
			return "", nil
		}
		return "[" + wikiAlt(label) + "](#" + url.PathEscape(anchor) + ")", nil
	}
	slug := md.WikiSlug(name)
	page, known := c.links[slug]
	switch {
	case slug == "":
		return "", nil
	case known && anchor != "":
		return "[" + wikiAlt(label) + "](" + page.slug + "#" + url.PathEscape(anchor) + ")", nil
	case !piped && anchor == "" && (!known || page.slug == slug):
		return "", nil // jighub ya lo entiende así
	}
	title := name
	if known {
		if title = page.title; strings.ContainsAny(title, "[]|") || md.WikiSlug(title) != page.slug {
			title = page.slug
		}
	}
	bar := "|"
	if table {
		bar = `\|`
	}
	switch {
	case strings.Contains(title, "|") || strings.Contains(label, "|"):
		return "", nil
	case label == title:
		return "[[" + title + "]]", nil
	}
	return "[[" + title + bar + label + "]]", nil
}

// leftOut dice qué archivos de la wiki no entraron, agrupados por motivo y con un tope de nombres; los grupos pequeños van
// primero para que un montón de fotos no tape lo demás.
func (c *wikiContent) leftOut(ctx context.Context) string {
	type group struct {
		why   string
		names []string
	}
	var groups []*group
	by := map[string]*group{}
	total := 0
	for i, f := range c.src.Files {
		if onboarding.IsMarkdown(f.Path) || c.done[i] != "" {
			continue
		}
		why, tried := c.why[i]
		switch {
		case tried:
			c.r.addNote(ctx, PieceWiki, wikiName(f.Path), "La imagen no entró: "+why, "", "")
		case rasterImage(f.Path):
			why = wikiUnusedWhy
		case imageExt(f.Path):
			why = wikiSVGWhy
		default:
			why = wikiOtherWhy
		}
		g := by[why]
		if g == nil {
			g = &group{why: why}
			by[why] = g
			groups = append(groups, g)
		}
		g.names = append(g.names, f.Path)
		total++
	}
	if total == 0 {
		return ""
	}
	slices.SortStableFunc(groups, func(a, b *group) int { return len(a.names) - len(b.names) })
	room := wikiLeftNames
	var parts []string
	for _, g := range groups {
		n := min(len(g.names), room)
		if n == 0 {
			break
		}
		room -= n
		shown := make([]string, n)
		for i := range shown {
			shown[i] = "«" + wikiName(g.names[i]) + "»"
		}
		parts = append(parts, strings.TrimSuffix(g.why, ".")+": "+strings.Join(shown, ", "))
	}
	list := strings.Join(parts, ". ")
	if rest := total - (wikiLeftNames - room); rest > 0 {
		list += fmt.Sprintf(" y %d más", rest)
	}
	return fmt.Sprintf("%s fuera %d %s de la wiki. %s", pluralWord(total, "Quedó", "Quedaron"), total,
		pluralWord(total, "archivo", "archivos"), list)
}

// detail es el resumen de la pieza: las imágenes que entraron y lo que no.
func (c *wikiContent) detail(ctx context.Context) string {
	left := c.leftOut(ctx)
	if c.added == 0 {
		return left
	}
	got := fmt.Sprintf("%s %d %s de la wiki", pluralWord(c.added, "Se trajo", "Se trajeron"), c.added, pluralWord(c.added, "imagen", "imágenes"))
	if left != "" {
		got += ". " + left
	}
	return got
}
