package espera

import (
	"encoding/json"
	"strings"
	"testing"
)

// Un cambio retenido que sigue en rojo dice que espera a una persona, no a que el verificador llegue.
func TestGreenOfAHeldRedChangeSaysWhoDecides(t *testing.T) {
	var v Verificacion
	if err := json.Unmarshal([]byte(`{"enabled":true,"status":"unverified","held":[{"tx":12,"still_red":true}]}`), &v); err != nil {
		t.Fatal(err)
	}
	if got := Verde(v, 12, false); !strings.Contains(got.Falta, "no lo revierte solo") {
		t.Fatalf("%+v", got)
	}
}
