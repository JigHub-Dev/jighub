package proposals

import (
	"encoding/json"
	"strings"
	"testing"

	"jighub/internal/jigd"
)

// La nota de la propuesta la ve quien ve la propuesta: lo retenido por una clave no dice qué ni dónde.
func TestLaNotaDeUnaRetencionNoDiceDondeEsta(t *testing.T) {
	msg, ok := publicRefusal(&jigd.Error{Op: "land", Code: jigd.CodeSecretHeld, NotApplied: true,
		Message: "No entró: Token de GitHub en secreto/config.go, línea 7.", Details: json.RawMessage(`{"reason":"secret_held"}`)})
	if !ok || strings.Contains(msg, "config.go") || strings.Contains(msg, "GitHub") || !strings.Contains(msg, "retuvo") {
		t.Errorf("%v %q", ok, msg)
	}
}
