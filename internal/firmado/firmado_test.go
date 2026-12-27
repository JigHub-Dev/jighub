package firmado

import "testing"

// Solo la forma exacta de un cambio unido ya titulado se acorta; lo demás se enseña tal cual.
func TestCorto(t *testing.T) {
	const merged = "Unir [jh-0123456789ab] (propuesta #2 de @ana, unida por @beto)"
	for in, want := range map[string]string{
		"Saludo · " + merged: "Saludo · de la propuesta #2",
		"Saludo · " + merged + " (injerto de propuesta/2-r1@4)": "Saludo · de la propuesta #2",
		"A · B · " + merged: "A · B · de la propuesta #2",
		merged:              merged,
		"Saludo · reparado tras la reversión @7: " + merged:                    "Saludo · reparado tras la reversión @7: " + merged,
		"Saludo · " + merged + " (revierte @7)":                                "Saludo · " + merged + " (revierte @7)",
		"Saludo · Copia de prueba [jh-0123456789ab] (propuesta #2, versión 1)": "Saludo · Copia de prueba [jh-0123456789ab] (propuesta #2, versión 1)",
	} {
		if got := Corto(in, "de la propuesta #"); got != want {
			t.Errorf("%q: %q, se esperaba %q", in, got, want)
		}
	}
}
