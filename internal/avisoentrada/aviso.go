// Package avisoentrada es el aviso de uso o las condiciones que quien administra la instalación pone en la pantalla de
// entrada. Es texto plano, se guarda en instance_settings y se enseña a cualquiera que llegue, con sesión o sin ella.
package avisoentrada

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/store"
)

// SettingKey es la clave de instance_settings; sin ella, o vacía, no hay aviso.
const SettingKey = "signin_notice"

// MaxRunes es lo más largo que se admite: es un aviso, no un contrato.
const MaxRunes = 2000

// ErrInvalid marca un texto que no se admite; el mensaje dice por qué.
var ErrInvalid = errors.New("aviso no válido") // idioma: no

// Clean deja el texto como se guarda: sin espacios sobrantes y con saltos de línea simples. Vacío quiere decir quitarlo.
func Clean(text string) (string, error) {
	if !utf8.ValidString(text) {
		return "", fmt.Errorf("%w: no es texto UTF-8", ErrInvalid) // idioma: no
	}
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	for _, r := range text {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)) {
			return "", fmt.Errorf("%w: lleva caracteres de control", ErrInvalid) // idioma: no
		}
	}
	if utf8.RuneCountInString(text) > MaxRunes {
		return "", fmt.Errorf("%w: pasa de %d caracteres", ErrInvalid, MaxRunes) // idioma: no
	}
	return text, nil
}

// Paragraphs parte el aviso en los párrafos que se pintan: una línea, un párrafo.
func Paragraphs(text string) []string {
	out := []string{}
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

// Read lee el aviso; vacío si no hay.
func Read(ctx context.Context, q store.Querier) (string, error) {
	v, err := q.GetInstanceSetting(ctx, SettingKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return v, err
}

// Write pone el aviso (vacío: lo quita), lo anota en la auditoría con quien diga ev y devuelve lo guardado. No decide quién
// puede: eso es de quien lo llama.
func Write(ctx context.Context, q store.Querier, text string, by *uuid.UUID, ev audit.Event) (string, error) {
	text, err := Clean(text)
	if err != nil {
		return "", err
	}
	if err := q.SetInstanceSetting(ctx, store.SetInstanceSettingParams{Key: SettingKey, Value: text, UpdatedBy: by}); err != nil {
		return "", err
	}
	ev.Action, ev.ResourceKind, ev.ResourceID = audit.SignInNoticeChanged, "instance", "aviso-entrada"
	ev.Detail = map[string]any{"caracteres": utf8.RuneCountInString(text)}
	return text, audit.Write(ctx, q, ev)
}
