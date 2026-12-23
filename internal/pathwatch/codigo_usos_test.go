package pathwatch

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestElTextoDeQuienLoUsa(t *testing.T) {
	if got := usesText(nil, false); !strings.HasPrefix(got, "No vi que la usen") {
		t.Fatal(got)
	}
	if got := usesText([]string{"a/b (x.go)"}, true); !strings.Contains(got, "a/b (x.go).") || !strings.HasSuffix(got, "Puede haber más.") {
		t.Fatal(got)
	}
	id := uuid.New()
	if got := string(usesDetail([]uuid.UUID{id})); got != `{"proyectos":["`+id.String()+`"]}` {
		t.Fatal(got)
	}
}
