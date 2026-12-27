package terminal

// Lo que `jh` repite solo cuando el servidor se está actualizando o reiniciando, o pide volver en un momento. Está aquí y en
// ningún otro sitio: lo usan las peticiones (red.go), las bajadas, las subidas y el puente de «jh mcp».
//
// Una escritura que el servidor pudo haber aplicado no se repite. Se repite solo si no se llegó a conectar, si la respuesta
// dice que no se hizo (`error.applied` = "no") o si es una creación que la API reconoce por su Idempotency-Key.

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"jighub/internal/averia"
)

const (
	topeAguante  = 30 * time.Second // lo que se espera, en total, a que el servidor vuelva
	pausaPrimera = time.Second      // la siguiente dobla, hasta pausaMayor
	pausaMayor   = 8 * time.Second
	vecesEspera  = 2                // repeticiones ante un 429
	esperaMaxima = 30 * time.Second // una más larga no se espera sola: se dice cuánto y se falla
	esperaCupo   = 65 * time.Second // ante un límite de peticiones, que cuenta por minuto, se espera la ventana entera
)

const sigueSinContestar = "El servidor sigue sin contestar: puede que se esté actualizando o reiniciando. Vuelve a probar en un momento."

// clase dice cuándo se puede repetir un envío.
type clase int

const (
	claseEscritura clase = iota // solo si consta que no se hizo
	claseLectura
	claseConClave // creación con Idempotency-Key: la API no la hace dos veces
	claseSubida   // el cuerpo no se puede volver a leer: solo si no se llegó a conectar
	claseAcceso   // /oauth/: solo ante un límite de peticiones
)

type claveReintentos struct{}

// reintentos es con qué se repite. Sin él en el contexto, o sin pausa, no se repite nada.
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

// causaDeRed es el fallo de red de un envío que se quedó sin respuesta entera; nil si no fue la red.
func causaDeRed(err error) error {
	var f *falla
	if errors.As(err, &f) {
		return f.causa
	}
	return nil
}

// sinEnviar dice que la petición no llegó a salir: no se pudo resolver el nombre, aceptar el certificado o conectar.
func sinEnviar(err error) bool {
	var nombre *net.DNSError
	var certificado *tls.CertificateVerificationError
	var op *net.OpError
	return errors.As(err, &nombre) || errors.As(err, &certificado) || (errors.As(err, &op) && (op.Op == "dial" || op.Op == "proxyconnect"))
}

// comoUnReinicio distingue una conexión negada o cortada de un nombre que no existe o de un plazo que venció.
func comoUnReinicio(err error) bool {
	var nombre *net.DNSError
	var red net.Error
	return !errors.As(err, &nombre) && (!errors.As(err, &red) || !red.Timeout())
}

// noSeHizo lee `error.applied`, `error.retry` y el código de un 502 o un 503.
func noSeHizo(datos []byte) (consta, inseguro, sinPlazo bool) {
	var env struct {
		Error struct {
			Code    string        `json:"code"`
			Applied string        `json:"applied"`
			Retry   *averia.Retry `json:"retry"`
		} `json:"error"`
	}
	if json.Unmarshal(datos, &env) != nil {
		return false, false, false // un proxy: no dice qué pasó
	}
	return env.Error.Applied == averia.No, env.Error.Retry != nil && !env.Error.Retry.Safe,
		env.Error.Code == "disk_full" || env.Error.Code == "installation_full"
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

// pideEsperar dice si la respuesta es un «vuelve en un momento» y cuánto pide; porque «» si no lo es. Un 502 o un 503 puede
// no pedir nada.
func pideEsperar(r *respuesta, sin429 bool) (pedida time.Duration, porque string) {
	s, err := strconv.Atoi(r.cab.Get("Retry-After"))
	if err == nil && s > 0 {
		pedida = time.Duration(min(s, 1<<20)) * time.Second
	}
	switch {
	case r.estado == http.StatusTooManyRequests && !sin429:
		maxima := esperaMaxima
		if alPortero(r.datos) {
			maxima = esperaCupo
		}
		if pedida > 0 && pedida <= maxima {
			return pedida, "El servidor pide ir más despacio"
		}
	case r.estado == http.StatusBadGateway || r.estado == http.StatusServiceUnavailable:
		if _, inseguro, sinPlazo := noSeHizo(r.datos); !inseguro && !sinPlazo {
			return pedida, "El servidor no puede atender ahora"
		}
	case r.estado == http.StatusConflict && codigoDe(r.datos) == "request_in_progress":
		if pedida > 0 {
			return pedida, "Ese envío todavía se está atendiendo"
		}
	}
	return 0, ""
}

// aclara dice si la respuesta cuenta qué pasó con un envío anterior que se quedó sin contestar.
func aclara(r *respuesta, err error) bool {
	return err == nil && r.estado != http.StatusUnauthorized && r.estado != http.StatusTooManyRequests && r.estado < 500 &&
		codigoDe(r.datos) != "request_in_progress"
}

// aguantar manda con `intento` hasta que sale, hasta que repetir deja de ser seguro o hasta el tope. `intento` devuelve una
// respuesta, del estado que sea, o un fallo que, si fue de la red, lleva su causa.
func aguantar(ctx context.Context, c clase, intento func() (*respuesta, error)) (*respuesta, error) {
	con := reintentosDe(ctx)
	var (
		inicio, primero = time.Now(), time.Time{}
		esperado        time.Duration
		pausa           = pausaPrimera
		frenos, sueltos int
		duda            *respuesta // el primer envío que pudo aplicarse sin decirlo
		errDuda         error
		hayDuda, caido  bool
	)
	fin := func(r *respuesta, err error) (*respuesta, error) {
		// Tras un corte no se sabe qué hizo aquel envío: si lo último tampoco lo aclara, se cuenta el corte.
		if hayDuda && c == claseConClave && !aclara(r, err) {
			r, err = duda, errDuda
		}
		var f *falla
		if esperado > 0 && caido && errors.As(err, &f) {
			otra := *f
			otra.msg += "\n" + sigueSinContestar
			err = &otra
		}
		return r, err
	}
	for {
		r, err := intento()
		if con.dormir == nil {
			return r, err
		}
		var pedida time.Duration
		var porque string
		if err != nil {
			causa := causaDeRed(err)
			var certificado *tls.CertificateVerificationError
			if causa == nil || ctx.Err() != nil || errors.As(causa, &certificado) || c == claseAcceso {
				return fin(r, err)
			}
			enviado := !sinEnviar(causa)
			if enviado && !hayDuda {
				errDuda, hayDuda = err, true
			}
			repetible := c == claseLectura || c == claseConClave
			switch {
			case enviado && !repetible:
				return fin(r, err)
			case comoUnReinicio(causa):
				caido = true
			case !repetible || sueltos > 0: // un nombre o un plazo: una vez, y solo lo que se puede repetir
				return fin(r, err)
			default:
				sueltos++
			}
			porque = "Falló la red"
		} else {
			pedida, porque = pideEsperar(r, con.sin429)
			caido = r.estado == http.StatusBadGateway || r.estado == http.StatusServiceUnavailable
			consta, _, _ := noSeHizo(r.datos)
			if caido && !consta && !hayDuda {
				duda, errDuda, hayDuda = r, nil, true
			}
			switch {
			case porque == "":
				return fin(r, nil)
			case r.estado == http.StatusTooManyRequests: // tiene su propia cuenta: no gasta del tope
				if c == claseSubida || (c != claseLectura && c != claseConClave && !alPortero(r.datos)) || frenos >= vecesEspera {
					return fin(r, nil)
				}
				frenos++
				if err := avisarYEsperar(ctx, con, porque, pedida); err != nil {
					return nil, err
				}
				continue
			case c == claseAcceso || c == claseSubida || (c == claseEscritura && !(caido && consta)):
				return fin(r, nil)
			}
		}
		if primero.IsZero() {
			primero = time.Now()
		}
		// Con clave, el tope cuenta desde el primer envío: el servidor guarda la clave de uno a medias un minuto por lo menos.
		desde := primero
		if c == claseConClave {
			desde = inicio
		}
		queda := topeAguante - max(esperado, time.Since(desde))
		if queda < time.Second || pedida > queda {
			return fin(r, err)
		}
		espera := min(max(pausa, pedida), queda)
		pausa = min(2*pausa, pausaMayor)
		esperado += espera
		if err := avisarYEsperar(ctx, con, porque, espera); err != nil {
			return nil, err
		}
	}
}

func avisarYEsperar(ctx context.Context, con reintentos, porque string, espera time.Duration) error {
	fmt.Fprintf(con.aviso, "%s: se repite en %d s.\n", porque, int((espera+time.Second-1)/time.Second))
	return con.dormir(ctx, espera)
}

// mandar es cliente.Do con el mismo aguante, para lo que no cabe en memoria. Con un estado bueno devuelve la respuesta por
// leer en `abierta`; con uno de fallo, sus primeros bytes en `datos` y otra vez en el cuerpo. `dice` es el mensaje si se corta.
func mandar(ctx context.Context, cliente *http.Client, c clase, req *http.Request, dice string) (*respuesta, error) {
	return aguantar(ctx, c, func() (*respuesta, error) {
		res, err := cliente.Do(req.Clone(req.Context()))
		if err != nil {
			msg := dice
			if c == claseSubida && sinEnviar(err) {
				msg = fmt.Sprintf("No se pudo hablar con %s.", req.URL.Scheme+"://"+req.URL.Host) + pistaRed(err)
			}
			return nil, &falla{salida: salidaServidor, msg: strings.TrimSpace(msg), causa: err}
		}
		r := &respuesta{estado: res.StatusCode, cab: res.Header, metodo: req.Method, abierta: res}
		if res.StatusCode >= http.StatusMultipleChoices {
			r.datos, _ = io.ReadAll(io.LimitReader(res.Body, 64<<10))
			_ = res.Body.Close()
			res.Body = io.NopCloser(bytes.NewReader(r.datos))
		}
		return r, nil
	})
}
