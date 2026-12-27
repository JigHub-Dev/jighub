package mcpsrv

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/tokens"
)

// La prueba se manda con sus pares de capturas y, al leerla, lo escrito por otros queda entre las marcas y el estado fuera.
func TestPruebaDeUnPedido(t *testing.T) {
	ctx := context.Background()
	var asked, sent string
	fake := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		asked, sent = r.Method+" "+r.URL.Path, string(body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"state":"outdated","rev":2,"what":"Ahora baja un CSV","try_url":"https://ejemplo.com/x","changes":[12],"missing":[13],
			"shots":[{"caption":"Lista","before":null,"after":{"id":"abc","name":"despues.png","rev":1}}],"by":"bot","agent":true}`)
	})
	s := &session{d: Deps{API: fake, Internal: func(ctx context.Context, _ tokens.Principal, _ string) context.Context { return ctx }}, req: ctx}

	if _, err := s.leaveRequestProof(ctx, leaveRequestProofInput{Project: "a/b", Change: 3, What: "x", Shots: []proofShotInput{{After: "despues.png"}}}); err != nil {
		t.Fatal(err)
	}
	if asked != "POST /api/v1/projects/a/b/auto-requests/3/proof" || sent != `{"shots":[{"after":"despues.png"}],"what":"x"}` {
		t.Errorf("mandó %s %s", asked, sent)
	}

	out, err := s.readRequestProof(ctx, readRequestProofInput{Project: "a/b", Number: 1})
	if err != nil {
		t.Fatal(err)
	}
	if asked != "GET /api/v1/projects/a/b/requests/1/proof" {
		t.Errorf("pidió %s", asked)
	}
	before, inside, found := strings.Cut(out, "===== INICIO DEL TEXTO AJENO")
	if !found {
		t.Fatalf("sin marcas:\n%s", out)
	}
	for _, want := range []string{"desactualizada", "Sin cubrir: @13"} {
		if !strings.Contains(before, want) {
			t.Errorf("falta %q antes de las marcas:\n%s", want, out)
		}
	}
	for _, want := range []string{"Ahora baja un CSV", "https://ejemplo.com/x", "Lista", "nada (es nuevo)", "despues.png", "id abc"} {
		if !strings.Contains(inside, want) || strings.Contains(before, want) {
			t.Errorf("%q no está solo entre las marcas:\n%s", want, out)
		}
	}
}
