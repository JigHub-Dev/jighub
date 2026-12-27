package terminal

// Las peticiones. Hay un solo sitio que arma direcciones y solo habla con el servidor de la sesión: el token no sale hacia
// otro, ni siguiendo una redirección.

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"jighub/internal/averia"
	"jighub/internal/campoerr"
	"jighub/internal/terminalid"
)

const (
	maxRespuesta = 16 << 20
	maxCabeceras = 64 << 10
	plazo        = 90 * time.Second
)

// esLocal admite también los nombres bajo .localhost, que están reservados para esta máquina (RFC 6761).
func esLocal(host string) bool {
	return host == "localhost" || strings.HasSuffix(host, ".localhost") || host == "127.0.0.1" || host == "::1"
}

// marcarEnLocal conecta un nombre bajo .localhost con esta máquina sin preguntarlo al DNS, que en algún sistema podría
// contestar otra cosa.
func marcarEnLocal(marcar func(context.Context, string, string) (net.Conn, error)) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, red, dir string) (net.Conn, error) {
		host, puerto, err := net.SplitHostPort(dir)
		if err != nil || !strings.HasSuffix(host, ".localhost") {
			return marcar(ctx, red, dir)
		}
		c, err := marcar(ctx, red, net.JoinHostPort("127.0.0.1", puerto))
		if err != nil {
			return marcar(ctx, red, net.JoinHostPort("::1", puerto))
		}
		return c, nil
	}
}

// servidor deja una dirección en su forma única (esquema y host en minúsculas, sin el puerto de siempre) y rechaza lo que
// no puede ser el origen de una instalación. El mensaje no repite lo escrito: puede llevar una clave.
func servidor(raw string) (string, error) {
	mala := uso("La dirección del servidor es como https://jighub.ejemplo.com: sin usuario, ruta ni parámetros.")
	raw = strings.TrimSpace(raw)
	if strings.Contains(raw, "jh_") { // un token puesto donde va la dirección acabaría en una consulta de DNS
		return "", mala
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") || u.Hostname() == "" {
		return "", mala
	}
	host, puerto := strings.ToLower(u.Hostname()), u.Port()
	switch u.Scheme {
	case "https":
		if puerto == "443" {
			puerto = ""
		}
	case "http":
		if !esLocal(host) {
			return "", uso("Sin https solo se entra a esta máquina (localhost, 127.0.0.1 o ::1): el token viajaría a la vista.")
		}
		if puerto == "80" {
			puerto = ""
		}
	default:
		return "", mala
	}
	switch {
	case puerto != "":
		host = net.JoinHostPort(host, puerto)
	case strings.Contains(host, ":"):
		host = "[" + host + "]"
	}
	return u.Scheme + "://" + host, nil
}

// redExterna y redLocal son una por proceso: así las peticiones reutilizan la conexión.
var (
	redExterna = sync.OnceValue(func() *http.Transport {
		t := http.DefaultTransport.(*http.Transport).Clone()
		t.MaxResponseHeaderBytes = maxCabeceras
		return t
	})
	redLocal = sync.OnceValue(func() *http.Transport {
		t := redExterna().Clone()
		t.Proxy = nil
		t.DialContext = marcarEnLocal((&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext)
		return t
	})
)

// clienteHTTP no sigue redirecciones; hacia esta misma máquina no pasa por ningún proxy.
func clienteHTTP(base string, rt http.RoundTripper) *http.Client {
	if rt == nil {
		if strings.HasPrefix(base, "http://") {
			rt = redLocal()
		} else {
			rt = redExterna()
		}
	}
	return &http.Client{Transport: oyeVencimiento{rt}, Timeout: plazo, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

type respuesta struct {
	estado int
	datos  []byte
	cab    http.Header
	metodo string
	// abierta es la respuesta con el cuerpo por leer, en lo que no cabe en memoria (mandar).
	abierta *http.Response
}

// creaciones son los POST que crean algo y que la API deja repetir con la misma Idempotency-Key sin duplicarlo
// (internal/api/idempotencia.go; commits la trata por su cuenta). Van sin «/api/v1/»; «*» es un trozo. Una que falte aquí
// solo se queda sin repetir: no se añade ninguna de las que no usan la clave (subidas de archivos, rotar el token).
// Los tres SDK llevan la misma lista; cmd/sdkgen/creaciones_test.go comprueba que coinciden y que no falta ningún 201.
var creaciones = []string{
	"collections",
	"orgs",
	"orgs/*/autolinks",
	"orgs/*/freezes",
	"orgs/*/invite-links",
	"orgs/*/issue-types",
	"orgs/*/milestones",
	"orgs/*/projects",
	"orgs/*/projects/empty",
	"orgs/*/projects/from-template",
	"orgs/*/properties",
	"orgs/*/replace",
	"orgs/*/reply-templates",
	"orgs/*/teams",
	"orgs/*/webhooks",
	"projects/*/*/access-requests",
	"projects/*/*/agent-notes",
	"projects/*/*/autolinks",
	"projects/*/*/automations",
	"projects/*/*/badges/key",
	"projects/*/*/changes/*/comments",
	"projects/*/*/changes/*/review-requests",
	"projects/*/*/changes/*/reviews",
	"projects/*/*/code-watch",
	"projects/*/*/commits",
	"projects/*/*/deployments",
	"projects/*/*/discussion-categories",
	"projects/*/*/discussions",
	"projects/*/*/discussions/*/comments",
	"projects/*/*/discussions/*/convert",
	"projects/*/*/discussions/*/transfer",
	"projects/*/*/environments/*/rollback",
	"projects/*/*/errands",
	"projects/*/*/exports",
	"projects/*/*/forks",
	"projects/*/*/freezes",
	"projects/*/*/freezes/*/pass-requests",
	"projects/*/*/incidents/*/notes",
	"projects/*/*/invite-links",
	"projects/*/*/issue-exports",
	"projects/*/*/issue-filters",
	"projects/*/*/issue-source-imports",
	"projects/*/*/issues",
	"projects/*/*/issues/*/comments",
	"projects/*/*/requests/*/files",
	"projects/*/*/auto-requests/*/files",
	"projects/*/*/issues/*/convert",
	"projects/*/*/issues/*/plan",
	"projects/*/*/issues/*/tasks/*/sub-issue",
	"projects/*/*/issues/*/transfer",
	"projects/*/*/issues/plan",
	"projects/*/*/labels",
	"projects/*/*/markers",
	"projects/*/*/migrations",
	"projects/*/*/milestones",
	"projects/*/*/proposals",
	"projects/*/*/proposals/*/comments",
	"projects/*/*/proposals/*/revert",
	"projects/*/*/proposals/*/split",
	"projects/*/*/proposals/*/verdicts",
	"projects/*/*/proposals/*/versions",
	"projects/*/*/questions",
	"projects/*/*/recurring-issues",
	"projects/*/*/recurring-issues/*/launch",
	"projects/*/*/releases",
	"projects/*/*/releases/*/discussion",
	"projects/*/*/reply-templates",
	"projects/*/*/security-reports",
	"projects/*/*/security-reports/*/messages",
	"projects/*/*/task-runs/*/repeat",
	"projects/*/*/tasks/*/run",
	"projects/*/*/token-usage",
	"projects/*/*/trunks",
	"projects/*/*/webhooks",
	"projects/*/*/wiki/pages",
	"projects/*/*/wiki/suggestions",
	"user/issue-views",
	"user/lists",
	"user/saved-replies",
	"user/saved-searches",
}

func esCreacion(ruta string) bool {
	resto, con := strings.CutPrefix(ruta, "/api/v1/")
	return con && slices.ContainsFunc(creaciones, func(patron string) bool {
		si, _ := path.Match(patron, resto)
		return si
	})
}

// pedir hace una petición a `base` + ruta. La ruta empieza por «/» y sus partes llegan ya escapadas. El cuerpo va en memoria,
// así que se puede volver a mandar; cuándo se manda, lo decide aguantar (aguante.go).
func pedir(ctx context.Context, rt http.RoundTripper, base, metodo, ruta string, q url.Values, cuerpo []byte, cab map[string]string) (*respuesta, error) {
	c := claseEscritura
	switch {
	case strings.HasPrefix(ruta, "/oauth/"):
		c = claseAcceso
	case metodo == http.MethodGet || metodo == http.MethodHead:
		c = claseLectura
	case reintentosDe(ctx).dormir != nil && metodo == http.MethodPost && cab["Authorization"] != "" && esCreacion(ruta):
		c = claseConClave
		if cab["Idempotency-Key"] == "" { // la de quien llama manda
			cab = maps.Clone(cab)
			cab["Idempotency-Key"] = rand.Text()
		}
	}
	return aguantar(ctx, c, func() (*respuesta, error) { return pedirUnaVez(ctx, rt, base, metodo, ruta, q, cuerpo, cab) })
}

// pedirUnaVez es un solo envío. El fallo de un envío que se quedó sin respuesta entera lleva su causa.
func pedirUnaVez(ctx context.Context, rt http.RoundTripper, base, metodo, ruta string, q url.Values, cuerpo []byte, cab map[string]string) (*respuesta, error) {
	u := base + ruta
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	var rd io.Reader
	if cuerpo != nil {
		rd = bytes.NewReader(cuerpo)
	}
	req, err := http.NewRequestWithContext(ctx, metodo, u, rd)
	if err != nil || !strings.HasPrefix(ruta, "/") || req.URL.User != nil || req.URL.Scheme+"://"+strings.ToLower(req.URL.Host) != base {
		return nil, fallo(salidaOtro, "No se pudo armar la petición a ese servidor.")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", agenteHTTP())
	if ctx.Value(claveIngles{}) != nil {
		req.Header.Set("Accept-Language", "en")
	}
	for k, v := range cab {
		req.Header.Set(k, v)
	}
	res, err := clienteHTTP(base, rt).Do(req)
	if err != nil {
		causa := err
		var red *url.Error
		if errors.As(err, &red) {
			err = red.Err // sin la dirección entera: la búsqueda que lleve no hace falta en un registro
		}
		f := fallo(salidaServidor, fmt.Sprintf("No se pudo hablar con %s: %v", base, err)+pistaRed(err)+dudaDeEscritura(metodo, causa))
		f.causa = causa
		return nil, f
	}
	defer res.Body.Close()
	datos, err := io.ReadAll(io.LimitReader(res.Body, maxRespuesta+1))
	if err != nil {
		f := fallo(salidaServidor, "La respuesta del servidor se cortó."+dudaDeEscritura(metodo, err))
		f.causa = err
		return nil, f
	}
	if len(datos) > maxRespuesta {
		return nil, fallo(salidaServidor, "La respuesta del servidor pasa de 16 MiB: pide una página más corta o un solo archivo.")
	}
	if res.StatusCode >= 300 && res.StatusCode < 400 && res.StatusCode != http.StatusNotModified {
		return nil, fallo(salidaServidor, "El servidor quiso mandarte a otra dirección y no se sigue. Comprueba la dirección con la que entraste.")
	}
	return &respuesta{estado: res.StatusCode, datos: datos, cab: res.Header, metodo: metodo}, nil
}

// pistaRed dice qué comprobar cuando la petición no llegó a tener respuesta. Si la cortó quien la pidió, nada.
func pistaRed(err error) string {
	var nombre *net.DNSError
	var certificado *tls.CertificateVerificationError
	var red net.Error
	switch {
	case errors.Is(err, context.Canceled):
		return ""
	case errors.As(err, &nombre):
		return "\nEse nombre no se resuelve: mira que la dirección esté bien escrita y revisa la red, el DNS o la VPN."
	case errors.Is(err, http.ErrSchemeMismatch):
		return "\nAhí se habla http y no https: escribe la dirección con http:// delante."
	case errors.As(err, &certificado):
		return "\nSu certificado no se acepta: comprueba la dirección y la fecha y hora de este equipo. Si la instalación usa una autoridad propia, " +
			"pide su certificado a quien la administra y añádelo a los de este equipo, o indica su archivo en la variable SSL_CERT_FILE."
	case errors.As(err, &red) && red.Timeout():
		return "\nNo contestó a tiempo: comprueba la red o la VPN y que la instalación esté en marcha. Si ibas a escribir algo, mira si llegó antes de repetir."
	}
	return "\nComprueba la red o la VPN, que la dirección sea la de tu jighub y que la instalación esté en marcha."
}

// dudaDeEscritura avisa de que una escritura que se quedó sin respuesta pudo aplicarse. Sin conexión (nombre, certificado o
// marcado) no llegó a salir.
func dudaDeEscritura(metodo string, err error) string {
	if metodo == http.MethodGet || metodo == http.MethodHead || sinEnviar(err) {
		return ""
	}
	return "\nNo se sabe si llegó a aplicarse: compruébalo antes de repetirlo."
}

// errorAPI traduce una respuesta que no es 2xx a un mensaje y un código de salida.
func errorAPI(r *respuesta) *falla {
	var env struct {
		Error struct {
			Code      string          `json:"code"`
			Message   string          `json:"message"`
			RequestID string          `json:"request_id"`
			Details   json.RawMessage `json:"details"`
			Applied   string          `json:"applied"`
			Retry     *averia.Retry   `json:"retry"`
		} `json:"error"`
	}
	f := &falla{salida: salidaDe(r.estado), estado: r.estado}
	if json.Unmarshal(r.datos, &env) == nil && (env.Error.Code != "" || env.Error.Message != "") {
		f.json = r.datos
		var datos []string
		if env.Error.Code != "" {
			datos = append(datos, linea(env.Error.Code))
		}
		if env.Error.RequestID != "" {
			datos = append(datos, "petición "+linea(env.Error.RequestID))
		}
		f.msg = linea(env.Error.Message)
		if len(datos) > 0 {
			f.msg += " (" + strings.Join(datos, ", ") + ")"
		}
		switch env.Error.Code {
		case "version_changed":
			// También lo contesta la wiki, que dice lo suyo (conflictoPagina): solo la propuesta manda `version`.
			var d struct {
				Version int `json:"version"`
			}
			if json.Unmarshal(env.Error.Details, &d) == nil && d.Version > 0 {
				f.msg += fmt.Sprintf("\nAhora va por la versión %d. Con jh: mírala con «propuesta diff» y, si te vale, repite con --version %d.", d.Version, d.Version)
			}
		case "text_changed":
			f.msg += "\nLéelo otra vez («ver») y repite con el --visto de ahora."
		case "invalid_agent":
			f.msg += "\nCon jh: --agente NOMBRE."
		case "needs_update":
			f.msg += "\nLa propuesta ya no entra limpia: hay que subir una versión sobre la punta de ahora (mírala con --json)."
		}
		f.msg += pistaDeMarca(env.Error.Details) // confirmar.go
		if nota := campoerr.Nota(env.Error.Message, env.Error.Details); nota != "" {
			f.msg += "\n" + linea(nota)
		}
	} else {
		texto := []rune(linea(string(r.datos)))
		if len(texto) > 200 {
			texto = texto[:200]
		}
		f.msg = fmt.Sprintf("El servidor contestó %d. %s", r.estado, string(texto))
		// Es lo que pone un proxy mientras jighub se actualiza o reinicia: se dice en claro y sin su página.
		if r.estado == http.StatusBadGateway || r.estado == http.StatusServiceUnavailable {
			f.msg = fmt.Sprintf("El servidor no contesta (%d): puede que se esté actualizando o reiniciando. Vuelve a probar en un momento.", r.estado)
		}
		// Un proxy delante de jighub: no dice qué pasó con lo que se iba a escribir.
		if r.estado >= http.StatusInternalServerError && r.metodo != "" && r.metodo != http.MethodGet && r.metodo != http.MethodHead {
			f.msg += "\nNo se sabe si llegó a aplicarse: compruébalo antes de repetirlo."
		}
	}
	// Un fallo de jighub dice si pudo quedar hecho y si se puede repetir; cuándo, lo dice abajo Retry-After si vino.
	repetir := true
	if r.estado >= http.StatusInternalServerError && env.Error.Retry != nil {
		dicho := *env.Error.Retry
		repetir = dicho.Safe
		if r.cab.Get("Retry-After") != "" {
			dicho.AfterSeconds = 0
		}
		if nota := averia.Nota(env.Error.Applied, &dicho); nota != "" {
			f.msg += "\n" + linea(nota)
		}
	}
	// Con el agente en pausa el token sigue siendo bueno: no hay que entrar otra vez ni pedir otro.
	if r.estado == http.StatusUnauthorized && env.Error.Code != "agent_paused" {
		f.msg += "\nVuelve a entrar: «" + terminalid.Nombre + " entrar <dirección>»; un agente, con su token por una tubería: «" +
			terminalid.Nombre + " entrar <dirección> --con-token < archivo» (si lo pasa por " + variableToken + ", pon ahí el nuevo)."
	}
	if s, err := strconv.Atoi(r.cab.Get("Retry-After")); err == nil && s > 0 && repetir {
		f.espera = s
		f.msg += fmt.Sprintf("\nEspera %d s y vuelve a probar.", s)
	}
	return f
}

func salidaDe(estado int) int {
	switch {
	case estado == http.StatusUnauthorized:
		return salidaSesion
	case estado == http.StatusForbidden:
		return salidaPermiso
	case estado == http.StatusNotFound || estado == http.StatusGone:
		return salidaNoExiste
	case estado == http.StatusConflict:
		return salidaChoque
	case estado == http.StatusBadRequest || estado == http.StatusPaymentRequired || estado == http.StatusRequestEntityTooLarge ||
		estado == http.StatusUnsupportedMediaType || estado == http.StatusUnprocessableEntity:
		return salidaRechazo
	case estado == http.StatusTooManyRequests || estado >= 500:
		return salidaServidor
	}
	return salidaOtro
}
