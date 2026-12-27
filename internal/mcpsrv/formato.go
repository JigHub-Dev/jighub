package mcpsrv

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Las respuestas son texto corto: una línea por cosa, sin JSON ni campos vacíos, para gastar pocos tokens.

type text struct {
	b       strings.Builder
	ctx     context.Context
	project string // dirección del proyecto en este jighub
	raw     bool   // el texto ajeno va tal cual
	seal    string // sello de las marcas de texto ajeno
	removed bool   // se quitó algo que no se ve
	shut    bool   // hay un cierre de texto ajeno sin escribir
	en      bool   // la ficha sale en inglés (fichas_ingles.go)
}

func (t *text) line(format string, args ...any) {
	t.flush()
	format = t.dice(format)
	fmt.Fprintf(&t.b, format, args...)
	t.b.WriteByte('\n')
}

// indented escribe un texto largo sangrado, así no se confunde con las líneas de jighub.
func (t *text) indented(s string, limit int) {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	if s == "" {
		return
	}
	for _, l := range strings.Split(breaks.Replace(clip(s, limit)), "\n") {
		t.line("  %s", l)
	}
}

// breaks vuelve salto de línea lo que también se ve como uno, para que quede sangrado: un texto ajeno no puede empezar una
// línea que parezca de jighub o de otro comentario. Cambia un carácter por otro: las posiciones de text_from no se mueven.
var breaks = strings.NewReplacer("\r", "\n", "\v", "\n", "\f", "\n", "\u0085", "\n", "\u2028", "\n", "\u2029", "\n")

// clip corta en limit caracteres y dice cuántos faltan.
func clip(s string, limit int) string {
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	return string(r[:limit]) + fmt.Sprintf("… [%d caracteres más]", len(r)-limit)
}

func oneLine(s string, limit int) string { return clip(strings.Join(strings.Fields(s), " "), limit) }

func day(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format("2006-01-02 15:04")
}

// page es la forma de toda lista de la API.
type page[T any] struct {
	Data []T    `json:"data"`
	Next string `json:"next_cursor"`
}

// more dice cómo pedir lo que sigue: la herramienta que lo llama acepta «cursor».
func (p page[T]) more(t *text) { t.nextPage("cursor", p.Next) }
