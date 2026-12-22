package proposals_test

import (
	"strings"
	"testing"

	"jighub/internal/codeowners"
)

// Quien protege es jig.toml, no CODEOWNERS: inflado hasta cortarlo y con la zona al final, unir en la zona sigue quedando
// retenido para que lo apruebe otra persona.
func TestRealInflatedCodeownersDoesNotLiftZone(t *testing.T) {
	owners := strings.Repeat("a*b*c @nadie\n", 600) + "seg/** @carmen\n"
	if f := codeowners.Parse(owners); !f.Cut {
		t.Fatal("el archivo de la prueba tiene que pasar de los topes")
	}
	e := newRealEnv(t, map[string]string{
		"seg/clave.txt": "x\n",
		"CODEOWNERS":    owners,
		"jig.toml":      "[[approval.zones]]\nname = \"segura\"\npaths = [\"seg/**\"]\n",
	}, nil)
	pr := e.propose("Toca la zona", map[string]string{"seg/clave.txt": "y\n"})
	res, err := e.svc.Merge(e.ctx, e.p, "/equipo/app", e.carmen, pr.Number, revOf(e.ctx, e.svc, e.p, pr.Number))
	if err != nil || !res.Pending {
		t.Fatalf("Merge en zona protegida: %+v %v", res, err)
	}
	if got := e.cat("", "seg/clave.txt"); got != "x\n" {
		t.Fatalf("sin aprobar no puede entrar: %q", got)
	}
}
