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

func esLocal(host string) bool { return host == "localhost" || host == "127.0.0.1" || host == "::1" }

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
}

// Lo que se repite solo: una lectura ante un corte de red o un «vuelve en un momento», y una creación que la API reconoce por
// su Idempotency-Key. Ninguna otra escritura se repite.
const (
	vecesEspera  = 2                // repeticiones ante un 429, un 503 o un envío que aún se atiende
	esperaMaxima = 30 * time.Second // una más larga no se espera sola: se dice cuánto y se falla
	esperaCupo   = 65 * time.Second // ante un límite de peticiones, que cuenta por minuto, se espera la ventana entera
	pausaCorte   = time.Second      // antes de la única repetición tras un fallo de red
)

type claveReintentos struct{}

// reintentos es con qué repite `pedir`. Sin él en el contexto, o sin pausa, no se repite nada.
type reintentos struct {
	dormir func(context.Context, time.Duration) error
	aviso  io.Writer
	sin429 bool // quien pide ya espera por su cuenta ante un 429
}

func conReintentos(ctx context.Context, r reintentos) context.Context {
	return context.WithValue(ctx, claveReintentos{}, r)
}

func reintentosDe(ctx context.Context) reintentos {
	r, _ := ctx.Value(claveReintentos{}).(reintentos)
	return r
}

// sinReintentos es para quien ya repite a su ritmo («esperar») o no puede tardar (el aviso de versión).
func sinReintentos(ctx context.Context) context.Context { return conReintentos(ctx, reintentos{}) }

// sinEsperar429 deja el 429 a quien pide («api --paginar»).
func sinEsperar429(ctx context.Context) context.Context {
	r := reintentosDe(ctx)
	r.sin429 = true
	return conReintentos(ctx, r)
}

// creaciones son los POST que crean algo y que la API deja repetir con la misma Idempotency-Key sin duplicarlo
// (internal/api/idempotencia.go; commits la trata por su cuenta). Van sin «/api/v1/»; «*» es un trozo. Una que falte aquí
// solo se queda sin repetir: no se añade ninguna de las que no usan la clave (subidas de archivos, rotar el token).
// Los tres SDK llevan la misma lista; cmd/sdkgen/creaciones_test.go comprueba que coinciden y que no falta ningún 201.
var creaciones = []string{
	"collections",
	"fragments",
	"fragments/*/comments",
	"fragments/*/copy",
	"orgs",
	"orgs/*/autolinks",
	"orgs/*/boards",
	"orgs/*/boards/*/copy",
	"orgs/*/boards/*/fields",
	"orgs/*/boards/*/fields/*/iterations",
	"orgs/*/boards/*/fields/*/options",
	"orgs/*/boards/*/items",
	"orgs/*/boards/*/items/*/convert",
	"orgs/*/boards/*/my-views",
	"orgs/*/boards/*/status-updates",
	"orgs/*/boards/*/views",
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

// codigoDe es el `error.code` de una respuesta; «» si no lo trae.
func codigoDe(datos []byte) string {
	var env struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(datos, &env)
	return env.Error.Code
}

// aCiegasNo dice que la respuesta avisa de que repetir esa escritura puede duplicarla.
func aCiegasNo(datos []byte) bool {
	var env struct {
		Error struct {
			Retry *averia.Retry `json:"retry"`
		} `json:"error"`
	}
	return json.Unmarshal(datos, &env) == nil && env.Error.Retry != nil && !env.Error.Retry.Safe
}

// alPortero dice si un 429 es de un límite de peticiones (`details.scope`): el servidor lo niega antes de atender, así que
// no hizo nada y se puede repetir cualquier petición.
func alPortero(datos []byte) bool {
	var env struct {
		Error struct {
			Details struct {
				Scope     string `json:"scope"`
				PerMinute int    `json:"limit_per_minute"`
			} `json:"details"`
		} `json:"error"`
	}
	return json.Unmarshal(datos, &env) == nil && env.Error.Details.Scope != "" && env.Error.Details.PerMinute > 0
}

// pideEsperar dice cuánto y por qué si la respuesta es un «vuelve en un momento» que se puede esperar solo; si no, «».
func pideEsperar(r *respuesta, sin429 bool) (time.Duration, string) {
	var porque string
	switch {
	case r.estado == http.StatusTooManyRequests && !sin429:
		porque = "El servidor pide ir más despacio"
	case r.estado == http.StatusServiceUnavailable && !aCiegasNo(r.datos):
		porque = "El servidor no puede atender ahora"
	case r.estado == http.StatusConflict && codigoDe(r.datos) == "request_in_progress":
		porque = "Ese envío todavía se está atendiendo"
	default:
		return 0, ""
	}
	s, err := strconv.Atoi(r.cab.Get("Retry-After"))
	maxima := esperaMaxima
	if r.estado == http.StatusTooManyRequests && alPortero(r.datos) {
		maxima = esperaCupo
	}
	if err != nil || s <= 0 || s > int(maxima/time.Second) {
		return 0, ""
	}
	return time.Duration(s) * time.Second, porque
}

// pedir hace una petición a `base` + ruta. La ruta empieza por «/» y sus partes llegan ya escapadas. El cuerpo va en memoria,
// así que se puede volver a mandar. Un GET, o una creación con la sesión, se repite ante un corte o una espera corta.
func pedir(ctx context.Context, rt http.RoundTripper, base, metodo, ruta string, q url.Values, cuerpo []byte, cab map[string]string) (*respuesta, error) {
	con := reintentosDe(ctx)
	repetible := con.dormir != nil && metodo == http.MethodGet
	if con.dormir != nil && metodo == http.MethodPost && cab["Authorization"] != "" && esCreacion(ruta) {
		repetible = true
		if cab["Idempotency-Key"] == "" { // la de quien llama manda
			cab = maps.Clone(cab)
			cab["Idempotency-Key"] = rand.Text()
		}
	}
	var corte error // el primer envío no tuvo respuesta
	for esperas := 0; ; {
		r, seCorto, err := pedirUnaVez(ctx, rt, base, metodo, ruta, q, cuerpo, cab)
		frenada := err == nil && con.dormir != nil && !con.sin429 && r.estado == http.StatusTooManyRequests && alPortero(r.datos)
		if !repetible && !frenada {
			return r, err
		}
		var espera time.Duration
		var porque string
		if err != nil {
			if !seCorto || corte != nil {
				return nil, err
			}
			corte, espera, porque = err, pausaCorte, "Falló la red"
		} else {
			espera, porque = pideEsperar(r, con.sin429)
			if porque == "" || esperas >= vecesEspera {
				// Tras un corte no se sabe qué hizo el primer envío: si el segundo tampoco lo aclara, se cuenta el corte.
				if corte != nil && metodo == http.MethodPost && (r.estado == http.StatusUnauthorized || r.estado == http.StatusTooManyRequests ||
					r.estado >= 500 || codigoDe(r.datos) == "request_in_progress") {
					return nil, corte
				}
				return r, nil
			}
			esperas++
		}
		fmt.Fprintf(con.aviso, "%s: se repite en %d s.\n", porque, int(espera/time.Second))
		if err := con.dormir(ctx, espera); err != nil {
			return nil, err
		}
	}
}

// pedirUnaVez es un solo envío. seCorto: falló la red y repetirlo puede salir bien.
func pedirUnaVez(ctx context.Context, rt http.RoundTripper, base, metodo, ruta string, q url.Values, cuerpo []byte, cab map[string]string) (_ *respuesta, seCorto bool, _ error) {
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
		return nil, false, fallo(salidaOtro, "No se pudo armar la petición a ese servidor.")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", agenteHTTP())
	for k, v := range cab {
		req.Header.Set(k, v)
	}
	res, err := clienteHTTP(base, rt).Do(req)
	if err != nil {
		var certificado *tls.CertificateVerificationError
		seCorto = ctx.Err() == nil && !errors.As(err, &certificado)
		var red *url.Error
		if errors.As(err, &red) {
			err = red.Err // sin la dirección entera: la búsqueda que lleve no hace falta en un registro
		}
		return nil, seCorto, fallo(salidaServidor, fmt.Sprintf("No se pudo hablar con %s: %v", base, err)+pistaRed(err)+dudaDeEscritura(metodo, err))
	}
	defer res.Body.Close()
	datos, err := io.ReadAll(io.LimitReader(res.Body, maxRespuesta+1))
	if err != nil {
		return nil, ctx.Err() == nil, fallo(salidaServidor, "La respuesta del servidor se cortó."+dudaDeEscritura(metodo, err))
	}
	if len(datos) > maxRespuesta {
		return nil, false, fallo(salidaServidor, "La respuesta del servidor pasa de 16 MiB: pide una página más corta o un solo archivo.")
	}
	if res.StatusCode >= 300 && res.StatusCode < 400 && res.StatusCode != http.StatusNotModified {
		return nil, false, fallo(salidaServidor, "El servidor quiso mandarte a otra dirección y no se sigue. Comprueba la dirección con la que entraste.")
	}
	return &respuesta{estado: res.StatusCode, datos: datos, cab: res.Header, metodo: metodo}, false, nil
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
	var nombre *net.DNSError
	var certificado *tls.CertificateVerificationError
	var op *net.OpError
	if metodo == http.MethodGet || metodo == http.MethodHead || errors.As(err, &nombre) || errors.As(err, &certificado) ||
		(errors.As(err, &op) && op.Op == "dial") {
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
				f.msg += "\nLa propuesta cambió desde la versión que dijiste. Mírala otra vez y repite con la de ahora."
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
