package onboarding

// La credencial de git por https: un ayudante que solo la entrega para el protocolo, la máquina y la ruta exactos del repositorio que
// se escribió, y sin seguir redirecciones. Vale para todo lo que jighub hace con token: importar, migrar (código y wiki), traer una
// cuenta y los espejos.

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"jighub/internal/netguard"
)

// credentialHelper es el ayudante, en sh porque corre también dentro del git aislado. No lleva secretos (va en la línea de
// comandos): el token y lo que se espera le llegan por el entorno. Ante cualquier otra pregunta no contesta nada.
const credentialHelper = `!f() { test "$1" = get || return 0; p= h= r=; ` +
	`while IFS= read -r l && test -n "$l"; do case "$l" in protocol=*) p=${l#protocol=};; host=*) h=${l#host=};; path=*) r=${l#path=};; esac; done; ` +
	`test "$p" = "$GIT_JIGHUB_PROTOCOL" && test "$h" = "$GIT_JIGHUB_HOST" && test "$r" = "$GIT_JIGHUB_PATH" || return 0; ` +
	`printf 'username=%s\npassword=%s\n' "$GIT_JIGHUB_USER" "$GIT_JIGHUB_TOKEN"; }; f`

// useCredential le da a git el token. Va después del `-c credential.helper=` que vacía los ayudantes heredados.
func (t *transport) useCredential() {
	t.args = append(t.args, "-c", "credential.helper="+credentialHelper, "-c", "credential.useHttpPath=true", "-c", "http.followRedirects=false")
	// Con GIT_ delante: es lo único que el git aislado deja pasar. La ruta, como la compara git: decodificada y sin «/» a los lados.
	t.env = append(t.env, "GIT_JIGHUB_USER="+basicUser(t.u.Hostname()), "GIT_JIGHUB_TOKEN="+t.token,
		"GIT_JIGHUB_PROTOCOL="+t.u.Scheme, "GIT_JIGHUB_HOST="+t.u.Host, "GIT_JIGHUB_PATH="+strings.Trim(t.u.Path, "/"))
}

// redirected reconoce lo que dice git cuando el servidor redirige y no se le deja seguir. Solo en sus líneas: lo que manda el
// servidor llega con «remote:» delante.
var redirected = regexp.MustCompile(`(?m)^(?:fatal: unable to access |error: RPC failed).*returned error: 30[12378]\b`)

// moved es el fallo de un git con token al que el servidor contestó con una redirección; nil si fue otra cosa. service es lo que
// git pedía: git-upload-pack (traer) o git-receive-pack (enviar).
func (t *transport) moved(ctx context.Context, out, service string) *Failure {
	if t.token == "" || !redirected.MatchString(out) {
		return nil
	}
	say := "El repositorio se movió: el servidor redirige a otra dirección. Con un token, jighub no sigue redirecciones: mira en el origen cuál es su dirección y vuelve a configurarlo con ella."
	switch addr, isRepo := t.newAddress(ctx, service); {
	case isRepo:
		say = "El repositorio se movió: el servidor redirige a «" + addr + "». Con un token, jighub no sigue redirecciones. Comprueba que esa dirección es la tuya y vuelve a configurarlo con ella."
	case addr != "":
		say = "El servidor de git redirige a «" + addr + "», que no parece la dirección de un repositorio. Con un token, jighub no sigue redirecciones: revisa la dirección y el token."
	}
	return &Failure{Code: CodeMoved, Permanent: true, Msg: say}
}

// newAddress es la dirección a la que redirige el origen, lista para enseñarla.
func (t *transport) newAddress(ctx context.Context, service string) (addr string, isRepo bool) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	to := redirectsTo(ctx, t.u, t.token, t.allowPrivate, service)
	if to == nil {
		return "", false
	}
	return cleanAddress(to, t.token)
}

// redirectsTo pregunta al origen, sin seguirlo, adónde manda info/refs: primero sin credencial y, si así no redirige y hay token,
// con ella y a la misma dirección exacta. nil si no redirige o no se pudo preguntar.
func redirectsTo(ctx context.Context, u *url.URL, token string, allowPrivate bool, service string) *url.URL {
	tr := netguard.Transport(allowPrivate)
	tr.Proxy = nil // como el proxy de git: se conecta directo, comprobando la dirección
	defer tr.CloseIdleConnections()
	hc := &http.Client{Transport: tr, CheckRedirect: netguard.Redirects(0)}
	ask := strings.TrimRight(u.String(), "/") + "/info/refs?service=" + service
	for _, withToken := range []bool{false, true} {
		if withToken && token == "" {
			break
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, ask, nil)
		if err != nil {
			return nil
		}
		if withToken {
			req.SetBasicAuth(basicUser(u.Hostname()), token)
		}
		res, err := hc.Do(req)
		if err != nil {
			return nil
		}
		_ = res.Body.Close()
		if res.StatusCode >= 300 && res.StatusCode < 400 {
			to, err := res.Location() // ya resuelta contra la que se pidió
			if err != nil {
				return nil
			}
			return to
		}
	}
	return nil
}

// completeTimeout es lo que se espera al origen para saber si la dirección va con «.git».
const completeTimeout = 10 * time.Second

// withGitSuffix completa una dirección https pegada sin «.git» cuando el origen redirige exactamente a ella (GitLab lo hace):
// mismo protocolo, máquina y puerto, y la misma ruta con «.git». Se llama antes de guardarla y de dar la credencial a git, para
// que nadie tenga que saberlo. Con cualquier otra cosa (u otro fallo) se deja como está: si redirige a otro sitio, git con token
// no lo sigue y sale `movido`.
func (p Policy) withGitSuffix(ctx context.Context, u *url.URL, token, service string) *url.URL {
	if u.Scheme != "https" && u.Scheme != "http" || strings.HasSuffix(u.Path, ".git") {
		return u
	}
	ctx, cancel := context.WithTimeout(ctx, completeTimeout)
	defer cancel()
	to := redirectsTo(ctx, u, token, p.AllowPrivate, service)
	if to == nil || to.User != nil || to.Scheme != u.Scheme || hostPort(to) != hostPort(u) || to.EscapedPath() != u.EscapedPath()+".git/info/refs" {
		return u
	}
	out := *u
	out.Path += ".git"
	if u.RawPath != "" {
		out.RawPath = u.EscapedPath() + ".git"
	}
	return &out
}

// hostPort es la máquina y el puerto de una dirección http, con el puerto puesto aunque sea el de siempre.
func hostPort(u *url.URL) string {
	port := u.Port()
	if port == "" {
		port = "443"
		if u.Scheme == "http" {
			port = "80"
		}
	}
	return strings.ToLower(u.Hostname()) + " " + port
}

// maxAddress es la dirección nueva más larga que se enseña.
const maxAddress = 300

// cleanAddress deja lo que mandó el servidor listo para enseñarlo: sin usuario, consulta ni fragmento, y sin el token si lo
// repitió. isRepo dice si era la dirección de un repositorio (acaba en /info/refs, que se quita).
func cleanAddress(to *url.URL, token string) (addr string, isRepo bool) {
	if to.Scheme != "https" && to.Scheme != "http" || to.Host == "" {
		return "", false
	}
	path, isRepo := strings.CutSuffix(to.Path, "/info/refs")
	clean := url.URL{Scheme: to.Scheme, Host: redact(to.Host, token), Path: redact(path, token)}
	if addr = clean.String(); len(addr) > maxAddress {
		return "", false
	}
	return addr, isRepo
}
