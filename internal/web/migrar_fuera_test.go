package web_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/migrate"
	"jighub/internal/store"
)

// La pantalla de la migración enseña lo que la subida dejó fuera, como texto: la ruta la mandó un cliente.
func TestLaPantallaDeLaMigracionEnseñaLoQueNoSubio(t *testing.T) {
	o := newEnsOrigin(t, "github")
	r := newEnsRun(t, o)
	r.w.srv.SetMigrations(r.mig)
	id := r.start(t)
	if state := r.drive(t, context.Background(), id); state != migrate.StDone {
		t.Fatalf("estado %s\n%s", state, r.notes(t, id))
	}
	path := "/migraciones/" + id.String()
	if body := r.w.get(t, path).Body.String(); strings.Contains(body, `id="mig-fuera"`) {
		t.Fatal("sin nada fuera no hay apartado")
	}
	if err := migrate.SaveLeftOut(context.Background(), r.w.q.(*store.Queries), r.w.project.ID, 1,
		[]migrate.LeftOutFile{{Path: "<script>alert(1)</script>.bin", Why: "demasiado grande"}}); err != nil {
		t.Fatal(err)
	}
	body := r.w.get(t, path).Body.String()
	for _, want := range []string{`id="mig-fuera"`, "Archivos que no subieron", "&lt;script&gt;alert(1)&lt;/script&gt;.bin", "demasiado grande"} {
		if !strings.Contains(body, want) {
			t.Errorf("falta %q", want)
		}
	}
	if strings.Contains(body, "<script>alert(1)") {
		t.Error("la ruta sale como HTML")
	}
}
