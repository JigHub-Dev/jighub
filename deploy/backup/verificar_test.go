// verificar.sh con un PostgreSQL y un jig de mentira.
package backup_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

type verificacion struct {
	cuentas       string // usuarios|organizaciones|proyectos|migraciones de la base restaurada
	nombrados     string // los archivos que la base nombra: tipo|bytes|clave, por línea
	restaura      string // código con el que sale pg_restore
	crea          string // código con el que sale «create database»
	proyectoJigd  bool   // el almacén de jigd respaldado trae un proyecto
	antesConGente bool   // hay un respaldo anterior con cuentas
}

func TestVerificarElRespaldo(t *testing.T) {
	for _, programa := range []string{"bash", "sha256sum"} {
		if _, err := exec.LookPath(programa); err != nil {
			t.Skipf("sin %s", programa)
		}
	}
	const paquete = "paquete|3|packages/p/f\n"
	casos := []struct {
		nombre string
		v      verificacion
		codigo int
		motivo string
	}{
		{"bien", verificacion{cuentas: "2|1|1|5", nombrados: paquete, proyectoJigd: true}, 0, "2 cuentas, 1 proyectos, 1 archivos"},
		{"falta un paquete", verificacion{cuentas: "2|1|1|5", nombrados: "paquete|3|packages/p/otro\n"}, 1, "packages/p/otro"},
		{"un adjunto recortado", verificacion{cuentas: "2|1|1|5", nombrados: "adjunto|9|packages/p/f\n"}, 1, "faltan o no miden"},
		{"solo falta una descarga", verificacion{cuentas: "2|1|1|5", nombrados: "descarga|3|releases/no-esta\n"}, 0, "prepararlas de nuevo"},
		{"instalación nueva", verificacion{cuentas: "0|0|0|5"}, 0, "0 cuentas"},
		{"se vaciaron las cuentas", verificacion{cuentas: "0|1|0|5", antesConGente: true}, 1, "users está vacía"},
		{"sin organizaciones", verificacion{cuentas: "2|0|0|5"}, 1, "organizations está vacía"},
		{"sin proyectos y jigd tampoco", verificacion{cuentas: "2|1|0|5"}, 0, "0 proyectos"},
		{"sin proyectos y jigd sí", verificacion{cuentas: "2|1|0|5", proyectoJigd: true}, 1, "projects está vacía"},
		{"el volcado no entra", verificacion{cuentas: "2|1|1|5", restaura: "1"}, 1, "la base no se restaura"},
		{"sin permiso para crear la base", verificacion{cuentas: "2|1|1|5", crea: "1"}, 3, "sin verificar"},
	}
	for _, c := range casos {
		t.Run(c.nombre, func(t *testing.T) {
			if c.v.restaura == "" {
				c.v.restaura = "0"
			}
			if c.v.crea == "" {
				c.v.crea = "0"
			}
			raiz := t.TempDir()
			copia, estado := filepath.Join(raiz, "jighub-20260102T000000Z"), filepath.Join(raiz, "estado")
			escribir := func(ruta, texto string, modo os.FileMode) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(ruta), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(ruta, []byte(texto), modo); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.MkdirAll(estado, 0o755); err != nil {
				t.Fatal(err)
			}
			escribir(filepath.Join(copia, "jighub.pgdump"), "volcado", 0o644)
			escribir(filepath.Join(copia, "jighub-archivos", "packages", "p", "f"), "abc", 0o644)
			if c.v.proyectoJigd {
				escribir(filepath.Join(copia, "jigd", "jig-backup-1", "projects", "uno", "project.json"), "{}", 0o644)
			}
			suma := exec.Command("bash", "-c", "find . -type f ! -name MANIFEST.sha256 -print0 | xargs -0 sha256sum >MANIFEST.sha256")
			suma.Dir = copia
			if out, err := suma.CombinedOutput(); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			if c.v.antesConGente {
				escribir(filepath.Join(raiz, "jighub-20260101T000000Z", "INFO.txt"), "usuarios: 3\n", 0o644)
			}
			escribir(filepath.Join(raiz, "nombrados"), c.v.nombrados, 0o644)
			registro := filepath.Join(raiz, "registro")
			for programa, cuerpo := range map[string]string{
				"psql": `echo "psql $*" >>"$REGISTRO"
db=""; antes=""
for a in "$@"; do [ "$antes" != -d ] || db="$a"; antes="$a"; done
case "$*" in
  *pg_database_size*) echo 1 ;;
  *"create database"*) exit "$CREA" ;;
  *"drop database"*) ;;
  *"select current_database()"*) echo "$db" ;;
  *"from users"*) echo "$CUENTAS" ;;
  *release_attachments*) cat "$NOMBRADOS" ;;
esac`,
				"pg_restore": `echo "pg_restore $*" >>"$REGISTRO"; exit "$RESTAURA"`,
				"jig":        `echo "jig $*" >>"$REGISTRO"`,
			} {
				escribir(filepath.Join(raiz, "bin", programa), "#!/bin/sh\n"+cuerpo+"\n", 0o755)
			}
			entorno := []string{"PATH=" + filepath.Join(raiz, "bin") + ":" + os.Getenv("PATH"), "REGISTRO=" + registro,
				"BACKUP_DIR=" + raiz, "BACKUP_STATUS_DIR=" + estado, "BACKUP_MIN_FREE_PCT=0", "PGDATABASE=jighub",
				"CUENTAS=" + c.v.cuentas, "NOMBRADOS=" + filepath.Join(raiz, "nombrados"), "RESTAURA=" + c.v.restaura, "CREA=" + c.v.crea}
			cmd := exec.Command("bash", "verificar.sh")
			cmd.Env = entorno
			out, err := cmd.CombinedOutput()
			if err != nil && cmd.ProcessState == nil {
				t.Fatal(err)
			}
			if codigo := cmd.ProcessState.ExitCode(); codigo != c.codigo {
				t.Fatalf("salió con %d, se esperaba %d\n%s", codigo, c.codigo, out)
			}

			lee := func(nombre string) string {
				b, _ := os.ReadFile(filepath.Join(estado, nombre))
				return string(b)
			}
			dicho := map[int]string{0: " SI ", 1: " NO ", 3: " NO sin verificar: "}[c.codigo]
			if r := lee("verificacion"); !strings.Contains(r, dicho) || !strings.Contains(r, c.motivo) {
				t.Errorf("verificacion: %q, se esperaba %q y %q", r, dicho, c.motivo)
			}
			if ok, fallo := lee("restauracion_ok") != "", lee("restauracion_fallo") != ""; ok != (c.codigo == 0) || fallo != (c.codigo == 1) {
				t.Errorf("marcas: ok=%v fallo=%v\n%s", ok, fallo, out)
			}

			// Nada de lo que crea, restaura o borra lleva otro nombre que el de la temporal.
			hecho, _ := os.ReadFile(registro)
			temporal := regexp.MustCompile(`(create database|drop database if exists|--dbname=|-d) ?"?([A-Za-z0-9_]+)`)
			for _, m := range temporal.FindAllStringSubmatch(string(hecho), -1) {
				if m[2] != "postgres" && !strings.HasPrefix(m[2], "jighub_verif_") {
					t.Errorf("toca la base %q:\n%s", m[2], hecho)
				}
			}
			if borra := strings.Contains(string(hecho), "drop database"); borra != (c.v.crea == "0") {
				t.Errorf("solo se borra lo creado (borra=%v):\n%s", borra, hecho)
			}

			if c.codigo != 1 {
				return
			}
			// La restauración de prueba de backup.sh no mira los archivos: no puede quitar este fallo.
			ensayo := exec.Command("bash", "backup.sh", "ensayo")
			ensayo.Env = entorno
			if out, err := ensayo.CombinedOutput(); err != nil || lee("restauracion_fallo") == "" {
				t.Errorf("el ensayo quitó el fallo: %v\n%s", err, out)
			}
		})
	}
}

// Apagado por omisión; encendido, corre tras el respaldo y no cambia cómo sale este.
func TestVerificarTrasElRespaldoEsOpcional(t *testing.T) {
	for _, extra := range []string{"BACKUP_VERIFICAR=0", "BACKUP_VERIFICAR=1"} {
		d := nuevoDisco(t, disco{total: 100 * mb, base: mb, copia: mb})
		codigo, salida := d.respaldar(t, extra)
		if codigo != 0 {
			t.Fatalf("%s: el respaldo salió con %d\n%s", extra, codigo, salida)
		}
		_, err := os.Stat(filepath.Join(d.raiz, "estado", "verificacion"))
		if corrio := err == nil; corrio != (extra == "BACKUP_VERIFICAR=1") {
			t.Errorf("%s: corrió=%v\n%s", extra, corrio, salida)
		}
	}
}
