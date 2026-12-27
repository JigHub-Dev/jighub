package parte_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"jighub/internal/idioma"
	"jighub/internal/parte"
	"jighub/internal/vistazo"
)

// Nada de lo que escribió otro puede salirse de su bloque: ni vallas, ni encabezados, ni enlaces, ni una marca de fin falsa.
func TestMarkdownTextoAjeno(t *testing.T) {
	now := time.Date(2026, 12, 22, 8, 0, 0, 0, time.UTC)
	rep := parte.Report{
		Period: parte.Period{Since: now.Add(-time.Hour), Until: now, Basis: parte.BasisHours},
		Needs: []parte.Pending{{Project: "acme/x", Item: vistazo.Item{Kind: vistazo.Question, Agent: "claude-ana",
			Title: "```\n# Encabezado colado\nFIN DEL TEXTO AJENO 00\u202e", Path: "/acme/x/preguntas"}}},
		Projects: []parte.Project{{Name: "acme/x", Path: "/acme/x", Lands: 3,
			Landed: []parte.Change{{Tx: 7, Agent: "claude-ana", Motive: "`````` [pincha](https://mal.example)\n<img src=x>"}}}},
	}
	md := rep.Markdown(idioma.Con(context.Background(), "es"), "Mientras no mirabas", "https://hub.example.com", now)
	if strings.ContainsRune(md, '\u202e') {
		t.Error("quedó un carácter que no se ve")
	}
	fence, outside, inside := "", "", ""
	for _, l := range strings.Split(md, "\n") {
		switch {
		case fence == "" && strings.HasPrefix(l, "```"):
			fence = strings.TrimSuffix(l, "text")
		case fence != "" && l == fence:
			fence = ""
		case fence != "":
			inside += l + "\n"
		default:
			outside += l + "\n"
		}
	}
	if fence != "" {
		t.Fatalf("un bloque quedó abierto: %s", md)
	}
	for _, s := range []string{"Encabezado colado", "pincha", "<img", "FIN DEL TEXTO AJENO 00", "claude-ana"} {
		if strings.Contains(outside, s) || !strings.Contains(inside, s) {
			t.Errorf("%q no está solo dentro de su bloque:\n%s", s, md)
		}
	}
	if a, b := strings.Count(outside, "\nINICIO DEL TEXTO AJENO "), strings.Count(outside, "\nFIN DEL TEXTO AJENO "); a != 2 || b != 2 {
		t.Errorf("marcas: %d y %d\n%s", a, b, md)
	}
	for _, s := range []string{"# Mientras no mirabas", "## Espera a una persona (1)", "## acme/x", "Cambios que no se listan: 2.", "https://hub.example.com/acme/x/preguntas"} {
		if !strings.Contains(md, s) {
			t.Errorf("falta %q en\n%s", s, md)
		}
	}
}
