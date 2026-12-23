package analysis

import (
	"strings"
	"testing"

	"jighub/internal/claves"
)

// Un escáner de secretos cita la clave en el mensaje o en la regla: se guarda tapada, y la huella no cambia por taparla.
func TestSARIFNoGuardaClaves(t *testing.T) {
	clave := "AKIA" + "Q7RXM2PL9KD4WZTN"
	doc := `{"version":"2.1.0","runs":[{"tool":{"driver":{"name":"x","rules":[{"id":"r","shortDescription":{"text":"como ` + clave +
		`"}}]}},"results":[{"ruleId":"r","message":{"text":"clave ` + clave + ` en el archivo"}}]}]}`
	tools, err := ParseSARIF(strings.NewReader(doc), "")
	if err != nil {
		t.Fatal(err)
	}
	got := tools[0].Results[0]
	if strings.Contains(got.Message+got.Help, clave) {
		t.Fatal("el resultado guarda la clave")
	}
	if !strings.Contains(got.Message, claves.Mask) {
		t.Fatalf("mensaje sin tapar ni marca: %q", got.Message)
	}
	otra, err := ParseSARIF(strings.NewReader(strings.ReplaceAll(doc, clave, "AKIA"+"B7RXM2PL9KD4WZTN")), "")
	if err != nil {
		t.Fatal(err)
	}
	if otra[0].Results[0].Fingerprint == got.Fingerprint {
		t.Fatal("dos claves distintas dan la misma huella")
	}
}
