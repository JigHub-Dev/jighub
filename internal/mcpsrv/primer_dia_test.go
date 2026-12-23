package mcpsrv

import (
	"strings"
	"testing"
)

// El primer día de un agente: my_work dice quién es y de quién responde.
func TestMiTrabajoDiceQuienRespondePorElAgente(t *testing.T) {
	for who, want := range map[string]string{
		`{"kind":"user","handle":"ana"}`: "Eres @bot (agente), a cargo de @ana. Organizaciones: ninguna",
		`{"kind":"org","handle":"acme"}`: "Eres @bot (agente), a cargo de la organización acme. Organizaciones: ninguna",
	} {
		var seen []string
		s, ctx := conversationAPI(map[string]string{"GET /api/v1/user": `{"handle":"bot","kind":"agent","responsible":` + who + `}`}, &seen)
		out, err := s.myWork(ctx, myWorkInput{})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en:\n%s", want, out)
		}
	}
}

// Quien llega a /mcp sin un token que valga sabe de dónde sacarlo.
func TestSinTokenDiceDeDondeSale(t *testing.T) {
	s := howToGetToken("https://jh.ejemplo")
	for _, want := range []string{"https://jh.ejemplo/ajustes/tokens", "quien responde por él", "https://jh.ejemplo/ajustes/agentes"} {
		if !strings.Contains(s, want) {
			t.Errorf("falta %q en %q", want, s)
		}
	}
}
