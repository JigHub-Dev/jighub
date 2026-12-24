package jigd

import (
	"encoding/json"
	"strings"
	"testing"

	"jighub/internal/enclaro"
)

// Lo que ya se revirtió no queda por decidir, aunque jig lo siga dando como sospecha en rojo.
func TestHeldSkipsWhatWasAlreadyReverted(t *testing.T) {
	got := porDecidir([]Held{{Tx: 7, StillRed: true}, {Tx: 12, StillRed: true}}, []Revert{{Tx: 7, RevertTx: 8}})
	if len(got) != 1 || got[0].Tx != 12 {
		t.Fatalf("%+v", got)
	}
}

// Lo revertido que otro cambio volvió a traer en parte sigue por decidir.
func TestHeldKeepsWhatCameBack(t *testing.T) {
	var held []Held
	if err := json.Unmarshal([]byte(`[{"tx":4,"agent":"ana","still_red":true,"reverted_by":5,"back_by":6,"back_paths":["src/comun.txt"]}]`), &held); err != nil {
		t.Fatal(err)
	}
	got := porDecidir(held, []Revert{{Tx: 4, RevertTx: 5}})
	if len(got) != 1 {
		t.Fatalf("%+v", got)
	}
	want := "se revirtió en @5, pero @6 vuelve a traer parte (src/comun.txt)"
	if s := enclaro.Volvio(got[0].RevertedBy, got[0].BackBy, got[0].BackPaths, strings.TrimSpace); s != want {
		t.Fatal(s)
	}
}
