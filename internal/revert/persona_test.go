package revert

import (
	"encoding/json"
	"strings"
	"testing"

	"jighub/internal/jigd"
)

func TestAskPerson(t *testing.T) {
	err := &jigd.Error{Code: "Forbidden", Message: "revertir exige una identidad con una persona autenticada (claim human)", Details: json.RawMessage(`{"reason":"human_required"}`)}
	if !humanRequired(err) || humanRequired(&jigd.Error{Code: "Forbidden"}) {
		t.Fatal("no se reconoce el «hace falta una persona» de jig")
	}
	got := askPerson("ana", "api", "v1", []uint64{15, 12}).Msg
	for _, want := range []string{"@ana", "@12 @15 del tronco v1", "proyecto api", "--tronco v1", "no se revirtió nada"} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %q en %q", want, got)
		}
	}
	if got := askPerson("", "api", "", []uint64{3}).Msg; !strings.Contains(got, "la persona que responde por ti") || !strings.Contains(got, "@3") {
		t.Errorf("sin responsable: %q", got)
	}
}
