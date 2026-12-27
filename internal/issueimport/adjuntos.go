package issueimport

// La descarga de los adjuntos de las versiones de GitHub y GitLab. La primera petición va a la API del origen, con la
// dirección armada aquí y el token. Los dos suelen contestar con una redirección a su almacén: se sigue a mano, sin ninguna
// credencial, solo por https, con las direcciones comprobadas al conectar (netguard) en cada salto y hasta maxFileHops.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"jighub/internal/netguard"
)

// maxFileHops son las redirecciones que se siguen al descargar un adjunto.
const maxFileHops = 3

// errRefused es un adjunto que el servidor negó o no encontró, no uno que llegó mal.
var errRefused = fmt.Errorf("%w", ErrAttachment)

func refusedErr(msg string) error { return &plainErr{msg: msg, cause: errRefused} }

// Lo que se sabe de quién lee el proyecto de GitLab.
const (
	glUnknown int32 = iota
	glPublic
	glNotPublic
)

var (
	assetIDRE      = regexp.MustCompile(`^[0-9]{1,20}$`)
	uploadSecretRE = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

// AllowPrivateRedirects deja que las redirecciones de una descarga lleven a la red interna. Solo para una instalación cuya
// política la admite (un GitLab propio con su almacén dentro).
func (c *Core) AllowPrivateRedirects() { c.Hop = netguard.Transport(true) }

func (c *Core) useHop(rt http.RoundTripper) { c.Hop = rt }

// sizedBody es un cuerpo que dice cuánto declara traer (-1: no se sabe).
type sizedBody struct {
	io.Reader
	n int64
}

// SizeHint es el Content-Length de la respuesta.
func (s sizedBody) SizeHint() int64 { return s.n }

// Attachment descarga el adjunto (asset) con ese identificador y entrega su contenido a save, con los mismos errores que
// Gitea.Attachment.
func (g *GitHub) Attachment(ctx context.Context, id string, save func(io.Reader) error) error {
	if !assetIDRE.MatchString(id) {
		return attachmentErr("el origen no dio un identificador de adjunto válido")
	}
	return g.releaseFile(ctx, g.path("/releases/assets/"+id, nil),
		"GitHub no lo encontró (con un repositorio privado hace falta un token que pueda leerlo)", save)
}

// ReleaseAsset descarga el adjunto de una versión. Sin token y con su dirección web en este repositorio se baja por la web,
// que no gasta cupo (por la API cada uno es una de las 60 peticiones de la hora). Con token, sin esa dirección o si la web no
// lo entrega, se pide por la API con su identificador, como Attachment.
func (g *GitHub) ReleaseAsset(ctx context.Context, id, web string, save func(io.Reader) error) error {
	if g.token != "" || !g.ownRelease(web) {
		return g.Attachment(ctx, id, save)
	}
	started := false
	l := leaseOf(ctx)
	l.drop()
	err := g.follow(ctx, web, func(r io.Reader) error {
		started = true
		return save(r)
	})
	if herr := l.hold(ctx); herr != nil && err == nil {
		return herr
	}
	if err != nil && !started && ctx.Err() == nil {
		return g.Attachment(ctx, id, save)
	}
	return err
}

// ownRelease dice si link es la descarga web de un adjunto de una versión de este repositorio.
func (g *GitHub) ownRelease(link string) bool {
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "https" || u.Host != "github.com" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		strings.Contains(u.Path+"/", "/../") || strings.Contains(u.Path+"/", "/./") {
		return false
	}
	prefix := "/" + g.repo.Owner + "/" + g.repo.Name + "/releases/download/"
	return len(u.Path) > len(prefix) && strings.EqualFold(u.Path[:len(prefix)], prefix)
}

// Upload reconoce en el enlace de una versión un archivo subido al propio proyecto y devuelve con qué pedirlo
// («secreto/nombre»). GitLab los escribe como `/grupo/proyecto/uploads/…` o `/-/project/<id>/uploads/…`; cualquier otro
// enlace (otro servidor, otro proyecto, un paquete) no lo es.
func (p GitLabProject) Upload(link string, projectID int64) (string, bool) {
	u, err := url.Parse(link)
	server, serr := url.Parse(p.Server)
	if err != nil || serr != nil || u.User != nil || u.Scheme != "https" && u.Scheme != "http" || !strings.EqualFold(u.Host, server.Host) {
		return "", false
	}
	rest, ok := strings.CutPrefix(u.Path, strings.TrimSuffix(server.Path, "/")+"/")
	if !ok {
		return "", false
	}
	segs := strings.Split(rest, "/")
	n := len(segs)
	if n < 4 || segs[n-3] != "uploads" || !uploadSecretRE.MatchString(segs[n-2]) || !plainName(segs[n-1]) {
		return "", false
	}
	head := strings.Join(segs[:n-3], "/")
	if !strings.EqualFold(head, p.Path) && (projectID <= 0 || head != "-/project/"+strconv.FormatInt(projectID, 10)) {
		return "", false
	}
	return segs[n-2] + "/" + segs[n-1], true
}

func plainName(s string) bool { return s != "" && s != "." && s != ".." }

// Attachment descarga un archivo subido al proyecto (el identificador de GitLabProject.Upload) por la API
// `GET /projects/:id/uploads/:secret/:filename` (GitLab 17.4 o posterior), que solo atiende a miembros. De un proyecto
// público, lo que la API niega (sin token, sin ser miembro, una versión anterior) se baja sin credencial por su dirección web,
// que abre cualquiera.
func (g *GitLab) Attachment(ctx context.Context, id string, save func(io.Reader) error) error {
	secret, name, ok := strings.Cut(id, "/")
	if !ok || !uploadSecretRE.MatchString(secret) || !plainName(name) || strings.Contains(name, "/") {
		return attachmentErr("el origen no dio un identificador de adjunto válido")
	}
	web := g.project.Server + "/" + g.project.Path + "/uploads/" + secret + "/" + url.PathEscape(name)
	if g.token == "" && g.visibility.Load() == glPublic {
		return g.webUpload(ctx, web, save)
	}
	err := g.releaseFile(ctx, g.projectPath("/uploads/"+secret+"/"+url.PathEscape(name), nil),
		"GitLab no lo entregó (hace falta un token con permiso read_api y, en una instalación propia, GitLab 17.4 o posterior)", save)
	if !errors.Is(err, errRefused) || !g.public(ctx) {
		return err
	}
	if werr := g.webUpload(ctx, web, save); werr == nil || !errors.Is(werr, ErrAttachment) {
		return werr
	}
	return err
}

// public dice si el proyecto lo lee cualquiera; ante la duda, no.
func (g *GitLab) public(ctx context.Context) bool {
	if v := g.visibility.Load(); v != glUnknown {
		return v == glPublic
	}
	var p struct {
		Visibility string `json:"visibility"`
	}
	if _, err := g.get(ctx, g.projectPath("", nil), &p); err != nil {
		return false
	}
	g.seeVisibility(p.Visibility)
	return p.Visibility == "public"
}

func (g *GitLab) seeVisibility(v string) {
	switch v {
	case "public":
		g.visibility.Store(glPublic)
	case "private", "internal":
		g.visibility.Store(glNotPublic)
	}
}

// webUpload baja un archivo por su dirección web, sin credencial. Si el servidor manda a iniciar sesión, no se guarda esa
// página en su lugar.
func (g *GitLab) webUpload(ctx context.Context, address string, save func(io.Reader) error) error {
	u, err := url.Parse(address)
	if err != nil {
		return attachmentErr("la dirección del adjunto no se entiende")
	}
	l := leaseOf(ctx)
	l.drop()
	err = func() error {
		for hop := 0; hop <= maxFileHops; hop++ {
			next, err := g.fileHop(ctx, u, false, "GitLab no lo entregó", save)
			if next == nil {
				return err
			}
			if strings.HasSuffix(next.Path, "/users/sign_in") {
				return refusedErr("GitLab pide iniciar sesión para entregarlo")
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

// releaseFile es la descarga de un adjunto de la API de este Core. Como en fetch, mientras llega no se retiene el turno ni
// la memoria de la migración.
func (c *Core) releaseFile(ctx context.Context, address, notFound string, save func(io.Reader) error) error {
	if err := c.checkLimit(); err != nil {
		return err
	}
	l := leaseOf(ctx)
	l.drop()
	err := c.followFile(ctx, address, notFound, save)
	if herr := l.hold(ctx); herr != nil && err == nil {
		return herr
	}
	return err
}

func (c *Core) followFile(ctx context.Context, address, notFound string, save func(io.Reader) error) error {
	u, err := url.Parse(address)
	base, berr := url.Parse(c.Base)
	if err != nil || berr != nil || u.Host != base.Host || u.Scheme != base.Scheme {
		return attachmentErr("la dirección del adjunto no es de la API de " + c.name)
	}
	for hop := 0; hop <= maxFileHops; hop++ {
		next, err := c.fileHop(ctx, u, hop == 0, notFound, save)
		if next == nil {
			return err
		}
		u = next
	}
	return attachmentErr("demasiadas redirecciones")
}

// fileHop hace una petición de la descarga. Si la respuesta redirige a un sitio admitido devuelve su dirección; si no, el
// resultado. origin dice que es la petición a la API: la única que lleva credencial.
func (c *Core) fileHop(ctx context.Context, u *url.URL, origin bool, notFound string, save func(io.Reader) error) (*url.URL, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, attachmentErr("la dirección del adjunto no se entiende")
	}
	transport := c.Hop
	if origin {
		transport = c.HTTP.Transport
		c.spec.headers(req.Header, c.token)
	}
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Accept", "application/octet-stream")
	// Sin esto Go pide gzip y descomprime por su cuenta lo que un almacén marque así: el archivo ya no sería el mismo.
	req.Header.Set("Accept-Encoding", "identity")
	// Ninguna redirección la sigue net/http: copiaría las cabeceras.
	client := &http.Client{Transport: transport, Timeout: attachmentTimeout, CheckRedirect: netguard.Redirects(0)}
	resp, err := client.Do(req)
	if err != nil {
		// El error de net/http lleva la dirección, que en el almacén va firmada: no se pasa.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		if errors.Is(err, netguard.ErrBlocked) {
			if origin {
				return nil, fmt.Errorf("no pude hablar con %s: %w", c.name, errPrivateServer)
			}
			return nil, attachmentErr("la redirección lleva a una red interna y no se sigue")
		}
		if ctx.Err() != nil {
			return nil, c.transport(ctx, err)
		}
		return nil, unreachable{attachmentErr(c.transport(ctx, err).Error())}
	}
	defer resp.Body.Close()
	remaining, reset := -1, time.Time{}
	if origin { // el cupo lo dice la API, no el almacén
		lim := c.spec.limits(resp.Header)
		c.mu.Lock()
		c.requests++
		if !lim.Ignore {
			if lim.Remaining >= 0 {
				c.remaining = lim.Remaining
			}
			if !lim.Reset.IsZero() {
				c.reset = lim.Reset
			}
		}
		remaining, reset = c.remaining, c.reset
		c.mu.Unlock()
	}
	switch code := resp.StatusCode; {
	case code == http.StatusOK:
		return nil, save(sizedBody{resp.Body, resp.ContentLength})
	case code == http.StatusMovedPermanently || code == http.StatusFound || code == http.StatusSeeOther ||
		code == http.StatusTemporaryRedirect || code == http.StatusPermanentRedirect:
		next, err := resp.Location()
		if err != nil || next.Scheme != "https" || next.Host == "" || next.User != nil {
			return nil, attachmentErr("la redirección no lleva a una dirección https y no se sigue")
		}
		return next, nil
	case origin && (code == http.StatusTooManyRequests || code == http.StatusForbidden && (remaining == 0 || resp.Header.Get("Retry-After") != "")):
		rl := c.rateLimit(reset)
		if ra, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil {
			rl.Reset = c.Now().Add(time.Duration(ra) * time.Second)
		}
		return nil, rl
	case code == http.StatusNotFound:
		return nil, refusedErr(notFound)
	case code == http.StatusUnauthorized || code == http.StatusForbidden:
		return nil, refusedErr("el servidor no dejó descargarlo")
	}
	failed := attachmentErr(c.name + " respondió " + strconv.Itoa(resp.StatusCode))
	if resp.StatusCode >= http.StatusInternalServerError {
		failed = unreachable{failed}
	}
	return nil, failed
}
