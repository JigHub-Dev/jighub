package issueimport

// La descarga de un archivo adjunto de Gitea o Forgejo. La dirección se arma aquí, con la de la instalación que escribió la
// persona y el identificador del adjunto: el `browser_download_url` que manda el origen no se usa, así que el token no puede
// acabar en otra máquina ni fuera de la subruta. No se sigue ninguna redirección: quien guarda los adjuntos en otro almacén o
// como enlace externo contesta con una, y ese archivo no se trae.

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

// attachmentTimeout es lo más que dura la descarga de un adjunto.
const attachmentTimeout = 10 * time.Minute

var attachmentIDRE = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)

// ErrAttachment es «ese adjunto no se pudo pedir»: los demás pueden seguir. Su texto es para la persona.
var ErrAttachment = errors.New("el adjunto no se pudo descargar")

func attachmentErr(msg string) error { return &plainErr{msg: msg, cause: ErrAttachment} }

// Attachment pide el adjunto con ese identificador (el `uuid` de la API) y entrega su contenido a save, sin cargarlo en
// memoria. Mientras llega no se retiene el turno ni la memoria de la migración. Un fallo de save se devuelve tal cual; un
// límite de peticiones, como *RateLimitError; lo que solo afecta a este archivo, como ErrAttachment.
func (g *Gitea) Attachment(ctx context.Context, id string, save func(io.Reader) error) error {
	if !attachmentIDRE.MatchString(id) {
		return attachmentErr("el origen no dio un identificador de adjunto válido")
	}
	if err := g.checkLimit(); err != nil {
		return err
	}
	l := leaseOf(ctx)
	l.drop()
	err := g.attachment(ctx, id, save)
	if herr := l.hold(ctx); herr != nil && err == nil {
		return herr
	}
	return err
}

func (g *Gitea) attachment(ctx context.Context, id string, save func(io.Reader) error) error {
	return g.webFile(ctx, "/attachments/"+id, save)
}

// webFile pide un archivo a la web de la instalación (no a su API), con el token y sin seguir redirecciones. rest empieza
// por «/» y sus tramos ya vienen validados.
func (g *Gitea) webFile(ctx context.Context, rest string, save func(io.Reader) error) error {
	root, err := url.Parse(strings.TrimSuffix(g.Base, giteaAPI))
	if err != nil {
		return g.unreadable(err)
	}
	address := strings.TrimSuffix(root.String(), "/") + rest
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return g.unreadable(err)
	}
	if req.URL.Host != root.Host || !under(req.URL, root) {
		return attachmentErr("la dirección del adjunto no es de la instalación")
	}
	req.Header.Set("User-Agent", UserAgent)
	g.spec.headers(req.Header, g.token)
	req.Header.Set("Accept", "application/octet-stream")
	// El mismo transporte (netguard) que la API, con otro plazo y sin redirecciones.
	client := &http.Client{Transport: g.HTTP.Transport, Timeout: attachmentTimeout, CheckRedirect: netguard.Redirects(0)}
	resp, err := client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		if errors.Is(err, netguard.ErrBlocked) {
			return fmt.Errorf("no pude hablar con %s: %w", g.name, errPrivateServer)
		}
		if ctx.Err() != nil {
			return g.transport(ctx, err)
		}
		return attachmentErr(g.transport(ctx, err).Error())
	}
	defer resp.Body.Close()
	g.mu.Lock()
	g.requests++
	g.mu.Unlock()
	switch {
	case resp.StatusCode == http.StatusOK:
		return save(resp.Body)
	case resp.StatusCode == http.StatusTooManyRequests:
		rl := g.rateLimit(time.Time{})
		if ra, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil {
			rl.Reset = g.Now().Add(time.Duration(ra) * time.Second)
		}
		return rl
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		return attachmentErr("el servidor lo entrega desde otra dirección (otro almacén o un enlace externo) y esa redirección no se sigue")
	case resp.StatusCode == http.StatusNotFound:
		return attachmentErr("el servidor no lo encontró (con un repositorio privado hace falta un token que pueda leerlo)")
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return attachmentErr("el servidor no dejó descargarlo con este token")
	}
	return attachmentErr(g.name + " respondió " + strconv.Itoa(resp.StatusCode))
}
