package proposals

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Si nadie prueba la propuesta no hay resultado que esperar; si se está probando, sí.
func TestFaltaSoloPideEsperarSiSeEstaProbando(t *testing.T) {
	for estado, espera := range map[string]bool{"info": false, "pending": true} {
		var got MergeNeed
		needVerification(map[string]Check{"verde": {Name: "verde", State: estado}}, Proposal{}, func(n MergeNeed) { got = n })
		if !got.Optional || got.Action == "" || strings.Contains(got.Action, "Espera") != espera {
			t.Errorf("%s: %+v", estado, got)
		}
	}
}

func TestSoloRecibeNoSeEspera(t *testing.T) {
	var got []MergeNeed
	var s Service
	s.needOpenDoor(context.Background(), store.Project{}, Asker{Gate: authz.ReceiveOnlyPhrase}, func(n MergeNeed) { got = append(got, n) })
	if len(got) != 1 || got[0].State != NeedBlocked || strings.Contains(got[0].Action, "Espera") || got[0].Detail != authz.ReceiveOnlyPhrase {
		t.Errorf("%+v", got)
	}
}

func TestVerificacionEnUnProyectoQueSoloRecibeNoSeNombra(t *testing.T) {
	c := Check{Name: "verde", State: "pending", Detail: "No se pudo preparar la copia de prueba de la propuesta. " + authz.ReceiveOnlyPhrase}
	needVerification(map[string]Check{"verde": c}, Proposal{}, func(n MergeNeed) {
		t.Errorf("pide esperar lo que no llegará: %+v", n)
	})
}

func TestNoSePideEsperarUnaPruebaQueNoVaACorrer(t *testing.T) {
	for _, why := range []string{noTrunkRole, "Todavía no tiene tronco. " + jigd.NadiePrueba} {
		needVerification(map[string]Check{"verde": {Name: "verde", State: "pending", Detail: why}}, Proposal{}, func(n MergeNeed) {
			if strings.Contains(n.Action, "Espera") {
				t.Errorf("%+v", n)
			}
		})
	}
}
