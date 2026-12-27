// Package idioma es el idioma en que jighub le habla a cada persona: quién lo decide, los textos con sus dos versiones y cómo
// se escriben las cifras y las fechas. Los textos están en internal/textos como valores de Go: si a uno le falta un idioma, no
// compila. Lo que escribe la gente no pasa por aquí.
//
// Manda, por este orden: lo que la persona eligió en su cuenta, lo que eligió en este navegador (cookie), lo que pide el
// navegador (Accept-Language) y, si nada dice, inglés.
package idioma

import (
	"context"
	"strconv"
	"strings"
	"sync/atomic"
)

// Lengua es uno de los idiomas en que jighub está completo.
type Lengua string

const (
	EN Lengua = "en"
	ES Lengua = "es"
)

// Cookie guarda la elección de este navegador, para quien no tiene cuenta.
const Cookie = "jighub_idioma"

// Leer dice si s es un idioma de jighub.
func Leer(s string) (Lengua, bool) {
	switch Lengua(s) {
	case EN:
		return EN, true
	case ES:
		return ES, true
	}
	return "", false
}

var porOmision atomic.Value

// PorOmision es el idioma de quien no dice cuál quiere, y el de lo que se escribe sin saber para quién: inglés.
func PorOmision() Lengua {
	if l, ok := porOmision.Load().(Lengua); ok {
		return l
	}
	return EN
}

// FijarPorOmision lo cambia. Es para las pruebas que comparan textos en español (en su TestMain); el servidor no la llama.
func FijarPorOmision(l Lengua) { porOmision.Store(l) }

type clave struct{}

// eleccion es el idioma de una petición. La cuenta se conoce más tarde que el navegador y puede leerse desde varias
// goroutines, por eso es atómica.
type eleccion struct {
	cuenta atomic.Pointer[Lengua]
	resto  Lengua
}

func (e *eleccion) lengua() Lengua {
	if c := e.cuenta.Load(); c != nil {
		return *c
	}
	return e.resto
}

// ConPeticion prepara el contexto de una petición con lo que se sabe sin mirar la cuenta.
func ConPeticion(ctx context.Context, navegador Lengua) context.Context {
	return context.WithValue(ctx, clave{}, &eleccion{resto: navegador})
}

var (
	cuentaEN = EN
	cuentaES = ES
)

// DeLaCuenta anota lo que la persona de esta petición eligió en su cuenta; vacío (no ha elegido) no cambia nada.
func DeLaCuenta(ctx context.Context, s string) {
	e, ok := ctx.Value(clave{}).(*eleccion)
	if !ok {
		return
	}
	switch Lengua(s) {
	case EN:
		e.cuenta.Store(&cuentaEN)
	case ES:
		e.cuenta.Store(&cuentaES)
	}
}

// Con fija el idioma, para lo que se escribe fuera de una petición: el correo o el aviso de una persona. Vacío deja el de
// omisión.
func Con(ctx context.Context, s string) context.Context {
	l, ok := Leer(s)
	if !ok {
		l = PorOmision()
	}
	return ConPeticion(ctx, l)
}

// Actual es el idioma en que hay que escribir.
func Actual(ctx context.Context) Lengua {
	if e, ok := ctx.Value(clave{}).(*eleccion); ok {
		return e.lengua()
	}
	return PorOmision()
}

// DeLaPeticion es Actual cuando ctx viene de una petición; fuera de una no hay nadie mirando y no hay idioma que guardar.
func DeLaPeticion(ctx context.Context) (Lengua, bool) {
	e, ok := ctx.Value(clave{}).(*eleccion)
	if !ok {
		return "", false
	}
	return e.lengua(), true
}

// DelNavegador elige entre la cookie y la cabecera Accept-Language.
func DelNavegador(cookie, accept string) Lengua {
	if l, ok := Leer(cookie); ok {
		return l
	}
	mejor, peso := PorOmision(), 0.0
	for accept != "" {
		var parte string
		parte, accept, _ = strings.Cut(accept, ",")
		etiqueta, q, conPeso := strings.Cut(parte, ";")
		etiqueta, _, _ = strings.Cut(strings.TrimSpace(etiqueta), "-")
		l, ok := Leer(strings.ToLower(etiqueta))
		if !ok {
			continue
		}
		p := 1.0
		if conPeso {
			n, err := strconv.ParseFloat(strings.TrimPrefix(strings.TrimSpace(q), "q="), 64)
			if err != nil {
				continue
			}
			p = n
		}
		if p > peso {
			mejor, peso = l, p
		}
	}
	return mejor
}
