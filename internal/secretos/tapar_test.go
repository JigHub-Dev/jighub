package secretos_test

import (
	"strings"
	"testing"

	"jighub/internal/secretos"
)

func TestTaparPropiosNoDejaNingunSecretoEntero(t *testing.T) {
	for _, pre := range secretos.Por("jighub").Prefijos {
		secreto := pre + strings.Repeat("Ab3", 14)
		for _, texto := range []string{secreto, "clave: " + secreto + ".", `{"body":"una\n` + secreto + `"}`,
			"?x=%3D" + secreto, "_" + secreto + "_", secreto + " y " + secreto, secreto[:len(pre)+12] + "…"} {
			got := secretos.TaparPropios(texto)
			if strings.Contains(got, "Ab3Ab3Ab3") || !strings.Contains(got, pre+secretos.Tapado) {
				t.Errorf("%s: %q quedó %q", pre, texto, got)
			}
		}
	}
	for _, limpio := range []string{"", "nada que tapar", "jh_pat_", "jh_pat_TU_TOKEN", "jh_vista=1", "empieza por «jh_inv_»"} {
		if got := secretos.TaparPropios(limpio); got != limpio {
			t.Errorf("%q cambió a %q", limpio, got)
		}
	}
}
