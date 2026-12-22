package ui

import (
	"context"
	"strings"
	"testing"
)

// Un carril con marcas de dirección o de ancho cero no se pinta como el nombre al que imita.
func TestAgentMarksHiddenRunes(t *testing.T) {
	const falso = "cla\u200bude\u202e"
	var b strings.Builder
	if err := Agent(falso).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	if got := b.String(); !strings.Contains(got, "<span>cla⟨U+200B⟩ude⟨U+202E⟩</span>") || strings.ContainsAny(got, "\u200b\u202e") {
		t.Errorf("ui.Agent: %s", got)
	}
	b.Reset()
	if err := Cuenta(falso, true).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	if got := b.String(); !strings.Contains(got, "<span>cla⟨U+200B⟩ude⟨U+202E⟩</span>") {
		t.Errorf("ui.Cuenta: %s", got)
	}
}
