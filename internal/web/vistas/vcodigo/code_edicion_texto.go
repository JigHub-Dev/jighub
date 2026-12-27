package vcodigo

import (
	"bytes"
	"context"
	"strconv"
	"strings"
	"unicode/utf8"

	"jighub/internal/escritura"
	"jighub/internal/idioma"
	"jighub/internal/textos"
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

var MsgEditTooBig = textos.CodigoEditarPesaDemasiado.En(idioma.ES)

// editableText dice por qué un contenido no se puede editar como texto; vacío si sí. En español.
func EditableText(b []byte) string { return EditableTextIn(idioma.Con(context.Background(), "es"), b) }

// EditableTextIn es EditableText en el idioma de ctx.
func EditableTextIn(ctx context.Context, b []byte) string {
	switch {
	case len(b) > MaxEditBytes:
		return textos.CodigoEditarPesaDemasiado.T(ctx)
	case bytes.IndexByte(b, 0) >= 0 || !utf8.Valid(b):
		return textos.CodigoEditarBinario.T(ctx)
	}
	return ""
}

// checkEditPath es la regla de rutas de internal/escritura, la misma de la API.
func CheckEditPath(raw string) (string, error) { return escritura.CheckPath(raw) }
