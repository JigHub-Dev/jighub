package issueimport

// Lo que enlazan las páginas de la wiki de GitLab, Gitea y Forgejo. Además de lo que se sube a los issues, una wiki enlaza
// archivos suyos con rutas relativas, que solo existen en la web del origen: primero se les pone delante esa dirección (así,
// se copien o no, no quedan colgando) y después se piden como los demás. De GitLab, sin credencial: su web no entiende el
// token de la API. De Gitea, con el token y sin salir de la instalación que escribió la persona.

import (
	"context"
	"io"
	"net/url"
	"path"
	"regexp"
	"strings"
)

var (
	// wikiDestRE es el destino de un enlace o imagen de markdown, o el src/href de una etiqueta.
	wikiDestRE     = regexp.MustCompile(`(?i)(\]\(<?|<(?:img|a)\b[^>\n]*?\b(?:src|href)=["'])([^)"'<>\s]+)`)
	glWikiUploadRE = regexp.MustCompile(`^uploads/[0-9a-f]{32}/[^/]+$`)
	glUploadPathRE = regexp.MustCompile(`^/uploads/[0-9a-f]{32}/[^/]+$`)
	gtAttachPathRE = regexp.MustCompile(`^/attachments/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
)

// wikiFileExt son las extensiones por las que una ruta relativa de una wiki se toma como un archivo y no como otra página.
var wikiFileExt = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".bmp": true, ".svg": true, ".pdf": true,
	".zip": true, ".gz": true, ".tgz": true, ".mp4": true, ".mov": true, ".webm": true, ".txt": true, ".log": true,
	".csv": true, ".docx": true, ".xlsx": true, ".pptx": true, ".odt": true,
}

// webSegments son los tramos de una ruta de archivo, ya escapados; false si alguno llevaría a otra parte.
func webSegments(p string) (string, bool) {
	segs := strings.Split(p, "/")
	for i, s := range segs {
		if s == "" || s == "." || s == ".." || strings.ContainsRune(s, '\\') {
			return "", false
		}
		segs[i] = url.PathEscape(s)
	}
	return strings.Join(segs, "/"), true
}

// underPrefix devuelve lo que link lleva detrás de prefix (una dirección que acaba en «/»), ya validado y escapado. Solo con el
// mismo esquema y la misma máquina.
func underPrefix(link, prefix string) (string, bool) {
	u, err := url.Parse(link)
	base, berr := url.Parse(prefix)
	if err != nil || berr != nil || u.User != nil || u.Scheme != base.Scheme || !strings.EqualFold(u.Host, base.Host) {
		return "", false
	}
	rest, ok := strings.CutPrefix(u.Path, base.Path)
	if !ok {
		return "", false
	}
	return webSegments(rest)
}

func absoluteDests(body string, to func(dest string) (string, bool)) string {
	return wikiDestRE.ReplaceAllStringFunc(body, func(found string) string {
		g := wikiDestRE.FindStringSubmatch(found)
		if full, ok := to(g[2]); ok {
			return g[1] + full
		}
		return found
	})
}

// relativeDest dice si dest es una ruta escrita sin servidor, y la devuelve sin escapes ni «./».
func relativeDest(dest string) (string, bool) {
	if strings.Contains(dest, ":") || strings.HasPrefix(dest, "#") || strings.HasPrefix(dest, "?") ||
		strings.HasPrefix(dest, "//") || strings.HasPrefix(dest, "-/") {
		return "", false
	}
	d, err := url.PathUnescape(strings.TrimPrefix(dest, "./"))
	if err != nil {
		return "", false
	}
	return d, true
}

type gitlabWiki struct{ g *GitLab }

func (w gitlabWiki) base() string { return w.g.project.Server + "/" + w.g.project.Path }

func (w gitlabWiki) upload(link string) (string, bool) {
	if id, ok := w.g.upload(link); ok {
		return "u:" + id, true
	}
	rest, ok := underPrefix(link, w.base()+"/-/wikis/")
	if !ok {
		return "", false
	}
	if plain, err := url.PathUnescape(rest); err != nil || !glWikiUploadRE.MatchString(plain) {
		return "", false
	}
	return "w:" + rest, true
}

func (w gitlabWiki) picture(ctx context.Context, id string, save func(io.Reader) error) error {
	if rest, ok := strings.CutPrefix(id, "u:"); ok {
		return w.g.picture(ctx, rest, save)
	}
	u, err := url.Parse(w.base() + "/-/wikis/" + strings.TrimPrefix(id, "w:"))
	if err != nil {
		return attachmentErr("la dirección del archivo no se entiende")
	}
	l := leaseOf(ctx)
	l.drop()
	err = func() error {
		for hop := 0; hop <= maxFileHops; hop++ {
			next, err := w.g.fileHop(ctx, u, false, "GitLab no lo entregó (la web de un proyecto privado pide iniciar sesión)", save)
			if next == nil {
				return err
			}
			u = next
		}
		return attachmentErr("demasiadas redirecciones")
	}()
	if herr := l.hold(ctx); herr != nil && err == nil {
		return herr
	}
	return err
}

func (w gitlabWiki) absolute(dest string) (string, bool) {
	d, ok := relativeDest(dest)
	switch {
	case !ok:
		return "", false
	case glUploadPathRE.MatchString(d):
		rest, ok := webSegments(strings.TrimPrefix(d, "/"))
		return w.base() + "/" + rest, ok
	case glWikiUploadRE.MatchString(d):
		rest, ok := webSegments(d)
		return w.base() + "/-/wikis/" + rest, ok
	}
	return "", false
}

type giteaWiki struct{ g *Gitea }

func (w giteaWiki) raw() string { return w.g.project.Server + "/" + w.g.project.Path + "/wiki/raw/" }

func (w giteaWiki) upload(link string) (string, bool) {
	if id, ok := w.g.upload(link); ok {
		return "u:" + id, true
	}
	if rest, ok := underPrefix(link, w.raw()); ok {
		return "w:" + rest, true
	}
	return "", false
}

func (w giteaWiki) picture(ctx context.Context, id string, save func(io.Reader) error) error {
	if rest, ok := strings.CutPrefix(id, "u:"); ok {
		return w.g.picture(ctx, rest, save)
	}
	if err := w.g.checkLimit(); err != nil {
		return err
	}
	l := leaseOf(ctx)
	l.drop()
	err := w.g.webFile(ctx, "/"+w.g.project.Path+"/wiki/raw/"+strings.TrimPrefix(id, "w:"), save)
	if herr := l.hold(ctx); herr != nil && err == nil {
		return herr
	}
	return err
}

func (w giteaWiki) absolute(dest string) (string, bool) {
	d, ok := relativeDest(dest)
	switch {
	case !ok:
		return "", false
	case gtAttachPathRE.MatchString(d):
		return w.g.project.Server + d, true
	case strings.HasPrefix(d, "/") || !wikiFileExt[strings.ToLower(path.Ext(d))]:
		return "", false
	}
	rest, ok := webSegments(strings.TrimPrefix(path.Clean("/"+d), "/"))
	return w.raw() + rest, ok
}

// WikiAssets es con qué pedir lo que enlazan las páginas de la wiki de ese origen, y cómo escribir con su dirección completa
// las rutas relativas de una página. ok es false donde la wiki no se trae por la API.
func WikiAssets(client AssetClient) (assets AssetClient, absolute func(body string) string, ok bool) {
	switch c := client.(type) {
	case *GitLab:
		w := gitlabWiki{c}
		return w, func(body string) string { return absoluteDests(body, w.absolute) }, true
	case *Gitea:
		w := giteaWiki{c}
		return w, func(body string) string { return absoluteDests(body, w.absolute) }, true
	}
	return nil, nil, false
}
