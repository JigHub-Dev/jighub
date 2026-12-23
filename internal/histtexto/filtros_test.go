package histtexto

import (
	"context"
	"testing"

	"jighub/internal/jigd"
)

// El filtro por agente deja solo sus cambios, y un archivo se sigue por el renombre que hizo otro.
func TestWalkFiltraPorAgenteSinPerderElRenombre(t *testing.T) {
	ren := diff("nuevo.go", "rename", "@@ -1 +1 @@\n-uno\n+dos\n")
	ren.OldPath = "viejo.go"
	f := fakeAgents{fake{txs: []uint64{2, 1}, paths: map[uint64][]string{2: {"nuevo.go"}, 1: {"viejo.go"}}, diffs: map[uint64][]jigd.FileDiff{
		2: {ren},
		1: {diff("viejo.go", "add", "@@ -0,0 +1 @@\n+uno\n")},
	}}, map[uint64]string{2: "otro", 1: "buscado"}}
	res, err := Walk(context.Background(), f, "p", Query{Text: "uno", Path: "nuevo.go", File: true, Tx: 2, Agent: "buscado"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Hits) != 1 || res.Hits[0].Record.Tx != 1 {
		t.Fatalf("%+v", res.Hits)
	}
}

type fakeAgents struct {
	fake
	agents map[uint64]string
}

func (f fakeAgents) LogQuery(ctx context.Context, project string, q jigd.LogQuery) (jigd.LogPage, error) {
	page, err := f.fake.LogQuery(ctx, project, q)
	for i := range page.Records {
		page.Records[i].Agent = f.agents[page.Records[i].Tx]
	}
	return page, err
}
