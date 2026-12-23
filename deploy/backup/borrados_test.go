// Restaurar enseña los proyectos borrados del todo que volverían y deja salvar uno, con un respaldo y un pg_restore de mentira.
package backup_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/purgados"
)

func TestRestaurarEnsenaYSalvaLosBorrados(t *testing.T) {
	for _, programa := range []string{"bash", "sha256sum"} {
		if _, err := exec.LookPath(programa); err != nil {
			t.Skipf("sin %s", programa)
		}
	}
	raiz := t.TempDir()
	copia, datos := filepath.Join(raiz, "jighub-20260101T000000Z"), filepath.Join(raiz, "datos")
	for _, dir := range []string{copia, datos, filepath.Join(raiz, "bin")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	escribir := func(ruta, texto string, modo os.FileMode) {
		t.Helper()
		if err := os.WriteFile(ruta, []byte(texto), modo); err != nil {
			t.Fatal(err)
		}
	}
	org, uno, dos, despues := uuid.NewString(), uuid.New(), uuid.New(), uuid.New() // «despues» no está en el respaldo
	lista := ""
	for _, p := range []uuid.UUID{uno, dos, despues} {
		lista += "2026-01-02T10:00:00Z proyecto " + p.String() + ":abc;\n"
	}
	escribir(filepath.Join(datos, "purgados"), lista, 0o640)
	escribir(filepath.Join(copia, "jighub.pgdump"), "volcado", 0o644)
	filas := fmt.Sprintf("COPY public.organizations (id, slug) FROM stdin;\n%s\tacme\n\\.\n"+
		"COPY public.projects (id, org_id, slug) FROM stdin;\n%s\t%s\tuno\n%s\t%s\tdos\n\\.\n", org, uno, org, dos, org)
	escribir(filepath.Join(raiz, "filas"), filas, 0o644)
	escribir(filepath.Join(raiz, "bin", "pg_restore"), "#!/bin/sh\ncat \""+filepath.Join(raiz, "filas")+"\"\n", 0o755)
	suma := exec.Command("bash", "-c", "sha256sum jighub.pgdump >MANIFEST.sha256")
	suma.Dir = copia
	if out, err := suma.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	restaurar := func(args ...string) (string, error) {
		cmd := exec.Command("bash", append([]string{"restore.sh"}, args...)...)
		cmd.Env = []string{"PATH=" + filepath.Join(raiz, "bin") + ":" + os.Getenv("PATH"), "BACKUP_DIR=" + raiz, "JIGHUB_DATA=" + datos,
			"JIG_HOME=" + filepath.Join(raiz, "home"), fmt.Sprintf("JIGHUB_OWNER=%d:%d", os.Getuid(), os.Getgid())}
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	sinTocar := func(caso string) {
		t.Helper()
		if b, err := os.ReadFile(filepath.Join(datos, "purgados")); err != nil || string(b) != lista {
			t.Fatalf("%s: cambió la lista: %q %v", caso, b, err)
		}
	}

	out, err := restaurar("--lista", copia)
	if err != nil || !strings.Contains(out, uno.String()+"  acme/uno") || !strings.Contains(out, dos.String()+"  acme/dos") || strings.Contains(out, despues.String()) {
		t.Fatalf("enseñar: %v\n%s", err, out)
	}
	sinTocar("enseñar")
	// Sin la frase se cancela, y la lista ya se enseñó.
	if out, err = restaurar(copia, "--solo", "descargas"); err == nil || !strings.Contains(out, "acme/uno") {
		t.Errorf("sin confirmar: %v\n%s", err, out)
	}
	for caso, args := range map[string][]string{
		"sin quién":          {"--confirmado", copia, "--salvar", uno.String()},
		"otro identificador": {"--confirmado", copia, "--salvar", uuid.NewString(), "--por", "ana"},
		"por nombre":         {"--confirmado", copia, "--salvar", "acme/uno", "--por", "ana"},
	} {
		if out, err := restaurar(args...); err == nil {
			t.Errorf("%s: se aceptó\n%s", caso, out)
		}
		sinTocar(caso)
	}

	if out, err = restaurar("--confirmado", copia, "--solo", "descargas", "--salvar", uno.String(), "--por", "ana"); err != nil {
		t.Fatalf("salvar: %v\n%s", err, out)
	}
	b, err := os.ReadFile(filepath.Join(datos, "purgados"))
	if err != nil {
		t.Fatal(err)
	}
	entries, halves, err := purgados.Parse(string(b))
	if err != nil || halves != 0 {
		t.Fatalf("%d %v: %s", halves, err, b)
	}
	quien := map[uuid.UUID]string{}
	for _, g := range purgados.Projects(entries) {
		quien[g.Project] = g.KeptBy
	}
	if len(quien) != 3 || quien[uno] != "ana" || quien[dos] != "" || quien[despues] != "" {
		t.Errorf("salvados: %v\n%s", quien, b)
	}
}
