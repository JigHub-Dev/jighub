package web_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/config"
)

// La copia de lo que borró beto no sale en el espacio de ana aunque el nombre sea suyo ahora, y la que no se sabe de quién es
// solo la ve la administración de la instalación.
func TestCopiasDeProyectosBorradosEnLaWeb(t *testing.T) {
	e := newCloudEnv(t, func(c *config.Config) { c.OwnerStorageMB = 1024 })
	e.login(t)
	ctx := context.Background()
	if _, err := e.pl.Exec(ctx, `INSERT INTO users (handle, display_name) VALUES ('beto', 'Beto')`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pl.Exec(ctx, `INSERT INTO deleted_backups (project_id, org_id, jigd_project, owner_kind, owner_id, bytes, expires_ms)
		SELECT gen_random_uuid(), gen_random_uuid(), 'equipo.web', 'persona', id, 3145728, 4102444800000 FROM users WHERE handle = 'beto'`); err != nil {
		t.Fatal(err)
	}
	lastJigd.backups = []any{
		map[string]any{"project": "equipo.web", "bytes": 3145728, "created_ms": 1, "expires_ms": 4102444800000},
		map[string]any{"project": "equipo.sin-dueno", "bytes": 1048576, "created_ms": 1, "expires_ms": nil},
	}
	if b := body(e.get(t, "/ajustes/espacio")); strings.Contains(b, "Copias de proyectos borrados") || strings.Contains(b, "equipo.sin-dueno") {
		t.Error("ana ve copias que no son suyas")
	}
	if w := e.get(t, "/admin"); w.Code != 404 {
		t.Fatalf("sin administrar: %d", w.Code)
	}
	if _, err := e.pl.Exec(ctx, `UPDATE users SET is_instance_admin = true WHERE handle = 'ana'`); err != nil {
		t.Fatal(err)
	}
	b := expect(t, e.get(t, "/admin"), 200, "Copias de proyectos borrados sin dueño", "equipo.sin-dueno", "no caduca")
	if strings.Contains(b, "equipo.web") {
		t.Error("la que paga beto sale como si no tuviera dueño")
	}
}
