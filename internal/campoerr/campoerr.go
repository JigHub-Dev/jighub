// Package campoerr dice qué campo de una petición no vale y qué se admite, para que un programa corrija sin adivinar. El dominio
// lo cuelga de su error (Con), la API lo pone en `error.details` y `jh` y MCP lo escriben detrás del mensaje (Nota).
package campoerr

import (
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// Dato es `error.details` de un dato que no vale: solo lo que se sabe. Nunca lleva lo que llegó.
type Dato struct {
	Field    string   `json:"field"`
	Expected string   `json:"expected,omitempty"`
	Allowed  []string `json:"allowed,omitempty"`
	Min      int      `json:"min,omitempty"`
	Max      int      `json:"max,omitempty"`
}

type conDato struct {
	err  error
	dato Dato
}

func (e *conDato) Error() string { return e.err.Error() }

func (e *conDato) Unwrap() error { return e.err }

// Con cuelga d de err sin cambiar su texto: errors.Is y errors.As siguen viendo err.
func Con(err error, d Dato) error {
	if err == nil {
		return nil
	}
	return &conDato{err: err, dato: d}
}

// De devuelve el dato colgado de err.
func De(err error) (Dato, bool) {
	var e *conDato
	if errors.As(err, &e) {
		return e.dato, true
	}
	return Dato{}, false
}

// Nota es la línea que se añade a msg para quien solo lee el texto; «» si detalles no trae campo o msg ya lo nombra.
func Nota(msg string, detalles json.RawMessage) string {
	var d Dato
	if len(detalles) == 0 || json.Unmarshal(detalles, &d) != nil || d.Field == "" || nombra(msg, d.Field) {
		return ""
	}
	var admite []string
	if d.Expected != "" {
		admite = append(admite, d.Expected)
	}
	if len(d.Allowed) > 0 {
		admite = append(admite, strings.Join(d.Allowed, ", "))
	}
	if d.Min != 0 {
		admite = append(admite, "mínimo "+strconv.Itoa(d.Min)) // idioma: no
	}
	if d.Max != 0 {
		admite = append(admite, "máximo "+strconv.Itoa(d.Max)) // idioma: no
	}
	nota := "Campo: " + d.Field
	if len(admite) > 0 {
		nota += " (admite: " + strings.Join(admite, "; ") + ")"
	}
	// Los valores que se admiten pueden ser nombres que puso otra persona: en una línea y sin lo que no se ve.
	return strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, nota) + "."
}

// nombra dice si msg ya escribe el nombre del campo como palabra.
func nombra(msg, campo string) bool {
	if strings.Contains(msg, "«"+campo+"»") || strings.Contains(msg, "`"+campo+"`") {
		return true
	}
	return slices.Contains(strings.FieldsFunc(msg, func(r rune) bool {
		return r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}), campo)
}
