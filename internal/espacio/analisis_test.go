package espacio_test

import (
	"context"
	"testing"

	"jighub/internal/espacio"
)

// Los informes de análisis guardados cuentan en el espacio de quien tiene el proyecto, junto a las comprobaciones de CI.
func TestLosInformesDeAnalisisCuentanEnElEspacio(t *testing.T) {
	e := newEnv(t, 5)
	ana := e.person("ana")
	app := e.project(e.org("ana", "gratis", ana), "app")
	e.exec(`INSERT INTO analysis_report (project_id, tx, kind, tool, bytes) VALUES ($1, 1, 'sarif', 'a', $2)`, app.ID, mb)
	ov, err := e.svc.Overview(context.Background(), espacio.Person(ana.ID))
	if err != nil {
		t.Fatal(err)
	}
	if ov.Used() != mb || ov.Other.Checks != mb {
		t.Fatalf("informes: %d %+v", ov.Used(), ov.Other)
	}
}
