package web_test

import (
	"context"
	"net/url"
	"testing"

	"github.com/google/uuid"
)

// La administración ve lo que dejó una importación y quita el apunte en dos pasos; quien no administra no ve la página.
func TestAdminImportacionesConRestos(t *testing.T) {
	e := newCloudEnv(t)
	e.login(t)
	ctx := context.Background()
	id := uuid.New()
	if _, err := e.pl.Exec(ctx, `INSERT INTO project_import_writes (import_id, org_id, jigd_project, kept)
		VALUES ($1, $2, 'org-proyecto', 'tiene cambios ajenos')`, id, uuid.New()); err != nil {
		t.Fatal(err)
	}
	const page = "/admin/importaciones"
	forget := page + "/" + id.String() + "/olvidar"
	yes := url.Values{"confirmar": {"si"}}
	if w := e.get(t, page); w.Code != 404 {
		t.Fatalf("sin administrar: %d", w.Code)
	}
	if w := e.cpost(t, forget, yes); w.Code != 404 {
		t.Fatalf("sin administrar, quitar: %d", w.Code)
	}
	if _, err := e.pl.Exec(ctx, `UPDATE users SET is_instance_admin = true WHERE handle = 'ana'`); err != nil {
		t.Fatal(err)
	}
	pending := func() (n int) {
		t.Helper()
		if err := e.pl.QueryRow(ctx, "SELECT count(*) FROM project_import_writes").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	expect(t, e.get(t, page), 200, "org-proyecto", "tiene cambios ajenos", "no borra nada de jig")
	// El primer envío solo pide confirmar.
	expect(t, e.cpost(t, forget, nil), 200, "¿Quitar el apunte de", "no borra nada de jig")
	if pending() != 1 {
		t.Fatal("sin confirmar no cambia nada")
	}
	expect(t, e.cpost(t, forget, yes), 303)
	if pending() != 0 {
		t.Fatal("el apunte sigue")
	}
	expect(t, e.get(t, page), 200, "Nada apuntado")
	expect(t, e.get(t, "/admin/auditoria?accion=instance.import.forgotten"), 200, "Cerró lo que dejó una importación sin terminar")
	expect(t, e.cpost(t, forget, yes), 303)
}
