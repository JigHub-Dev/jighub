package migrate_test

import (
	"fmt"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/migrate"
	"jighub/internal/store"
)

// La lista se suma sin duplicar, se recorta, y solo la ve quien puede cambiar los ajustes del proyecto.
func TestLoQueNoSubio(t *testing.T) {
	e := newEnv(t)
	m := store.Migration{ProjectID: &e.proj.ID, OrgID: e.org.ID}
	save := func(total int, files ...migrate.LeftOutFile) {
		t.Helper()
		if err := migrate.SaveLeftOut(e.ctx, e.q, e.proj.ID, total, files); err != nil {
			t.Fatal(err)
		}
	}
	admin := func() migrate.LeftOut {
		t.Helper()
		out, ok, err := e.svc.LeftOut(e.ctx, authz.ActorOf(e.admin), m)
		if err != nil || !ok {
			t.Fatalf("quien ajusta el proyecto no la ve: %v %v", ok, err)
		}
		return out
	}
	if _, ok, err := e.svc.LeftOut(e.ctx, authz.ActorOf(e.admin), m); ok || err != nil {
		t.Fatalf("sin nada fuera no hay apartado: %v %v", ok, err)
	}
	save(2, migrate.LeftOutFile{Path: "datos.bin", Why: "grande"}, migrate.LeftOutFile{Path: strings.Repeat("a", 900) + "\u202e", Why: strings.Repeat("ñ", 900)})
	save(2, migrate.LeftOutFile{Path: "datos.bin", Why: "grande"}) // repetir la subida no duplica
	save(1, migrate.LeftOutFile{Path: "otro\x00.bin", Why: "x"})
	got := admin()
	if got.Total != 3 || len(got.Files) != 3 || len([]rune(got.Files[1].Path)) != 500 || len([]rune(got.Files[1].Why)) != 200 || got.Files[2].Path != "otro\uFFFD.bin" {
		t.Fatalf("%d %+v", got.Total, got.Files)
	}
	many := make([]migrate.LeftOutFile, 1200)
	for i := range many {
		many[i] = migrate.LeftOutFile{Path: fmt.Sprintf("f%d", i), Why: "x"}
	}
	save(5000, many...)
	if got := admin(); got.Total != 5000 || len(got.Files) != 1000 {
		t.Fatalf("tope: %d %d", got.Total, len(got.Files))
	}
	if out, ok, err := e.svc.LeftOut(e.ctx, authz.ActorOf(e.lector), m); ok || err != nil || len(out.Files) != 0 {
		t.Fatalf("quien no ajusta el proyecto la ve: %v %v", ok, err)
	}
}
