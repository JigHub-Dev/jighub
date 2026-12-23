package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"jighub/internal/issues"
	"jighub/internal/review"
	"jighub/internal/roadmap"
)

// Un valor que no está en la lista se rechaza nombrando los que valen; vacío no filtra.
func TestUnValorDeFueraDiceLosQueValen(t *testing.T) {
	allowed := []string{"open", "closed", "all"}
	for _, value := range []string{"", "closed"} {
		if !knownChoice(httptest.NewRecorder(), http.StatusUnprocessableEntity, "invalid", "state", value, allowed) {
			t.Errorf("%q vale", value)
		}
	}
	w := httptest.NewRecorder()
	if knownChoice(w, http.StatusUnprocessableEntity, "invalid", "state", "abierto", allowed) {
		t.Fatal("abierto no vale")
	}
	var out struct {
		Error struct {
			Message string
			Details struct {
				Field   string
				Allowed []string
			}
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if e := out.Error; w.Code != 422 || e.Message != "`state` es open, closed o all." || e.Details.Field != "state" || !slices.Equal(e.Details.Allowed, allowed) {
		t.Errorf("%d %+v", w.Code, e)
	}
	if got := namedKeys(map[string]string{"": "a", "person": "b", "agent": "c"}); !slices.Equal(got, []string{"agent", "person"}) {
		t.Errorf("claves: %v", got)
	}
}

// Los «no» del dominio sobre una lista cerrada llevan sus valores.
func TestElNoDeDominioDiceSusValores(t *testing.T) {
	for _, err := range []error{issues.ErrQueueMove, issues.ErrViewKind, review.ErrState, roadmap.ErrMilestoneAction} {
		if d, ok := fieldOf(err); !ok || d.Field == "" || len(d.Allowed) == 0 {
			t.Errorf("%v: %+v", err, d)
		}
	}
}
