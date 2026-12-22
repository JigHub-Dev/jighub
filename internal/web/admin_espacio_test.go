package web_test

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/config"
)

// La administración sube el tope de una persona en dos pasos, queda en la auditoría y quien no administra no ve la página.
func TestAdminSubirElTopeDeEspacio(t *testing.T) {
	e := newCloudEnv(t, func(c *config.Config) { c.OwnerStorageMB = 1024 })
	e.login(t)
	ctx := context.Background()
	if _, err := e.pl.Exec(ctx, `INSERT INTO users (handle, display_name) VALUES ('beto', 'Beto')`); err != nil {
		t.Fatal(err)
	}
	const page = "/admin/cuentas/beto/espacio"
	if w := e.get(t, page); w.Code != 404 {
		t.Fatalf("sin administrar: %d", w.Code)
	}
	if _, err := e.pl.Exec(ctx, `UPDATE users SET is_instance_admin = true WHERE handle = 'ana'`); err != nil {
		t.Fatal(err)
	}
	grants := func() (mb int) {
		t.Helper()
		if err := e.pl.QueryRow(ctx, "SELECT COALESCE(max(limit_mb), 0) FROM storage_grants").Scan(&mb); err != nil {
			t.Fatal(err)
		}
		return mb
	}
	expect(t, e.get(t, page), 200, "Espacio de @beto", "1 GB", "Es el tope de la instalación")
	expect(t, e.cpost(t, page, url.Values{"gb": {"1"}}), 422, "mayor que el de la instalación")
	expect(t, e.cpost(t, page, url.Values{"gb": {"muchos"}}), 422, "un número entero")
	// El primer envío solo pide confirmar.
	expect(t, e.cpost(t, page, url.Values{"gb": {"20"}}), 200, "pasa de un tope de 1 GB a 20 GB", "Confirmar el cambio")
	if grants() != 0 {
		t.Fatal("sin confirmar no cambia nada")
	}
	expect(t, e.cpost(t, page, url.Values{"gb": {"20"}, "confirmar": {"si"}}), 303)
	if got := grants(); got != 20<<10 {
		t.Fatalf("tope guardado: %d MB", got)
	}
	expect(t, e.get(t, page), 200, "20 GB", "lo puso la administración", "Volver al tope de la instalación")
	if b := body(e.get(t, "/admin/auditoria?accion=storage.limit.set")); !strings.Contains(b, "Cambió el tope de espacio de una persona") {
		t.Error("falta en la auditoría")
	}
	expect(t, e.cpost(t, page, url.Values{"gb": {"0"}, "confirmar": {"si"}}), 303)
	if grants() != 0 {
		t.Error("no volvió al tope de la instalación")
	}
}
