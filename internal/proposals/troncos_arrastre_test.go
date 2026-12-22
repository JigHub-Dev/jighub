package proposals_test

import (
	"strings"
	"testing"

	"jighub/internal/proposals"
)

// Lo que versiones anteriores tocaron se devuelve al tronco con su contenido original: con muchas versiones sobre archivos
// distintos eso crecía sin tope. Pasado MaxTotal se abre el tronco siguiente, que no arrastra nada.
func TestTroncoQueArrastraDemasiadoSeRehace(t *testing.T) {
	e := newTrunkEnv(t)
	big := func(c string) string { return strings.Repeat(c, 900_000) }
	seed := map[string]string{"README.md": "# app\n"}
	version := func(prefix, c string) []proposals.FileInput {
		var out []proposals.FileInput
		for _, n := range []string{"1", "2", "3", "4", "5"} {
			out = append(out, proposals.FileInput{Path: prefix + n, Content: []byte(big(c))})
		}
		return out
	}
	for _, prefix := range []string{"a", "b", "c"} {
		for _, f := range version(prefix, "v") {
			seed[f.Path] = string(f.Content)
		}
	}
	e.tj.seed("app", seed)
	pr := e.propose("Grande", version("a", "x")...)
	for i, prefix := range []string{"b", "c"} {
		var err error
		if pr, err = e.svc.AddRevision(e.ctx, e.p, e.ana, pr.Number, proposals.Input{Files: version(prefix, "x")}); err != nil {
			t.Fatal(err)
		}
		row, err := e.q.LatestProposalTrunk(e.ctx, pr.ID)
		if err != nil || int(row.Rev) != pr.Rev {
			t.Fatalf("versión %d: %+v %v", pr.Rev, row, err)
		}
		if want := []string{"propuesta/1", "propuesta/1-r2"}[i]; row.Name != want || (i == 1 && len(row.Paths) != 5) {
			t.Fatalf("versión %d en %s con %d rutas, quiero %s", pr.Rev, row.Name, len(row.Paths), want)
		}
	}
}
