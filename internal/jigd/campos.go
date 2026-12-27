package jigd

import (
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Lo que jig dice con una frase va también en un campo, y jighub decide por el campo: las frases son para leer y pueden cambiar
// de idioma (docs/PROTOCOLO.md de jig, «Datos junto a los textos»). La 313 solo da la frase: `campos313` es el único sitio que
// las mira, y se borra al dejar de entenderse con ella.

// Los `note_code` de un archivo sin diff.
const (
	NoteEmptyDir    = "empty_dir"
	NoteBinary      = "binary"
	NoteTooLarge    = "too_large"
	NoteModeOnly    = "mode_only"
	NoteNoDiff      = "no_diff"
	NoteSymlink     = "symlink"
	NoteUnavailable = "unavailable"
)

// SameContent dice que el contenido no cambió: solo el permiso de ejecución, o nada.
func (f FileDiff) SameContent() bool { return f.NoteCode == NoteModeOnly || f.NoteCode == NoteNoDiff }

// Los `said_code` de un cambio retenido.
const (
	SaidConfigOnly      = "config_only"
	SaidNotConfirmed    = "not_confirmed"
	SaidSameResponsible = "same_responsible"
)

// Says dice si jig dio ese motivo.
func (h Held) Says(code string) bool {
	if h.SaidCode == nil {
		return slices.ContainsFunc(h.Said, func(line string) bool { return said313(line) == code })
	}
	return slices.ContainsFunc(h.SaidCode, func(c *string) bool { return c != nil && *c == code })
}

// Los `details.reason` que jighub mira en más de un sitio o que la 313 no daba.
const (
	ReasonUnknownOp       = "unknown_op"
	ReasonMissingArgument = "missing_argument"
	ReasonExists          = "exists"
	ReasonFixed           = "fixed"
	ReasonProtected       = "protected"
	ReasonInvalidConfig   = "invalid_config"
	ReasonShuttingDown    = "shutting_down"
)

type errorDetails struct {
	Reason   string `json:"reason"`
	Argument string `json:"argument"` // missing_argument
	Why      string `json:"why"`      // invalid_config
}

func (e *Error) details() errorDetails {
	var d errorDetails
	_ = json.Unmarshal(e.Details, &d) // sin detalles legibles cuenta como sin motivo
	if d.Reason == "" {
		return error313(e)
	}
	return d
}

// Reason es el motivo del rechazo (`details.reason`); vacío si jig no lo da.
func (e *Error) Reason() string { return e.details().Reason }

// Sizes313 son el tamaño y el tope de un archivo que no entra por grande, según la frase de la 313. Con un jig posterior van en
// `bytes` y `max_bytes`.
func Sizes313(why string) (size, limit int64, ok bool) {
	m := tooBig313.FindStringSubmatch(why)
	if m == nil {
		return 0, 0, false
	}
	size, err1 := strconv.ParseInt(m[1], 10, 64)
	limit, err2 := strconv.ParseInt(m[2], 10, 64)
	return size, limit, err1 == nil && err2 == nil
}

var tooBig313 = regexp.MustCompile(`^ocupa (\d+) bytes y el tope es (\d+) `)

func note313(note string) string {
	switch {
	case note == "carpeta vacía":
		return NoteEmptyDir
	case note == "archivo binario":
		return NoteBinary
	case note == "archivo demasiado grande para mostrar su diff":
		return NoteTooLarge
	case strings.HasPrefix(note, "sin diferencias"):
		return NoteNoDiff
	}
	return ""
}

func said313(line string) string {
	switch {
	case strings.Contains(line, "solo cambia jig.toml"):
		return SaidConfigOnly
	case strings.Contains(line, "no lo confirma"):
		return SaidNotConfirmed
	case strings.Contains(line, "comparten responsable"):
		return SaidSameResponsible
	}
	return ""
}

func error313(e *Error) errorDetails {
	const badConfig, missing = "el cambio a jig.toml no se acepta: ", "falta el argumento '"
	switch e.Code {
	case "InvalidArgument":
		if strings.HasPrefix(e.Message, "operación desconocida") {
			return errorDetails{Reason: ReasonUnknownOp}
		}
		if arg, ok := strings.CutPrefix(e.Message, missing); ok {
			return errorDetails{Reason: ReasonMissingArgument, Argument: strings.TrimSuffix(arg, "'")}
		}
		if _, why, ok := strings.Cut(e.Message, badConfig); ok {
			return errorDetails{Reason: ReasonInvalidConfig, Why: why}
		}
	case "Conflict": // de los marcadores
		switch {
		case strings.Contains(e.Message, "protegido"):
			return errorDetails{Reason: ReasonProtected}
		case strings.Contains(e.Message, "ya existe"):
			return errorDetails{Reason: ReasonExists}
		case strings.Contains(e.Message, "no se mueve"):
			return errorDetails{Reason: ReasonFixed}
		}
	}
	return errorDetails{}
}
