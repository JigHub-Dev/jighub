package tasks_test

import (
	"testing"

	"jighub/internal/tasks"
)

func TestAvisoDeDespliegueSinDeclarar(t *testing.T) {
	for _, c := range []struct {
		name, run, env string
		warns          bool
	}{
		{"deploy", "./subir.sh", "", true},
		{"subir", "bash deploy/actualizar.sh", "", true},
		{"Despliegue-web", "make", "", true},
		{"subir", "source deploy/avisar-despliegue.sh", "", true},
		{"publicar", "./desplegar.sh", "", true},
		{"deploy", "./subir.sh", "produccion", false},
		{"pruebas", "go test ./...", "", false},
	} {
		d := tasks.Definition{Name: c.name, Run: c.run, Environment: c.env}
		if got := d.DeployWarning() != ""; got != c.warns {
			t.Errorf("%+v: aviso %v", c, got)
		}
	}
}
