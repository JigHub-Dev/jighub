package migrate

import (
	"slices"
	"testing"
)

func TestOnlyValidTopicsAreTaken(t *testing.T) {
	got := cleanTopics([]string{"Go", "control-de-versiones", "con espacio", "ñandú", "x", "go.mod"})
	if !slices.Equal(got, []string{"go", "control-de-versiones", "go.mod"}) {
		t.Fatalf("temas = %q", got)
	}
}
