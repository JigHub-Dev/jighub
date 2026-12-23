package vbase

import (
	"strings"
)

// toLF lleva todos los saltos de línea a «\n»: es lo que el editor enseña y lo que se compara.
func ToLF(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

// DiffLine es una línea del diff unificado de `udiff.Make`: Kind es «h» (encabezado de tramo), «+», «-», «␠» (contexto) o «\» (aviso de final).
type DiffLine struct {
	Kind byte
	Text string
}

func (l DiffLine) Class() string {
	switch l.Kind {
	case '+':
		return "ed-l ed-add"
	case '-':
		return "ed-l ed-del"
	case 'h':
		return "ed-l ed-hunk"
	case '\\':
		return "ed-l ed-fin"
	}
	return "ed-l"
}

// Sign es el signo que se pinta delante de la línea (no depende del color).
func (l DiffLine) Sign() string {
	switch l.Kind {
	case '+', '-':
		return string(l.Kind)
	case ' ':
		return " "
	}
	return ""
}
