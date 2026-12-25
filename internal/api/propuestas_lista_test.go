package api_test

import (
	"context"
	"fmt"
	"testing"

	"jighub/internal/api"
	"jighub/internal/conv"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// La lista se corta en tandas de 100 al leerla de la base; siguiendo el cursor salen todas.
func TestListaDePropuestasPasaDeCien(t *testing.T) {
	const total = 101
	f := setup(t)
	ctx := context.Background()
	cs := conv.New(f.pool, f.q)
	f.a.SetProposals(api.ProposalTools{Props: proposals.New(f.pool, f.q, &apiJig{}, cs, nil)})
	for i := 1; i <= total; i++ {
		row, err := f.q.InsertProposal(ctx, store.InsertProposalParams{ProjectID: f.pub.ID, Number: int32(i), Title: fmt.Sprintf("propuesta %d", i), Trunk: "principal", BaseTx: 1,
			AuthorKind: "user", AuthorName: "beto", AuthorDisplay: "Beto"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.q.InsertProposalRevision(ctx, store.InsertProposalRevisionParams{ProposalID: row.ID, Rev: 1, BaseTx: 1, ByName: "beto", Files: 1}); err != nil {
			t.Fatal(err)
		}
	}
	seen := map[float64]bool{}
	url := "/api/v1/projects/acme/abierto/proposals?limit=100"
	for range 4 {
		code, obj, arr, _ := f.get(url, "")
		if code != 200 {
			t.Fatalf("lista: %d %v", code, obj)
		}
		for _, v := range arr {
			seen[v.(map[string]any)["number"].(float64)] = true
		}
		next, _ := obj["next_cursor"].(string)
		if next == "" {
			break
		}
		url = "/api/v1/projects/acme/abierto/proposals?limit=100&cursor=" + next
	}
	if len(seen) != total {
		t.Fatalf("salieron %d de %d", len(seen), total)
	}
	// El cursor que cae más allá de la primera tanda sigue justo donde quedó.
	url = "/api/v1/projects/acme/abierto/proposals?limit=100"
	_, obj, _, _ := f.get(url, "")
	_, obj, arr, _ := f.get(url+"&cursor="+obj["next_cursor"].(string), "")
	if len(arr) != 1 || arr[0].(map[string]any)["number"].(float64) != 1 || obj["next_cursor"] != nil {
		t.Fatalf("segunda página: %v %v", arr, obj)
	}
}
