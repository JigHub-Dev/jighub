package web

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/md"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
)

// Los motivos de las listas enlazan las referencias automáticas y lo demás sigue escapado; sin reglas, el texto de siempre.
func TestMotivosDeListaConReferencias(t *testing.T) {
	rows := []vbase.TrunkRow{{Tx: 1, Motive: "Arregla JIRA-7 <b>"}}
	if plain := vbase.TrunkRows("/o/p", rows, vbase.TrunkExtra{}); plain[0].MotiveRich != nil {
		t.Error("sin reglas no hace falta HTML")
	}
	got := vbase.TrunkRows("/o/p", rows, vbase.TrunkExtra{Refs: []md.Autolink{{Prefix: "JIRA-", URL: "https://t.example/<num>"}}})
	var b strings.Builder
	if err := got[0].MotiveRich.Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`href="https://t.example/7"`, "&lt;b&gt;"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("falta %q en %q", want, b.String())
		}
	}
}

// En lo importado de git la fila dice el autor de git, sin correo, en vez del agente que subió.
func TestLaFilaDelHistorialDiceElAutorDeGit(t *testing.T) {
	got := vbase.TrunkRows("/o/p", []vbase.TrunkRow{{Tx: 1, Agent: "quien-subio", GitAuthor: "Ana Pérez ana@example.com", Motive: "m"}}, vbase.TrunkExtra{})
	var b strings.Builder
	if err := ui.TrunkRow(got[0]).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	if html := b.String(); !strings.Contains(html, "Ana Pérez") || strings.Contains(html, "quien-subio") || strings.Contains(html, "ana@example.com") {
		t.Errorf("la fila dice %q", html)
	}
}

// Donde el texto ya es un enlace, las referencias van aparte, sin repetir.
func TestReferenciasAlLadoDeUnEnlace(t *testing.T) {
	rules := []md.Autolink{{Prefix: "JIRA-", URL: "https://jira.example/<num>"}}
	if refsBeside("sin referencias 12", rules) != nil || refsBeside("JIRA-7", nil) != nil {
		t.Error("sin referencias no hay nada que poner")
	}
	var b strings.Builder
	if err := refsBeside("JIRA-7 y JIRA-7, también JIRA-8 <b>", rules).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	if got := b.String(); strings.Count(got, "<a ") != 2 || !strings.Contains(got, `href="https://jira.example/8"`) || strings.Contains(got, "<b>") {
		t.Error(got)
	}
}
