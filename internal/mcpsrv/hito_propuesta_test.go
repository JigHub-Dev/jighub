package mcpsrv

import (
	"net/http"
	"strings"
	"testing"
)

// get_milestone dice cuántas propuestas lleva el hito y cuáles son.
func TestGetMilestoneDiceSusPropuestas(t *testing.T) {
	var seen string
	ctx, s := codeSession(http.StatusOK, `{"milestone":{"title":"1.0","state":"open"},"state":"open","page":1,"pages":1,"issues":[],`+
		`"proposals":{"open":1,"merged":2,"closed":0,"items":[{"number":4,"title":"Arreglar el arranque","state":"open"},{"number":3,"title":"Otra","state":"merged"}]}}`, &seen)
	got, err := s.getMilestone(ctx, milestoneGetInput{Project: "a/b", Milestone: "00000000-0000-0000-0000-000000000001"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"1 abiertas, 2 unidas, 0 cerradas sin unir", "Propuesta #4 (abierta)", "Propuesta #3 (unida)", "Y 1 más."} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %q en %q", want, got)
		}
	}
}
