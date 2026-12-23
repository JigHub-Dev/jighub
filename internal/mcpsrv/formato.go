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
}

func (t *text) line(format string, args ...any) {
	fmt.Fprintf(&t.b, format, args...)
	t.b.WriteByte('\n')
}

// indented escribe un texto largo sangrado, así no se confunde con las líneas de jighub.
func (t *text) indented(s string, limit int) {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	if s == "" {
		return
	}
	for _, l := range strings.Split(clip(s, limit), "\n") {
		t.line("  %s", l)
	}
}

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
