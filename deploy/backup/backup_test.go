// Los casos de espacio de backup.sh, con un disco, una base y un pg_dump de mentira.
package backup_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const mb = 1024 // en KB

// disco es el escenario: tamaños en KB.
type disco struct {
	total, otros int // volumen y lo que ocupan datos ajenos a los respaldos
	base, copia  int // tamaño de la base en el origen y de lo que escribe pg_dump

	raiz string
}

func nuevoDisco(t *testing.T, d disco) *disco {
	t.Helper()
	for _, programa := range []string{"bash", "sha256sum"} {
		if _, err := exec.LookPath(programa); err != nil {
			t.Skipf("sin %s", programa)
		}
	}
	d.raiz = t.TempDir()
	for _, dir := range []string{"copias", "estado", "bin"} {
		if err := os.Mkdir(filepath.Join(d.raiz, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	falsos := map[string]string{
		// El libre baja con lo que de verdad ocupan las copias.
		"df": `usado=$(du -sk "$BACKUP_DIR" | awk '{ print $1 }')
echo "Filesystem 1024-blocks Used Available Capacity Mounted on"
echo "falso $FALSO_TOTAL 0 $((FALSO_TOTAL - FALSO_OTROS - usado)) 0% /"`,
		"psql": `case "$*" in *pg_database_size*) echo "$FALSO_BASE" ;; *) echo 1 ;; esac`,
		"pg_dump": `for a in "$@"; do case "$a" in --file=*) f=${a#--file=} ;; esac; done
dd if=/dev/zero of="$f" bs=1024 count="$FALSO_COPIA" 2>/dev/null`,
		"pg_restore": `exit 0`,
	}
	for nombre, cuerpo := range falsos {
		if err := os.WriteFile(filepath.Join(d.raiz, "bin", nombre), []byte("#!/bin/sh\n"+cuerpo+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return &d
}

// viejas crea n copias buenas de kb cada una, con fechas de enero.
func (d *disco) viejas(t *testing.T, n, kb int) {
	t.Helper()
	for i := 1; i <= n; i++ {
		dir := filepath.Join(d.raiz, "copias", fmt.Sprintf("jighub-202601%02dT000000Z", i))
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "jighub.pgdump"), make([]byte, kb*1024), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func (d *disco) respaldar(t *testing.T) (codigo int, salida string) {
	t.Helper()
	cmd := exec.Command("bash", "backup.sh", "once")
	cmd.Env = []string{
		"PATH=" + filepath.Join(d.raiz, "bin") + ":" + os.Getenv("PATH"),
		"BACKUP_DIR=" + filepath.Join(d.raiz, "copias"),
		"BACKUP_STATUS_DIR=" + filepath.Join(d.raiz, "estado"),
		"BACKUP_KEEP=7",
		"JIG_HOME=" + filepath.Join(d.raiz, "no-hay-jigd"),
		"JIGHUB_DATA=" + filepath.Join(d.raiz, "no-hay-datos"),
		fmt.Sprintf("FALSO_TOTAL=%d", d.total), fmt.Sprintf("FALSO_OTROS=%d", d.otros),
		fmt.Sprintf("FALSO_BASE=%d", d.base), fmt.Sprintf("FALSO_COPIA=%d", d.copia),
	}
	out, err := cmd.CombinedOutput()
	if err != nil && cmd.ProcessState == nil {
		t.Fatal(err)
	}
	return cmd.ProcessState.ExitCode(), string(out)
}

// copias devuelve las carpetas de respaldo, también las que quedaran a medias, de la más vieja a la más nueva.
func (d *disco) copias(t *testing.T) []string {
	t.Helper()
	rutas, err := filepath.Glob(filepath.Join(d.raiz, "copias", "jighub-*"))
	if err != nil {
		t.Fatal(err)
	}
	for i := range rutas {
		rutas[i] = filepath.Base(rutas[i])
	}
	return rutas
}

func TestDiscoLlenoPorOtrosNoBorraNada(t *testing.T) {
	// Libres 8 MB; borrando las 3 borrables serían 11 y hacen falta 15 de reserva y la copia.
	d := nuevoDisco(t, disco{total: 100 * mb, otros: 87 * mb, base: mb, copia: mb})
	d.viejas(t, 5, mb)
	codigo, salida := d.respaldar(t)
	if codigo != 3 {
		t.Fatalf("salió con %d, se esperaba 3\n%s", codigo, salida)
	}
	if c := d.copias(t); len(c) != 5 || c[0] != "jighub-20260101T000000Z" {
		t.Fatalf("se tocaron las copias: %v\n%s", c, salida)
	}
}

func TestCopiaGrandeSeHaceAunquePaseDelTope(t *testing.T) {
	// 3 copias de 20 MB son el 60 % del disco, sobre el tope del 35 %: se copia igual y después quedan 2.
	d := nuevoDisco(t, disco{total: 100 * mb, base: 20 * mb, copia: 20 * mb})
	d.viejas(t, 2, 20*mb)
	codigo, salida := d.respaldar(t)
	if codigo != 0 {
		t.Fatalf("salió con %d\n%s", codigo, salida)
	}
	c := d.copias(t)
	if len(c) != 2 || c[0] != "jighub-20260102T000000Z" {
		t.Fatalf("se esperaban la segunda vieja y la nueva: %v\n%s", c, salida)
	}
	if strings.Contains(salida, "no cabe sin borrar") {
		t.Fatalf("borró antes de copiar habiendo sitio\n%s", salida)
	}
}

func TestSiSoloAsiCabeBorraAntesDeCopiar(t *testing.T) {
	// Libres 20 MB; con la reserva de 15 y una copia de 22 hay que borrar la más vieja antes.
	d := nuevoDisco(t, disco{total: 100 * mb, base: mb, copia: 20 * mb})
	d.viejas(t, 4, 20*mb)
	codigo, salida := d.respaldar(t)
	if codigo != 0 {
		t.Fatalf("salió con %d\n%s", codigo, salida)
	}
	if !strings.Contains(salida, "no cabe sin borrar jighub-20260101T000000Z") || strings.Contains(salida, "no cabe sin borrar jighub-20260102") {
		t.Fatalf("antes de copiar tenía que borrar solo la más vieja\n%s", salida)
	}
	if c := d.copias(t); len(c) != 2 {
		t.Fatalf("quedan %v\n%s", c, salida)
	}
}

func TestDatosMultiplicadosSeVenEnElOrigen(t *testing.T) {
	// Las copias anteriores pesan 1 MB, pero la base ya pesa 90: no se copia ni se borra.
	d := nuevoDisco(t, disco{total: 100 * mb, base: 90 * mb, copia: 90 * mb})
	d.viejas(t, 4, mb)
	codigo, salida := d.respaldar(t)
	if codigo != 3 {
		t.Fatalf("salió con %d, se esperaba 3\n%s", codigo, salida)
	}
	if c := d.copias(t); len(c) != 4 {
		t.Fatalf("se tocaron las copias: %v\n%s", c, salida)
	}
}

func TestAvisaDeLosDiasQueQuedan(t *testing.T) {
	d := nuevoDisco(t, disco{total: 100 * mb, otros: 40 * mb, base: 10 * mb, copia: 10 * mb})
	d.viejas(t, 2, 10*mb)
	// Hace dos días sobraban 35 MB; ahora unos 15.
	antes := fmt.Sprintf("%d %d\n", time.Now().Add(-48*time.Hour).Unix(), 35*mb)
	if err := os.WriteFile(filepath.Join(d.raiz, "copias", ".holgura"), []byte(antes), 0o644); err != nil {
		t.Fatal(err)
	}
	codigo, salida := d.respaldar(t)
	if codigo != 0 {
		t.Fatalf("salió con %d\n%s", codigo, salida)
	}
	aviso, err := os.ReadFile(filepath.Join(d.raiz, "estado", "aviso_sitio"))
	if err != nil || !strings.Contains(string(aviso), "días de sitio para respaldos") {
		t.Fatalf("sin aviso de días: %q %v\n%s", aviso, err, salida)
	}
}
