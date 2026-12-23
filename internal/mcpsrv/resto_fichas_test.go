package mcpsrv

import (
	"strings"
	"testing"
)

// Las fichas cortan los textos largos diciendo con qué text_from siguen, y la misma herramienta da el resto.
func TestElTextoCortadoDeUnPerfilYUnResumenSeSigue(t *testing.T) {
	var seen []string
	long := strings.Repeat("a", 6000) + "cola"
	s, ctx := conversationAPI(map[string]string{
		"GET /api/v1/users/ana":                            `{"handle":"ana","readme":"` + long + `"}`,
		"GET /api/v1/projects/a/b/issues/1/summary/source": `{"title":"t","comments":[{"author":"ana","body":"corto"},{"author":"ana","body":"` + long + `"}]}`,
	}, &seen)

	in := accountInput{Handle: "ana"}
	out, err := s.accountProfile(ctx, in)
	if err != nil || !strings.Contains(out, `text_from="readme@6000"`) {
		t.Fatalf("perfil: %v\n%s", err, out)
	}
	in.TextFrom = "readme@6000"
	if out, err = s.accountProfile(ctx, in); err != nil || !strings.Contains(out, "  cola") || strings.Contains(out, "aaaa") {
		t.Fatalf("resto del perfil: %v\n%s", err, out)
	}

	read := summaryReadInput{summaryRefInput: summaryRefInput{Project: "a/b", Kind: "issue", Number: 1}}
	if out, err = s.readForSummary(ctx, read); err != nil || !strings.Contains(out, `text_from="c1@6000"`) {
		t.Fatalf("resumen: %v\n%s", err, out)
	}
	read.TextFrom = "c1@6000"
	if out, err = s.readForSummary(ctx, read); err != nil || !strings.Contains(out, "  cola") || strings.Contains(out, "corto") {
		t.Fatalf("resto del comentario: %v\n%s", err, out)
	}
	read.TextFrom = "c7@0"
	if _, err = s.readForSummary(ctx, read); err == nil {
		t.Fatal("un texto que no está no vale")
	}
}
