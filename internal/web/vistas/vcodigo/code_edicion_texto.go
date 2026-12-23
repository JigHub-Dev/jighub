package vcodigo

import (
	"bytes"
	"jighub/internal/escritura"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	MaxEditBytes = 1 << 20           // un archivo editable pesa hasta 1 MiB
	MaxEditPath  = escritura.MaxPath // bytes de una ruta
)

// modeExec dice si el modo de jig («0755») tiene algún bit de ejecución.
func ModeExec(mode string) bool {
	n, err := strconv.ParseUint(strings.TrimSpace(mode), 8, 32)
	return err == nil && n&0o111 != 0
}

const MsgEditTooBig = "El archivo pesa más de 1 MiB: el editor web solo abre archivos de texto de hasta ese tamaño."

// editableText dice por qué un contenido no se puede editar como texto; vacío si sí.
func EditableText(b []byte) string {
	switch {
	case len(b) > MaxEditBytes:
		return MsgEditTooBig
	case bytes.IndexByte(b, 0) >= 0 || !utf8.Valid(b):
		return "Es un archivo binario o no está en UTF-8: el editor web solo abre texto."
	}
	return ""
}

// checkEditPath es la regla de rutas de internal/escritura, la misma de la API.
func CheckEditPath(raw string) (string, error) { return escritura.CheckPath(raw) }
