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
// `GET /projects/:id/uploads/:secret/:filename` (GitLab 17.4 o posterior).
func (g *GitLab) Attachment(ctx context.Context, id string, save func(io.Reader) error) error {
	secret, name, ok := strings.Cut(id, "/")
	if !ok || !uploadSecretRE.MatchString(secret) || !plainName(name) || strings.Contains(name, "/") {
		return attachmentErr("el origen no dio un identificador de adjunto válido")
	}
	return g.releaseFile(ctx, g.projectPath("/uploads/"+secret+"/"+url.PathEscape(name), nil),
		"GitLab no lo entregó (hace falta un token con permiso read_api y, en una instalación propia, GitLab 17.4 o posterior)", save)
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
		return nil, attachmentErr(c.transport(ctx, err).Error())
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
		return nil, attachmentErr(notFound)
	case code == http.StatusUnauthorized || code == http.StatusForbidden:
		return nil, attachmentErr("el servidor no dejó descargarlo")
	}
	return nil, attachmentErr(c.name + " respondió " + strconv.Itoa(resp.StatusCode))
}
