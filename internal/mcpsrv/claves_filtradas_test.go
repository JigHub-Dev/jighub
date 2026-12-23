package mcpsrv

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func TestClavesFiltradasPorMCP(t *testing.T) {
	var seen []string
	s := restoSession(`{"data":[{"id":"h1","label":"Clave de API","path":"a.env","line":3,"tx":7,"state":"open","advice":"Rótala."}]}`, &seen)
	out, err := s.leakedSecrets(context.Background(), leakedSecretsInput{Project: "a/b", Change: 7})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Clave de API en a.env:3", "desde @7", "qué hacer: Rótala.", "lo hace una persona"} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en:\n%s", want, out)
		}
	}
	if want := []string{"GET /api/v1/projects/a/b/secrets?limit=30&state=open&tx=7"}; !slices.Equal(seen, want) {
		t.Errorf("pidió %v", seen)
	}
}
