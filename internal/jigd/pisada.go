package jigd

// El freno de jig a una probable pisada: un `land` que quita casi todo lo que había en un archivo que ya existía (un agente que
// «crea» un archivo cuyo nombre estaba cogido). No entra nada hasta que las rutas se confirmen en `replace`. Un `graft`, un
// `revert` y una subida desde git no lo pasan; un `land` con `dry_run`, sí.

import (
	"encoding/json"
	"errors"
)

// CodeClobber es el código con el que jig niega ese `land`.
const CodeClobber = "Clobber"

// Clobbered es un archivo frenado. Removed y Total cuentan líneas con texto.
type Clobbered struct {
	Path        string `json:"path"`
	Removed     int    `json:"removed"`
	Total       int    `json:"total"`
	KeptPercent int    `json:"kept_percent"`
}

// ClobberOf dice si err es ese freno y en qué archivos. jig nombra como mucho 20: confirmados esos, puede frenar otra vez por
// los demás.
func ClobberOf(err error) ([]Clobbered, bool) {
	var e *Error
	if !errors.As(err, &e) || e.Code != CodeClobber {
		return nil, false
	}
	var d struct {
		Files []Clobbered `json:"files"`
	}
	_ = json.Unmarshal(e.Details, &d)
	return d.Files, true
}
