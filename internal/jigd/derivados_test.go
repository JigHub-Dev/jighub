package jigd

import (
	"context"
	"testing"
)

// La ficha de un derivado, como la contesta jigd: `derived_from` es un objeto, no el nombre del origen.
func TestFichaDeUnDerivado(t *testing.T) {
	c := fakeJigd(t, func(string, map[string]any) (any, *Error) {
		return map[string]any{
			"project": "copia", "project_id": "p-2", "tip": 5, "created_unix_ms": 1, "public": false,
			"origin": map[string]any{"project": "web", "trunk": "principal", "cut_tx": 5, "share_store": "clone",
				"notes_copied": true, "map": map[string]any{"identity_through": 5}},
			"derived_from": map[string]any{"project": "web", "trunk": "principal", "tx": 5},
			"derivatives":  []string{}, "shares_store_with": []string{"web"},
		}, nil
	})
	info, err := c.ProjectInfo(context.Background(), "copia")
	if err != nil {
		t.Fatal(err)
	}
	if info.Origin == nil || info.Origin.Project != "web" || info.Origin.CutTx != 5 {
		t.Errorf("origen: %+v", info.Origin)
	}
}
