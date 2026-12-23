package integridad

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestArchivosViejos(t *testing.T) {
	dir := t.TempDir()
	proyecto := uuid.New()
	antiguo := time.Now().Add(-2 * edadSobrante)
	pon := func(cuando time.Time, partes ...string) {
		t.Helper()
		ruta := filepath.Join(append([]string{dir}, partes...)...)
		if err := os.MkdirAll(filepath.Dir(ruta), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(ruta, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(ruta, cuando, cuando); err != nil {
			t.Fatal(err)
		}
	}
	pon(antiguo, "releases", proyecto.String(), "v", "viejo")
	pon(time.Now(), "releases", proyecto.String(), "v", "nuevo")
	pon(antiguo, "packages", "tmp", "a-medias")
	pon(antiguo, "importaciones", "clon")

	// Solo lo viejo: ni lo reciente, ni packages/tmp, ni otras carpetas.
	claves, err := archivosViejos(context.Background(), dir, time.Now().Add(-edadSobrante))
	quiero := filepath.Join("releases", proyecto.String(), "v", "viejo")
	if err != nil || !slices.Equal(claves, []string{quiero}) {
		t.Fatalf("%v %v", claves, err)
	}
	if duenoDe(quiero) != proyecto || duenoDe("packages/suelto") != uuid.Nil {
		t.Error("el dueño sale de la ruta")
	}
	if vacias, err := archivosViejos(context.Background(), t.TempDir(), time.Now()); err != nil || len(vacias) != 0 {
		t.Errorf("sin carpetas: %v %v", vacias, err)
	}
}

func TestEscribirSobrantesSinNombres(t *testing.T) {
	g := Grupo{Key: SobraEnJig, Name: "n", Remedy: "r"}
	g.anota(Problema{Problem: Sobra, Donde: "secreto"}, false)
	var sin, con strings.Builder
	Escribir(&sin, Informe{OK: true, Complete: true, Groups: []Grupo{g}}, false)
	Escribir(&con, Informe{OK: true, Complete: true, Groups: []Grupo{g}}, true)
	if strings.Contains(sin.String(), "secreto") || strings.Contains(sin.String(), uuid.Nil.String()) {
		t.Errorf("sin nombres:\n%s", sin.String())
	}
	if !strings.Contains(con.String(), "sobra: secreto") {
		t.Errorf("con nombres:\n%s", con.String())
	}
}
