package web_test

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRespaldosEnLaAdministracion(t *testing.T) {
	estado := t.TempDir()
	pedido := filepath.Join(t.TempDir(), "pedir-respaldo")
	t.Setenv("JIGHUB_BACKUP_STATUS_DIR", estado)
	t.Setenv("JIGHUB_BACKUP_REQUEST_FILE", pedido)
	anota := func(nombre, valor string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(estado, nombre), []byte(valor+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()

	if w := e.get(t, "/admin/respaldos"); w.Code != http.StatusNotFound {
		t.Errorf("sin administrar la instalación: %d", w.Code)
	}
	if w := e.cpost(t, "/admin/respaldos", nil); w.Code != http.StatusNotFound {
		t.Errorf("pedir sin administrar: %d", w.Code)
	}
	if _, err := os.Stat(pedido); err == nil {
		t.Fatal("quien no administra dejó un pedido")
	}
	if _, err := e.pl.Exec(ctx, `UPDATE users SET is_instance_admin = true WHERE handle = 'ana'`); err != nil {
		t.Fatal(err)
	}

	expect(t, e.get(t, "/admin/respaldos"), 200, "No consta ningún respaldo completo", "Pedir uno ahora")

	anota("last_attempt", "1766000000")
	anota("last_success", "1766000100")
	anota("last_success_info", "1766000100 5242880 comprobado")
	expect(t, e.get(t, "/admin/respaldos"), 200, "5 MB", "coinciden con sus sumas")

	// Un dato de otro respaldo no se atribuye al último; un intento posterior que falló se dice.
	anota("last_success", "1766000200")
	anota("last_attempt", "1766000300")
	anota("last_failure", "1766000310")
	b := expect(t, e.get(t, "/admin/respaldos"), 200, "Sin dato", "no terminó bien")
	if strings.Contains(b, "5 MB") {
		t.Error("enseña el tamaño de un respaldo anterior como si fuera el último")
	}

	if w := e.cpost(t, "/admin/respaldos", nil); w.Code != http.StatusSeeOther {
		t.Fatalf("pedir: %d %s", w.Code, body(w))
	}
	if _, err := os.Stat(pedido); err != nil {
		t.Fatalf("no quedó el pedido: %v", err)
	}
	expect(t, e.get(t, "/admin/respaldos"), 200, "todavía no ha empezado")
	var n int
	if err := e.pl.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'instance.backup.requested'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("auditoría del pedido: %d %v", n, err)
	}

	// La última verificación se dice con su motivo, sin el nombre del archivo que falta.
	anota("verificacion", "1766000400 NO jighub-x: faltan archivos (el primero, acme/secreto.pdf)")
	if b := expect(t, e.get(t, "/admin/respaldos"), 200, "Última verificación", "no salió bien (jighub-x: faltan archivos)"); strings.Contains(b, "secreto.pdf") {
		t.Error("enseña el nombre de un archivo")
	}

	// Donde nadie recoge pedidos (Helm) no hay botón ni se escribe nada.
	t.Setenv("JIGHUB_BACKUP_REQUEST_FILE", "")
	b = expect(t, e.get(t, "/admin/respaldos"), 200, "no se puede pedir un respaldo desde la web")
	if strings.Contains(b, "Pedir uno ahora") {
		t.Error("ofrece pedir donde nadie lo recoge")
	}
	if w := e.cpost(t, "/admin/respaldos", nil); w.Code != http.StatusNotFound {
		t.Errorf("pedir sin quien lo recoja: %d", w.Code)
	}
}
