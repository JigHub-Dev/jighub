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
		"pg_dump": `for a in "$@"; do case "$a" in --file=*) f=${a#--file=} ;; --format=directory) carpeta=1 ;; esac; done
[ -z "$carpeta" ] || { mkdir "$f"; f="$f/3000.dat.zst"; }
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

func (d *disco) respaldar(t *testing.T, extra ...string) (codigo int, salida string) {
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
	cmd.Env = append(cmd.Env, extra...)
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

// Con el número, el tope y el libre en los extremos se quedan las 2 más nuevas, la última con usuarios y las nombradas.
func TestLaPodaNoBorraLoQueSeConserva(t *testing.T) {
	for _, extra := range []string{"BACKUP_KEEP=0", "BACKUP_KEEP=1", "BACKUP_KEEP=abc", "BACKUP_MAX_PCT=0"} {
		d := nuevoDisco(t, disco{total: 100 * mb, base: mb, copia: mb})
		d.viejas(t, 5, mb)
		for _, i := range []int{3, 4, 5} {
			info := filepath.Join(d.raiz, "copias", fmt.Sprintf("jighub-202601%02dT000000Z", i), "INFO.txt")
			if err := os.WriteFile(info, []byte("usuarios: 0\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		codigo, salida := d.respaldar(t, extra, "BACKUP_CONSERVAR=jighub-20260101T000000Z:")
		if codigo != 0 {
			t.Fatalf("%s: salió con %d\n%s", extra, codigo, salida)
		}
		// La nueva tiene usuarios (el psql de mentira contesta 1), así que la última con usuarios es ella.
		c := d.copias(t)
		if len(c) != 3 || c[0] != "jighub-20260101T000000Z" || c[1] != "jighub-20260105T000000Z" {
			t.Fatalf("%s: quedaron %v\n%s", extra, c, salida)
		}
	}
}

func TestSinSitioNoBorraLaUltimaConUsuarios(t *testing.T) {
	// La copia nueva solo cabría borrando la primera, que es la única con usuarios: no se borra nada ni se copia.
	d := nuevoDisco(t, disco{total: 100 * mb, otros: 30 * mb, base: 30 * mb, copia: 30 * mb})
	d.viejas(t, 3, 10*mb)
	for _, i := range []int{2, 3} {
		info := filepath.Join(d.raiz, "copias", fmt.Sprintf("jighub-202601%02dT000000Z", i), "INFO.txt")
		if err := os.WriteFile(info, []byte("usuarios: 0\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	codigo, salida := d.respaldar(t)
	if c := d.copias(t); codigo != 3 || len(c) != 3 {
		t.Fatalf("salió con %d y quedaron %v\n%s", codigo, c, salida)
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

// holguras apunta lo que sobraba cada uno de los últimos días, en MB y del más viejo a ayer.
func (d *disco) holguras(t *testing.T, sobraba ...int) {
	t.Helper()
	var lineas strings.Builder
	for i, v := range sobraba {
		fmt.Fprintf(&lineas, "%d %d\n", time.Now().Add(-time.Duration(len(sobraba)-i)*24*time.Hour).Unix(), v*mb)
	}
	if err := os.WriteFile(filepath.Join(d.raiz, "copias", ".holgura"), []byte(lineas.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Un disco que se llenó de golpe una vez (instalar, compilar) no anuncia que se acaba en unos días.
func TestUnSaltoDeUnaVezNoDaDias(t *testing.T) {
	d := nuevoDisco(t, disco{total: 100 * mb, otros: 40 * mb, base: 10 * mb, copia: 10 * mb})
	d.viejas(t, 2, 10*mb)
	d.holguras(t, 54, 54, 54) // ahora sobran unos 14
	codigo, salida := d.respaldar(t)
	if codigo != 0 {
		t.Fatalf("salió con %d\n%s", codigo, salida)
	}
	if aviso, err := os.ReadFile(filepath.Join(d.raiz, "estado", "aviso_sitio")); err == nil {
		t.Fatalf("avisó por un salto: %q\n%s", aviso, salida)
	}
}

func TestAvisaDeLosDiasQueQuedan(t *testing.T) {
	d := nuevoDisco(t, disco{total: 100 * mb, otros: 40 * mb, base: 10 * mb, copia: 10 * mb})
	d.viejas(t, 2, 10*mb)
	d.holguras(t, 44, 34, 24) // ahora sobran unos 14: mengua 10 MB al día
	codigo, salida := d.respaldar(t)
	if codigo != 0 {
		t.Fatalf("salió con %d\n%s", codigo, salida)
	}
	aviso, err := os.ReadFile(filepath.Join(d.raiz, "estado", "aviso_sitio"))
	if err != nil || !strings.Contains(string(aviso), "días de sitio para respaldos") {
		t.Fatalf("sin aviso de días: %q %v\n%s", aviso, err, salida)
	}
}

// Lo que no cambió entre dos respaldos está una sola vez en disco, y cada uno sigue entero.
func TestLoQueNoCambiaSeGuardaUnaVez(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("sin python3")
	}
	d := nuevoDisco(t, disco{total: 100 * mb, base: mb, copia: mb})
	datos, hogar := filepath.Join(d.raiz, "datos"), filepath.Join(d.raiz, "hogar")
	for ruta, texto := range map[string]string{
		"datos/releases/p/r/adjunto": "paquete", "datos/packages/p/paquete.tgz": "igual", "datos/packages/tmp/a-medias": "x",
		"hogar/projects/uno/project.json": "{}", "hogar/projects/dos/project.json": "{}",
		"datos/runs/p/r/registro": "igual", "instalador/install.sh": "x", "instalador/descargas/jig/1/jig.tar.gz": "paquete", "datos/subidas/s/a-medias": "x", "datos/secret.key": "x",
	} {
		ruta = filepath.Join(d.raiz, ruta)
		if err := os.MkdirAll(filepath.Dir(ruta), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(ruta, []byte(texto), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// jig de mentira: «backup <destino> --project <p>», con un blob que no cambia.
	jig := `#!/bin/sh
d="$2/jig-backup-$(date +%s)-$4"
mkdir -p "$d/projects/$4/blobs/ab"
echo blob >"$d/projects/$4/blobs/ab/cd"
printf '{"format":1,"projects":[{"name":"%s","tip":1}],"home_dirs":[]}' "$4" >"$d/MANIFEST.json"
`
	if err := os.WriteFile(filepath.Join(d.raiz, "bin", "jig"), []byte(jig), 0o755); err != nil {
		t.Fatal(err)
	}
	// pg_dump de mentira: en formato carpeta numera cada tabla por objeto, y el número cambia cuando el esquema gana otro antes.
	pgDump := `#!/bin/sh
for a in "$@"; do case "$a" in --file=*) f=${a#--file=} ;; --format=directory) carpeta=1 ;; --compress=zstd*) z=.zst ;; esac; done
[ -n "$carpeta" ] || { echo "todo-$$" >"$f"; exit 0; }
mkdir "$f"; n=$(date +%s)
echo quieta >"$f/$n.dat$z"; echo "cambia-$n" >"$f/$((n + 1)).dat$z"; echo "indice-$n" >"$f/toc.dat"
`
	if err := os.WriteFile(filepath.Join(d.raiz, "bin", "pg_dump"), []byte(pgDump), 0o755); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		if i > 0 {
			time.Sleep(1100 * time.Millisecond) // el nombre del respaldo lleva el segundo
		}
		cmd := exec.Command("bash", "backup.sh", "once")
		cmd.Env = []string{"PATH=" + filepath.Join(d.raiz, "bin") + ":" + os.Getenv("PATH"),
			"BACKUP_DIR=" + filepath.Join(d.raiz, "copias"), "BACKUP_STATUS_DIR=" + filepath.Join(d.raiz, "estado"),
			"JIG_HOME=" + hogar, "JIGHUB_DATA=" + datos, "JIGHUB_DESCARGAS=" + filepath.Join(d.raiz, "instalador"),
			fmt.Sprintf("FALSO_TOTAL=%d", d.total), "FALSO_OTROS=0",
			fmt.Sprintf("FALSO_BASE=%d", d.base), fmt.Sprintf("FALSO_COPIA=%d", d.copia)}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	c := d.copias(t)
	if len(c) != 2 {
		t.Fatalf("copias: %v", c)
	}
	mismo := func(patron string) {
		var infos []os.FileInfo
		for _, copia := range c {
			rutas, err := filepath.Glob(filepath.Join(d.raiz, "copias", copia, patron))
			if err != nil || len(rutas) != 1 {
				t.Fatalf("%s en %s: %v %v", patron, copia, rutas, err)
			}
			info, err := os.Stat(rutas[0])
			if err != nil {
				t.Fatal(err)
			}
			infos = append(infos, info)
		}
		if !os.SameFile(infos[0], infos[1]) {
			t.Errorf("%s está dos veces en disco", patron)
		}
	}
	// La tabla que no cambió está una vez aunque pg_dump le haya puesto otro número.
	quietas := map[string]os.FileInfo{}
	for _, copia := range c {
		rutas, _ := filepath.Glob(filepath.Join(d.raiz, "copias", copia, "jighub.pgdump", "*.dat.zst"))
		for _, ruta := range rutas {
			if b, err := os.ReadFile(ruta); err == nil && string(b) == "quieta\n" {
				info, err := os.Stat(ruta)
				if err != nil {
					t.Fatal(err)
				}
				quietas[copia] = info
			}
		}
	}
	if len(quietas) != 2 || !os.SameFile(quietas[c[0]], quietas[c[1]]) {
		t.Errorf("la tabla que no cambió no está una sola vez: %d copias", len(quietas))
	}
	mismo("jighub-archivos/runs/p/r/registro")
	mismo("descargas/descargas/jig/1/jig.tar.gz")
	// El paquete del instalador que además es un adjunto de una versión está una sola vez.
	a, errA := os.Stat(filepath.Join(d.raiz, "copias", c[1], "descargas/descargas/jig/1/jig.tar.gz"))
	b2, errB := os.Stat(filepath.Join(d.raiz, "copias", c[1], "jighub-archivos/releases/p/r/adjunto"))
	if errA != nil || errB != nil || !os.SameFile(a, b2) {
		t.Errorf("el paquete del instalador y el adjunto igual están dos veces: %v %v", errA, errB)
	}
	// En una máquina sin instalador se repone, legible para quien lo sirve.
	repuesto := filepath.Join(d.raiz, "repuesto")
	cmd := exec.Command("bash", "restore.sh", "--confirmado", filepath.Join(d.raiz, "copias", c[1]), "--solo", "descargas")
	cmd.Env = []string{"PATH=" + filepath.Join(d.raiz, "bin") + ":" + os.Getenv("PATH"), "BACKUP_DIR=" + filepath.Join(d.raiz, "copias"),
		"JIGHUB_DATA=" + datos, "JIG_HOME=" + hogar, "JIGHUB_DESCARGAS=" + repuesto}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for ruta, modo := range map[string]os.FileMode{"descargas/jig/1": 0o055, "descargas/jig/1/jig.tar.gz": 0o044} {
		info, err := os.Stat(filepath.Join(repuesto, ruta))
		if err != nil || info.Mode().Perm()&modo != modo {
			t.Errorf("instalador repuesto, %s: %v %v", ruta, info, err)
		}
	}
	lista, err := exec.Command("tar", "-tzf", filepath.Join(d.raiz, "copias", c[1], "jighub-data.tar.gz")).Output()
	if err != nil || !strings.Contains(string(lista), "./secret.key") || strings.Contains(string(lista), "./runs") || strings.Contains(string(lista), "./subidas") {
		t.Errorf("el tar de los datos: %v\n%s", err, lista)
	}
	mismo("jighub-archivos/releases/p/r/adjunto")
	mismo("jighub-archivos/packages/p/paquete.tgz")
	mismo("jigd/jig-backup-*/projects/uno/blobs/ab/cd")
	mismo("jigd/jig-backup-*/projects/dos/blobs/ab/cd")
	if m, _ := filepath.Glob(filepath.Join(d.raiz, "copias", c[1], "jighub-archivos", "packages", "tmp", "*")); len(m) != 0 {
		t.Errorf("lleva subidas a medias: %v", m)
	}
	rutas, _ := filepath.Glob(filepath.Join(d.raiz, "copias", c[1], "jigd", "*", "MANIFEST.json"))
	if len(rutas) != 1 {
		t.Fatalf("un solo jig backup por respaldo: %v", rutas)
	}
	b, err := os.ReadFile(rutas[0])
	if err != nil || !strings.Contains(string(b), `"uno"`) || !strings.Contains(string(b), `"dos"`) {
		t.Errorf("el MANIFEST.json no nombra los dos proyectos: %s %v", b, err)
	}
}

// «--probar» restaura aparte y tira la prueba: nunca toca la base ni el hogar de jigd en uso.
func TestProbarRestauracion(t *testing.T) {
	for _, programa := range []string{"bash", "sha256sum"} {
		if _, err := exec.LookPath(programa); err != nil {
			t.Skipf("sin %s", programa)
		}
	}
	for nombre, falla := range map[string]bool{"bien": false, "el volcado no entra": true} {
		raiz := t.TempDir()
		copia := filepath.Join(raiz, "jighub-20260101T000000Z")
		for _, dir := range []string{filepath.Join(copia, "jigd"), filepath.Join(raiz, "bin"), filepath.Join(raiz, "home")} {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		for archivo, texto := range map[string]string{"jighub.pgdump": "volcado", "jigd/blob": "x"} {
			if err := os.WriteFile(filepath.Join(copia, archivo), []byte(texto), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		suma := exec.Command("bash", "-c", "sha256sum jighub.pgdump jigd/blob >MANIFEST.sha256")
		suma.Dir = copia
		if out, err := suma.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		salida := "0"
		if falla {
			salida = "1"
		}
		for programa, cuerpo := range map[string]string{
			"psql":       `echo "psql $*" >>"$REGISTRO"; echo "2 cuentas, 1 proyectos"`,
			"pg_restore": `echo "pg_restore $*" >>"$REGISTRO"; exit ` + salida,
			"jig":        `echo "jig $*" >>"$REGISTRO"`,
		} {
			if err := os.WriteFile(filepath.Join(raiz, "bin", programa), []byte("#!/bin/sh\n"+cuerpo+"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		registro := filepath.Join(raiz, "registro")
		cmd := exec.Command("bash", "restore.sh", "--probar", copia)
		cmd.Env = []string{"PATH=" + filepath.Join(raiz, "bin") + ":" + os.Getenv("PATH"), "REGISTRO=" + registro,
			"PGDATABASE=jighub", "JIG_HOME=" + filepath.Join(raiz, "home"), "BACKUP_DIR=" + raiz}
		out, err := cmd.CombinedOutput()
		hecho, _ := os.ReadFile(registro)
		if (err != nil) != falla {
			t.Errorf("%s: %v\n%s", nombre, err, out)
		}
		for _, linea := range strings.Split(strings.TrimSpace(string(hecho)), "\n") {
			if strings.Contains(linea, `database "jighub"`) || strings.Contains(linea, "--dbname=jighub ") || strings.Contains(linea, filepath.Join(raiz, "home")) {
				t.Errorf("%s: toca lo que está en uso: %s", nombre, linea)
			}
		}
		if !strings.Contains(string(hecho), `drop database if exists "jighub_prueba_`) {
			t.Errorf("%s: no borra la base de prueba:\n%s", nombre, hecho)
		}
	}
}

// «ensayo» prueba la copia más nueva y deja la marca que lee jighub; con una buena reciente no repite.
func TestEnsayoSemanal(t *testing.T) {
	for _, programa := range []string{"bash", "sha256sum"} {
		if _, err := exec.LookPath(programa); err != nil {
			t.Skipf("sin %s", programa)
		}
	}
	raiz := t.TempDir()
	copia, estado := filepath.Join(raiz, "jighub-20260101T000000Z"), filepath.Join(raiz, "estado")
	for _, dir := range []string{copia, estado, filepath.Join(raiz, "bin")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(copia, "jighub.pgdump"), []byte("volcado"), 0o644); err != nil {
		t.Fatal(err)
	}
	suma := exec.Command("bash", "-c", "sha256sum jighub.pgdump >MANIFEST.sha256")
	suma.Dir = copia
	if out, err := suma.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for programa, cuerpo := range map[string]string{
		"psql":       `case "$*" in *rolcreatedb*) echo t ;; *pg_database_size*) echo 1 ;; *) echo "2 cuentas" ;; esac`,
		"pg_restore": `exit "$(cat "$SALIDA")"`,
	} {
		if err := os.WriteFile(filepath.Join(raiz, "bin", programa), []byte("#!/bin/sh\n"+cuerpo+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	salida := filepath.Join(raiz, "salida")
	ensayar := func(codigo string) (string, error) {
		if err := os.WriteFile(salida, []byte(codigo), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("bash", "backup.sh", "ensayo")
		cmd.Env = []string{"PATH=" + filepath.Join(raiz, "bin") + ":" + os.Getenv("PATH"), "SALIDA=" + salida,
			"BACKUP_DIR=" + raiz, "BACKUP_STATUS_DIR=" + estado, "BACKUP_MIN_FREE_PCT=0", "JIG_HOME=" + filepath.Join(raiz, "home")}
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	existe := func(nombre string) bool {
		_, err := os.Stat(filepath.Join(estado, nombre))
		return err == nil
	}
	if out, err := ensayar("1"); err == nil || !existe("restauracion_fallo") || existe("restauracion_ok") {
		t.Fatalf("un fallo no quedó anotado: %v\n%s", err, out)
	}
	if out, err := ensayar("0"); err != nil || existe("restauracion_fallo") || !existe("restauracion_ok") {
		t.Fatalf("mientras falla se repite, y al salir bien se quita la marca: %v\n%s", err, out)
	}
	if out, err := ensayar("1"); err != nil || existe("restauracion_fallo") {
		t.Fatalf("con una buena reciente no toca repetir: %v\n%s", err, out)
	}
}

func TestAnotaTamanoYComprobacion(t *testing.T) {
	d := nuevoDisco(t, disco{total: 100 * mb, base: mb, copia: mb})
	codigo, salida := d.respaldar(t)
	if codigo != 0 {
		t.Fatalf("salió con %d\n%s", codigo, salida)
	}
	lee := func(nombre string) []string {
		b, err := os.ReadFile(filepath.Join(d.raiz, "estado", nombre))
		if err != nil {
			t.Fatal(err)
		}
		return strings.Fields(string(b))
	}
	info, ultimo := lee("last_success_info"), lee("last_success")
	if len(info) != 3 || info[0] != ultimo[0] || info[1] == "0" || info[2] != "comprobado" {
		t.Fatalf("last_success_info: %v (last_success %v)\n%s", info, ultimo, salida)
	}
}

// El bucle recoge el pedido de la web, una sola vez.
func TestElBucleRecogeElPedido(t *testing.T) {
	if exec.Command("date", "-u", "-d", "today 03:17", "+%s").Run() != nil {
		t.Skip("el bucle necesita el date de GNU")
	}
	d := nuevoDisco(t, disco{total: 100 * mb, base: mb, copia: mb})
	pedido := filepath.Join(d.raiz, "pedir-respaldo")
	if err := os.WriteFile(pedido, []byte("1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "backup.sh", "loop")
	cmd.Env = []string{
		"PATH=" + filepath.Join(d.raiz, "bin") + ":" + os.Getenv("PATH"),
		"BACKUP_DIR=" + filepath.Join(d.raiz, "copias"),
		"BACKUP_STATUS_DIR=" + filepath.Join(d.raiz, "estado"),
		"BACKUP_REQUEST_FILE=" + pedido, "BACKUP_POLL=1", "BACKUP_ON_START=0",
		"BACKUP_HORA=" + time.Now().UTC().Add(12*time.Hour).Format("15:04"),
		"JIG_HOME=" + filepath.Join(d.raiz, "no-hay-jigd"),
		"JIGHUB_DATA=" + filepath.Join(d.raiz, "no-hay-datos"),
		fmt.Sprintf("FALSO_TOTAL=%d", d.total), "FALSO_OTROS=0",
		fmt.Sprintf("FALSO_BASE=%d", d.base), fmt.Sprintf("FALSO_COPIA=%d", d.copia),
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Second)
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	if c := d.copias(t); len(c) != 1 {
		t.Fatalf("se esperaba un respaldo del pedido: %v", c)
	}
}

// Un proyecto que jig no puede copiar no deja sin respaldo a los demás: va como estaba, noche tras noche, y no se da por bueno.
func TestUnProyectoDanadoNoDejaSinRespaldoALosDemas(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("sin python3")
	}
	d := nuevoDisco(t, disco{total: 100 * mb, base: mb, copia: mb})
	hogar := filepath.Join(d.raiz, "hogar", "projects")
	for _, p := range []string{"dos", "tres", "uno"} {
		if err := os.MkdirAll(filepath.Join(hogar, p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(hogar, p, "project.json"), []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// jig de mentira: falla con el proyecto que lleva la marca «roto», y con el que no tiene project.json.
	jig := `#!/bin/sh
o="$JIG_HOME/projects/$4"
[ ! -e "$o/roto" ] && [ -f "$o/project.json" ] || { echo "dañado: $4" >&2; exit 1; }
d="$2/jig-backup-$(date +%s)-$4"
mkdir -p "$d/projects/$4/blobs/ab"
echo "$4-$(date +%s)" >"$d/projects/$4/blobs/ab/cd"
printf '{"format":1,"projects":[{"name":"%s","tip":1}],"home_dirs":[]}' "$4" >"$d/MANIFEST.json"
`
	if err := os.WriteFile(filepath.Join(d.raiz, "bin", "jig"), []byte(jig), 0o755); err != nil {
		t.Fatal(err)
	}
	respaldar := func(espera int) string {
		t.Helper()
		time.Sleep(1100 * time.Millisecond) // el nombre del respaldo lleva el segundo
		antes := len(d.copias(t))
		codigo, salida := d.respaldar(t, "JIG_HOME="+filepath.Dir(hogar))
		c := d.copias(t)
		if codigo != espera || espera != 1 && len(c) != antes+1 || espera == 1 && len(c) != antes {
			t.Fatalf("código %d (esperaba %d), copias %v\n%s", codigo, espera, c, salida)
		}
		return filepath.Join(d.raiz, "copias", c[len(c)-1])
	}
	contenido := func(copia, proyecto string) string {
		t.Helper()
		rutas, _ := filepath.Glob(filepath.Join(copia, "jigd", "jig-backup-*", "projects", proyecto, "blobs", "ab", "cd"))
		if len(rutas) != 1 {
			t.Fatalf("%s en %s: %v", proyecto, copia, rutas)
		}
		b, err := os.ReadFile(rutas[0])
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	exito := func() string {
		b, _ := os.ReadFile(filepath.Join(d.raiz, "estado", "last_success"))
		return string(b)
	}

	sana := respaldar(0)
	bueno := exito()
	if bueno == "" {
		t.Fatal("el respaldo sano no se anotó")
	}
	if err := os.WriteFile(filepath.Join(hogar, "dos", "roto"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(hogar, "tres", "project.json")); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		copia := respaldar(4)
		for _, p := range []string{"dos", "tres"} {
			if contenido(copia, p) != contenido(sana, p) {
				t.Errorf("%s no va como estaba", p)
			}
		}
		if contenido(copia, "uno") == contenido(sana, "uno") {
			t.Error("el sano no se copió de nuevo")
		}
		indice, _ := filepath.Glob(filepath.Join(copia, "jigd", "jig-backup-*", "MANIFEST.json"))
		if len(indice) != 1 {
			t.Fatalf("un solo jig backup por respaldo: %v", indice)
		}
		b, err := os.ReadFile(indice[0])
		for _, p := range []string{`"uno"`, `"dos"`, `"tres"`} {
			if strings.Count(string(b), p) != 1 {
				t.Errorf("MANIFEST.json no nombra %s una vez: %s %v", p, b, err)
			}
		}
		if info, err := os.ReadFile(filepath.Join(copia, "INFO.txt")); !strings.Contains(string(info), "de la copia anterior: dos tres\n") {
			t.Errorf("INFO.txt no lo dice: %s %v", info, err)
		}
		if exito() != bueno {
			t.Error("se anotó como bueno")
		}
	}
	// Si jig falla con todos, no hay respaldo.
	if err := os.WriteFile(filepath.Join(hogar, "uno", "roto"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	respaldar(1)
}
