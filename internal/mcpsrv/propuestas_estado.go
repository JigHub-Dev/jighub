package mcpsrv

// Cómo va una propuesta de una lista (las marcas de la API), las propias que piden algo y las versiones subidas. Títulos,
// notas y nombres son texto ajeno.

import (
	"context"
	"strings"
)

var (
	propReviewText = map[string]string{
		"request_changes":  "cambios pedidos",
		"approve":          "con visto bueno",
		"approve_outdated": "visto bueno de una versión anterior",
		"agent_only":       "solo la aprobó un agente",
	}
	propCheckText = map[string]string{
		"conflict": "ya no entra limpia",
		"failed":   "verificación en rojo",
		"pending":  "verificando",
		"passed":   "en verde",
	}
)

// propMarksText es « · cambios pedidos, ya no entra limpia»; vacío si no hay nada que decir.
func propMarksText(review, check string) string {
	var out []string
	for _, x := range []string{propReviewText[review], propCheckText[check]} {
		if x != "" {
			out = append(out, x)
		}
	}
	if len(out) == 0 {
		return ""
	}
	return " · " + strings.Join(out, ", ")
}

// myProposalsToFix añade a my_work las propias (y de sus agentes) que no van a entrar solas: con cambios pedidos, que ya no
// entran limpias o con la verificación en rojo. Si no se pueden leer, lo dice y lo demás sale igual.
func (s *session) myProposalsToFix(ctx context.Context, t *text) {
	var mine page[struct {
		Org     string `json:"org"`
		Project string `json:"project"`
		Number  int    `json:"number"`
		Title   string `json:"title"`
		URL     string `json:"url"`
		Review  string `json:"review"`
		Check   string `json:"check"`
	}]
	if err := s.get(ctx, "/api/v1/proposals?ver=mias&limit=50", &mine); err != nil {
		t.line("\nTus propuestas: %s", err)
		return
	}
	shown := 0
	for _, p := range mine.Data {
		if p.Review != "request_changes" && p.Check != "conflict" && p.Check != "failed" {
			continue
		}
		if shown == 0 {
			t.line("\nTus propuestas que te piden algo:")
			t.open()
		}
		if shown++; shown > 10 {
			t.line("Hay más: search_issues con «is:propuesta autor:yo is:cambios-pedidos» (o is:desactualizada).")
			break
		}
		t.line("- %s/%s #%d %s%s %s", p.Org, p.Project, p.Number, t.inline(p.Title, 100), propMarksText(p.Review, p.Check), p.URL)
	}
	if shown > 0 {
		t.close()
	}
	// La API da 50 como mucho: de las demás no se sabe si piden algo.
	if mine.Next != "" && shown <= 10 {
		t.line("Tienes más propuestas sin mirar aquí: search_issues con «is:propuesta autor:yo is:cambios-pedidos» (o is:desactualizada).")
	}
}

type propVersionOut struct {
	Version int    `json:"version"`
	BaseTx  uint64 `json:"base_tx"`
	By      string `json:"by"`
	Note    string `json:"note"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
}

// writePropVersions pinta las últimas versiones; con una sola no hay historia que contar.
func writePropVersions(t *text, list []propVersionOut) {
	if len(list) < 2 {
		return
	}
	t.line("Versiones subidas:")
	t.open()
	for _, v := range list[max(len(list)-10, 0):] {
		t.line("v%d de @%s sobre @%d (+%d −%d)", v.Version, t.inline(v.By, 80), v.BaseTx, v.Added, v.Removed)
		if v.Note != "" {
			t.line("  %s", t.inline(v.Note, 300))
		}
	}
	t.close()
}
