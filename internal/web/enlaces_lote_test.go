package web

import (
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/web/vistas/vbase"
)

func TestEnlacesDeLoteUnaVezYEnEspanol(t *testing.T) {
	out := []jigd.Link{{Kind: "batch_with", Tx: 3}}
	in := []jigd.Link{{Kind: "batch_with", Tx: 3}, {Kind: "batch_with", Tx: 4}, {Kind: "fixes", Tx: 3}}
	if got := sinLoteRepetido(out, in); len(got) != 2 || got[0].Tx != 4 || got[1].Kind != "fixes" {
		t.Fatalf("enlaces que quedan: %+v", got)
	}
	for _, k := range []string{"batch_with", "resolves_conflict_with"} {
		if vbase.LinkVerb(k, true) == k || vbase.LinkVerb(k, false) == k {
			t.Errorf("%s sale con su nombre interno", k)
		}
	}
}
