package api_test

import (
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
)

// jh hito-org: el agente de quien mantiene crea, cierra y lista el mismo hito en varios proyectos; sin project.land, un no.
func TestJhHitosDeOrganizacion(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.a.SetReleases(api.ReleaseTools{}) // las rutas de hitos de organización
	f.maintains(t, f.ana, f.pub)
	base := f.servidor(t)
	jh := jhDe(t, base, f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand, authz.UserRead))
	lector := jhDe(t, base, f.token(t, f.ana, f.ana, authz.ProjectRead, authz.UserRead))

	pide := func(run func(...string) (int, string), want int, args ...string) string {
		t.Helper()
		code, out := run(args...)
		if code != want {
			t.Fatalf("jh %s: %d %s, esperaba %d", strings.Join(args, " "), code, out, want)
		}
		return out
	}
	pide(lector, 4, "hito-org", "crear", "acme", "v9", "--proyectos", "abierto")
	pide(jh, 0, "hito-org", "crear", "acme", "v9", "--proyectos", "abierto,cerrado", "--fecha", "2099-05-01")
	if out := pide(jh, 0, "hito-org", "lista", "acme"); !strings.Contains(out, "v9") || !strings.Contains(out, "cerrado:") {
		t.Fatalf("lista: %s", out)
	}
	pide(jh, 0, "hito-org", "editar", "acme", "v9", "--titulo", "v10")
	pide(jh, 0, "hito-org", "cerrar", "acme", "v10")
	if out := pide(jh, 0, "hito-org", "lista", "acme", "--estado", "closed"); !strings.Contains(out, "v10") {
		t.Fatalf("cerrados: %s", out)
	}
}
