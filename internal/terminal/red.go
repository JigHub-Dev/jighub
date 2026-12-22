package terminal

// Las peticiones. Hay un solo sitio que arma direcciones y solo habla con el servidor de la sesión: el token no sale hacia
// otro, ni siguiendo una redirección.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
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

// clienteHTTP no sigue redirecciones; hacia esta misma máquina no pasa por ningún proxy.
func clienteHTTP(base string, rt http.RoundTripper) *http.Client {
	if rt == nil {
		t := http.DefaultTransport.(*http.Transport).Clone()
		t.MaxResponseHeaderBytes = maxCabeceras
		if strings.HasPrefix(base, "http://") {
			t.Proxy = nil
		}
		rt = t
	}
	return &http.Client{Transport: rt, Timeout: plazo, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

type respuesta struct {
	estado int
	datos  []byte
	cab    http.Header
}

// pedir hace una petición a `base` + ruta. La ruta empieza por «/» y sus partes llegan ya escapadas.
func pedir(ctx context.Context, rt http.RoundTripper, base, metodo, ruta string, q url.Values, cuerpo []byte, cab map[string]string) (*respuesta, error) {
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
	req.Header.Set("User-Agent", "jighub-terminal")
	for k, v := range cab {
		req.Header.Set(k, v)
	}
	res, err := clienteHTTP(base, rt).Do(req)
	if err != nil {
		var red *url.Error
		if errors.As(err, &red) {
			err = red.Err // sin la dirección entera: la búsqueda que lleve no hace falta en un registro
		}
		return nil, fallo(salidaServidor, fmt.Sprintf("No se pudo hablar con %s: %v", base, err))
	}
	defer res.Body.Close()
	datos, err := io.ReadAll(io.LimitReader(res.Body, maxRespuesta+1))
	if err != nil {
		return nil, fallo(salidaServidor, "La respuesta del servidor se cortó.")
	}
	if len(datos) > maxRespuesta {
		return nil, fallo(salidaServidor, "La respuesta del servidor pasa de 16 MiB: pide una página más corta o un solo archivo.")
	}
	if res.StatusCode >= 300 && res.StatusCode < 400 && res.StatusCode != http.StatusNotModified {
		return nil, fallo(salidaServidor, "El servidor quiso mandarte a otra dirección y no se sigue. Comprueba la dirección con la que entraste.")
	}
	return &respuesta{estado: res.StatusCode, datos: datos, cab: res.Header}, nil
}

// errorAPI traduce una respuesta que no es 2xx a un mensaje y un código de salida.
func errorAPI(r *respuesta) *falla {
	var env struct {
		Error struct {
			Code      string          `json:"code"`
			Message   string          `json:"message"`
			RequestID string          `json:"request_id"`
			Details   json.RawMessage `json:"details"`
		} `json:"error"`
	}
	f := &falla{salida: salidaDe(r.estado)}
	if json.Unmarshal(r.datos, &env) == nil && (env.Error.Code != "" || env.Error.Message != "") {
		f.json = r.datos
		f.msg = linea(env.Error.Message) + " (" + linea(env.Error.Code)
		if env.Error.RequestID != "" {
			f.msg += ", petición " + linea(env.Error.RequestID)
		}
		f.msg += ")"
		switch env.Error.Code {
		case "version_changed":
			f.msg += "\nLa propuesta cambió desde la versión que dijiste. Mírala otra vez y repite con la de ahora."
		case "text_changed":
			f.msg += "\nLéelo otra vez («ver») y repite con el --visto de ahora."
		case "needs_update":
			f.msg += "\nLa propuesta ya no entra limpia: hay que subir una versión sobre la punta de ahora (mírala con --json)."
		}
	} else {
		texto := []rune(linea(string(r.datos)))
		if len(texto) > 200 {
			texto = texto[:200]
		}
		f.msg = fmt.Sprintf("El servidor contestó %d. %s", r.estado, string(texto))
	}
	if s, err := strconv.Atoi(r.cab.Get("Retry-After")); err == nil && s > 0 {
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
