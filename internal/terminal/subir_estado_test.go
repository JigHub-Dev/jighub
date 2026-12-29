package terminal

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// jighubDePrueba hace de jigd y de jighub para un repositorio: su tronco es un repositorio desnudo como el que deja «jig git
// export» (empieza en el proyecto vacío; lo subido entra por la línea principal, con su autor y su mensaje).
type jighubDePrueba struct {
	t            *testing.T
	repo, tronco string
	origen       string // el de la punta: «» si nació en jighub
	sesion       string
	topes        string // más campos de GET /api/v1/user/upload
	subidas      int
}

// sinProyectos es lo que dice jigd (303 y 302) a quien tiene sesión y todavía no tiene rol en ningún proyecto.
const sinProyectos = `{"ok":false,"error":{"message":"https://jig.example.com no deja a esta máquina trabajar (el token no tiene el alcance all:read): la sesión caducó, se revocó o no tiene permiso"}}`

func (j *jighubDePrueba) git(dir string, env []string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=Ana", "GIT_AUTHOR_EMAIL=ana@example.com", "GIT_COMMITTER_NAME=Ana", "GIT_COMMITTER_EMAIL=ana@example.com",
		"GIT_EDITOR=true", "GIT_CONFIG_COUNT=0"), env...)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func (j *jighubDePrueba) ok(dir string, args ...string) string {
	j.t.Helper()
	out, err := j.git(dir, nil, args...)
	if err != nil {
		j.t.Fatalf("git %v: %v %s", args, err, out)
	}
	return out
}

func (j *jighubDePrueba) escribe(nombre, texto string) {
	j.t.Helper()
	if err := os.WriteFile(filepath.Join(j.repo, nombre), []byte(texto), 0o600); err != nil {
		j.t.Fatal(err)
	}
}

func (j *jighubDePrueba) confirma(nombre, texto, mensaje string) {
	j.t.Helper()
	j.escribe(nombre, texto)
	j.ok(j.repo, "add", nombre)
	j.ok(j.repo, "commit", "-qm", mensaje)
}

// cambioEnJighub es un cambio hecho allí: un archivo sobre la punta del tronco.
func (j *jighubDePrueba) cambioEnJighub(nombre, texto, motivo string) {
	j.t.Helper()
	copia := j.t.TempDir()
	j.ok(copia, "clone", "-q", j.tronco, ".")
	if err := os.WriteFile(filepath.Join(copia, nombre), []byte(texto), 0o600); err != nil {
		j.t.Fatal(err)
	}
	j.ok(copia, "add", nombre)
	j.ok(copia, "commit", "-qm", motivo+"\n\nJig-Tx: @9\nJig-Agent: web")
	j.ok(copia, "push", "-q", "origin", "HEAD:main")
	j.origen = ""
}

// recibir hace lo de «jig git upload»: solo avance directo, una confirmación por cada una de la línea principal.
func (j *jighubDePrueba) recibir(desde, rama string) ([]byte, error) {
	if rama == "" {
		rama = "HEAD"
	}
	sha := j.ok(desde, "rev-parse", rama)
	j.ok(j.tronco, "fetch", "-q", desde, rama)
	punta := j.ok(j.tronco, "rev-parse", "main")
	sigue := func(a string) bool {
		_, err := j.git(j.tronco, nil, "merge-base", "--is-ancestor", a, sha)
		return a != "" && err == nil
	}
	rango := sha
	switch {
	case sigue(j.origen):
		rango = j.origen + ".." + sha
	case sigue(punta):
		rango = punta + ".." + sha
	case j.ok(j.tronco, "rev-list", "--count", "main") != "1":
		return []byte(`{"ok":false,"error":{"message":"lo subido no es un avance directo del tronco"}}`), errors.New("exit 1")
	}
	n := 0
	for _, c := range strings.Fields(j.ok(j.tronco, "rev-list", "--reverse", "--first-parent", rango)) {
		f := strings.Split(j.ok(j.tronco, "log", "-1", "--date=raw", "--format=%an%x00%ae%x00%ad%x00%cn%x00%ce%x00%cd%x00%T%x00%B", c), "\x00")
		if f[6] == j.ok(j.tronco, "rev-parse", "main^{tree}") {
			continue
		}
		nueva, err := j.git(j.tronco, []string{"GIT_AUTHOR_NAME=" + f[0], "GIT_AUTHOR_EMAIL=" + f[1], "GIT_AUTHOR_DATE=" + f[2],
			"GIT_COMMITTER_NAME=" + f[3], "GIT_COMMITTER_EMAIL=" + f[4], "GIT_COMMITTER_DATE=" + f[5]},
			"commit-tree", f[6], "-p", "main", "-m", f[7])
		if err != nil {
			j.t.Fatal(nueva)
		}
		j.ok(j.tronco, "update-ref", "refs/heads/main", nueva)
		n++
	}
	j.origen, j.subidas = sha, j.subidas+1
	return []byte(fmt.Sprintf(`{"ok":true,"result":{"commits":%d,"tx":9}}`, n)), nil
}

func (j *jighubDePrueba) jig(_ context.Context, _ string, a ...string) ([]byte, error) {
	switch {
	case slices.Contains(a, "export"):
		destino := a[slices.Index(a, "export")+1]
		j.ok(destino, "fetch", "-q", j.tronco, "+refs/heads/main:refs/heads/main")
	case slices.Contains(a, "upload"):
		rama := ""
		if i := slices.Index(a, "--branch"); i >= 0 {
			rama = a[i+1]
		}
		return j.recibir(a[slices.Index(a, "upload")+1], rama)
	case slices.Contains(a, proyectoSonda) && j.subidas == 0: // cuenta recién hecha: no impide la primera subida
		return []byte(sinProyectos), errors.New("exit 3")
	case slices.Contains(a, "log"):
		return []byte(`{"ok":true,"result":{"records":[{"tx":9,"origin_commit":"` + j.origen + `"}]}}`), nil
	}
	return []byte(`{"ok":true,"result":[]}`), nil
}

// nuevoJighubDePrueba deja un repositorio con dos confirmaciones ya subidas.
func nuevoJighubDePrueba(t *testing.T) *jighubDePrueba {
	t.Helper()
	return nuevoJighubDeFormato(t, "sha1")
}

// nuevoJighubDeFormato es nuevoJighubDePrueba con los dos repositorios de ese formato de objetos.
func nuevoJighubDeFormato(t *testing.T, formato string) *jighubDePrueba {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("sin git")
	}
	j := &jighubDePrueba{t: t, repo: filepath.Join(t.TempDir(), "tienda"), tronco: filepath.Join(t.TempDir(), "tronco.git")}
	for _, d := range []string{j.repo, j.tronco} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	j.ok(j.repo, "init", "-q", "-b", "main", "--object-format="+formato)
	j.ok(j.repo, "config", "user.name", "Ana")
	j.ok(j.repo, "config", "user.email", "ana@example.com")
	j.confirma("a.txt", "uno\ndos\ntres\n", "primera")
	j.confirma("b.txt", "b\n", "segunda")
	j.ok(j.tronco, "init", "-q", "--bare", "-b", "main", "--object-format="+formato)
	vacio, err := j.git(j.tronco, nil, "commit-tree", j.ok(j.tronco, "mktree"), "-m", "proyecto nuevo\n\nJig-Tx: @1")
	if err != nil {
		t.Fatal(vacio)
	}
	j.ok(j.tronco, "update-ref", "refs/heads/main", vacio)

	creado := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		const proyecto = `{"org":"ana","slug":"tienda","jig_project":"tienda","visibility":"private"}`
		switch {
		case r.URL.Path == "/api/v1/user/upload":
			_, _ = io.WriteString(w, `{"jig_remote":"https://jig.example.com","personal_org":"ana"`+j.topes+`}`)
		case r.URL.Path == "/api/v1/orgs/ana/projects/empty":
			creado = true
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"project":`+proyecto+`,"upload_command":"x"}`)
		case r.URL.Path == "/api/v1/projects/ana/tienda" && creado:
			_, _ = io.WriteString(w, proyecto)
		case r.URL.Path == "/api/v1/projects/ana/tienda/tree":
			if j.subidas == 0 {
				_, _ = io.WriteString(w, `{"tx":1,"entries":[]}`)
			} else {
				_, _ = io.WriteString(w, `{"tx":3,"entries":[{"name":"a.txt"}]}`)
			}
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"code":"not_found","message":"No existe."}}`)
		}
	}))
	t.Cleanup(srv.Close)
	j.sesion = conSesion(t, srv.URL)
	j.corre(0, "subir", j.repo)
	return j
}

// corre ejecuta jh, comprueba el código de salida y devuelve todo lo que dijo.
func (j *jighubDePrueba) corre(quiere int, args ...string) string {
	j.t.Helper()
	var salida, errores bytes.Buffer
	code := Ejecutar(context.Background(), Entorno{Args: args, Entrada: strings.NewReader(""), Salida: &salida, Errores: &errores, Jig: j.jig,
		Var: func(k string) string {
			if k == variableConfig {
				return j.sesion
			}
			return ""
		}})
	todo := salida.String() + errores.String()
	if code != quiere {
		j.t.Fatalf("jh %v: salió %d, quería %d\n%s", args, code, quiere, todo)
	}
	return todo
}

func (j *jighubDePrueba) mismoContenido() {
	j.t.Helper()
	if alli, aqui := j.ok(j.tronco, "rev-parse", "main^{tree}"), j.ok(j.repo, "rev-parse", "HEAD^{tree}"); alli != aqui {
		j.t.Fatalf("no tienen lo mismo:\n%s\n---\n%s", j.ok(j.tronco, "ls-tree", "-r", "main"), j.ok(j.repo, "ls-tree", "-r", "HEAD"))
	}
}

func contiene(t *testing.T, texto string, trozos ...string) {
	t.Helper()
	for _, trozo := range trozos {
		if !strings.Contains(texto, trozo) {
			t.Errorf("falta %q en %s", trozo, texto)
		}
	}
}

func TestSubirOtraVezMandaLoNuevo(t *testing.T) {
	j := nuevoJighubDePrueba(t)
	contiene(t, j.corre(0, "subir", j.repo), "al día")
	j.confirma("c.txt", "c\n", "tercera")
	contiene(t, j.corre(0, "subir", j.repo, "--estado"), "faltan 1", "tercera", "jh subir ")
	contiene(t, j.corre(0, "subir", j.repo), "1 confirmación nueva")
	j.mismoContenido()
	contiene(t, j.corre(0, "subir", j.repo), "al día")
}

func TestBajarSinReescribirYVolverASubir(t *testing.T) {
	j := nuevoJighubDePrueba(t)
	antes := j.ok(j.repo, "rev-parse", "HEAD")
	j.cambioEnJighub("web.txt", "hecho en la web\n", "cambio de la web")
	contiene(t, j.corre(0, "subir", j.repo), "jighub avanzó 1", "jh bajar ")
	contiene(t, j.corre(0, "bajar", j.repo, "--git", "--estado"), "cambio de la web")
	if j.ok(j.repo, "rev-parse", "HEAD") != antes {
		t.Fatal("--estado movió la rama")
	}
	contiene(t, j.corre(0, "bajar", j.repo, "--git"), "Bajados 1 cambios", "@9 web: cambio de la web")
	if j.ok(j.repo, "rev-parse", "HEAD^") != antes || j.ok(j.repo, "status", "--porcelain") != "" {
		t.Fatal("la rama solo debía avanzar una confirmación, limpia")
	}
	j.mismoContenido()
	contiene(t, j.corre(0, "bajar", j.repo, "--git"), "al día")
	contiene(t, j.corre(0, "subir", j.repo), "al día")
	j.confirma("c.txt", "c\n", "después de bajar")
	contiene(t, j.corre(0, "subir", j.repo), "1 confirmación nueva")
	j.mismoContenido()
	contiene(t, j.corre(0, "subir", j.repo), "al día")
}

func TestLosDosAvanzaron(t *testing.T) {
	j := nuevoJighubDePrueba(t)
	j.cambioEnJighub("web.txt", "w\n", "cambio de la web")
	j.confirma("c.txt", "c\n", "la mía")
	contiene(t, j.corre(salidaChoque, "subir", j.repo), "los dos lados avanzaron", "la mía", "cambio de la web", "jh bajar ")
	mia := j.ok(j.repo, "rev-parse", "HEAD")
	contiene(t, j.corre(0, "bajar", j.repo, "--git"), "1 confirmaciones sin subir")
	if j.ok(j.repo, "rev-parse", "HEAD^") != mia {
		t.Fatal("lo mío no se reescribe")
	}
	aqui := j.ok(j.repo, "rev-parse", "HEAD")
	j.corre(0, "subir", j.repo)
	j.mismoContenido()
	if j.ok(j.repo, "rev-parse", "HEAD") != aqui {
		t.Fatal("subir no toca el repositorio")
	}
	contiene(t, j.corre(0, "subir", j.repo), "al día")
}

func TestBajarNoPisaLoSinGuardarNiLoQueChoca(t *testing.T) {
	j := nuevoJighubDePrueba(t)
	j.cambioEnJighub("a.txt", "uno\ndos\nTRES en la web\n", "la web cambia a")

	j.escribe("b.txt", "sin guardar\n")
	antes := j.ok(j.repo, "rev-parse", "HEAD")
	contiene(t, j.corre(salidaChoque, "bajar", j.repo, "--git"), "sin confirmar", "stash push")
	if j.ok(j.repo, "rev-parse", "HEAD") != antes {
		t.Fatal("movió la rama con cambios sin guardar")
	}
	j.ok(j.repo, "checkout", "-q", "b.txt")

	j.confirma("a.txt", "uno\ndos\ntres mío\n", "yo también cambio a")
	antes = j.ok(j.repo, "rev-parse", "HEAD")
	dicho := j.corre(salidaChoque, "bajar", j.repo, "--git")
	contiene(t, dicho, "cambiasteis lo mismo en a.txt", "cherry-pick -x")
	if j.ok(j.repo, "rev-parse", "HEAD") != antes || j.ok(j.repo, "status", "--porcelain") != "" {
		t.Fatal("un choque no debe tocar nada")
	}

	// Lo que dice funciona: se junta a mano y sube.
	punta := j.ok(j.repo, "rev-parse", "refs/jighub/main")
	if out, err := j.git(j.repo, nil, "cherry-pick", "-x", "--keep-redundant-commits", punta); err == nil {
		t.Fatal("debía chocar:", out)
	}
	j.escribe("a.txt", "uno\ndos\nTRES de los dos\n")
	j.ok(j.repo, "add", "a.txt")
	j.ok(j.repo, "cherry-pick", "--continue")
	j.corre(0, "subir", j.repo)
	j.mismoContenido()
	contiene(t, j.corre(0, "subir", j.repo), "al día")
}

func TestRehacerLoSubidoNoParecenCambiosDeJighub(t *testing.T) {
	j := nuevoJighubDePrueba(t)
	j.confirma("c.txt", "c\n", "tercera")
	j.corre(0, "subir", j.repo)
	j.escribe("c.txt", "c corregida\n")
	j.ok(j.repo, "add", "c.txt")
	if out, err := j.git(j.repo, []string{"GIT_COMMITTER_DATE=@2000000000 +0000"}, "commit", "-q", "--amend", "--no-edit"); err != nil {
		t.Fatal(out)
	}
	contiene(t, j.corre(0, "subir", j.repo, "--estado"), "faltan 1")
	j.corre(0, "subir", j.repo)
	j.mismoContenido()
	contiene(t, j.corre(0, "subir", j.repo), "al día")
}

func TestOtraRamaNoSeSubeSinDecirlo(t *testing.T) {
	j := nuevoJighubDePrueba(t)
	j.ok(j.repo, "switch", "-q", "-c", "idea")
	j.confirma("c.txt", "c\n", "a medias")
	contiene(t, j.corre(salidaChoque, "subir", j.repo), "lo que subiste salió de main", "--rama idea")
	contiene(t, j.corre(salidaChoque, "bajar", j.repo, "--git"), "switch main")
	if j.subidas != 1 {
		t.Fatal("subió la rama sin decirlo")
	}
}

func TestCitarParaLaTerminal(t *testing.T) {
	if got := citar("/a b/c'd"); got != `'/a b/c'\''d'` {
		t.Errorf("%s", got)
	}
}

func TestPasosEnCINoMandanRepetirSinSesion(t *testing.T) {
	p := &peticion{marcas: map[string]bool{"ci": true}, valores: map[string]string{"dueno": "acme", "nombre": "tienda"}}
	r := repoLocal{raiz: "/ci/copia"}
	if _, pasos := p.pasosParaJuntar(r, situacionGit{Estado: estadoPorSubir}); !slices.Equal(pasos, []string{"jh subir /ci/copia --ci --dueno acme --nombre tienda"}) {
		t.Errorf("por subir: %q", pasos)
	}
	rotulo, pasos := p.pasosParaJuntar(r, situacionGit{Estado: estadoDivergido})
	if !strings.Contains(rotulo, "en tu máquina") || !slices.Equal(pasos, []string{"git pull", "jh bajar . --git --dueno acme --nombre tienda", "git push"}) {
		t.Errorf("los dos lados: %q %q", rotulo, pasos)
	}
}

func TestNombresEnNFDSeComparanComoLosGuardaJig(t *testing.T) {
	ctx := context.Background()
	dir, git := gitDePrueba(t)
	const mia, deJig = "cafe\u0301/", "caf\u00e9/"
	anota(t, dir, git, "100644", mia+"uno.txt", "uno\n")
	git("commit", "-q", "-m", "tuya")
	tuya := git("rev-parse", "HEAD")
	// Lo que guarda jig: lo mismo en NFC, y después un archivo nuevo en esa carpeta.
	git("read-tree", "--empty")
	anota(t, dir, git, "100644", deJig+"uno.txt", "uno\n")
	antes := git("commit-tree", git("write-tree"), "-m", "en jig")
	anota(t, dir, git, "100644", deJig+"dos.txt", "dos\n")
	nueva := git("commit-tree", git("write-tree"), "-p", antes, "-m", "desde la web")
	git("read-tree", tuya)

	if v, err := diferencias(ctx, dir, tuya, antes); err != nil || len(v) != 0 {
		t.Errorf("la forma del nombre no es un cambio: %+q %v", v, err)
	}
	suyas, err := leerHistoria(ctx, dir, "-1", nueva, "--")
	if err != nil || len(suyas) != 1 {
		t.Fatal(suyas, err)
	}
	punta, chocan, err := apilar(ctx, repoLocal{raiz: dir, sha: tuya, comun: filepath.Join(dir, ".git")}, suyas)
	if err != nil || len(chocan) != 0 {
		t.Fatalf("%+q %v", chocan, err)
	}
	nombres := strings.Split(strings.Trim(git("ls-tree", "-r", "-z", "--name-only", punta), "\x00"), "\x00")
	if !slices.Equal(nombres, []string{mia + "dos.txt", mia + "uno.txt"}) {
		t.Errorf("bajar no respetó tus nombres: %+q", nombres)
	}
}

// El tope del total es el del paquete de git, que jig solo usa para lo que va sobre cambios hechos en jighub: ni un
// proyecto vacío ni lo que sigue a una subida lo miran. Donde sí aplica, el ensayo lo dice antes que la subida.
func TestTopeDelTotalSoloSobreCambiosDeJighub(t *testing.T) {
	j := nuevoJighubDePrueba(t)
	j.topes = `,"max_upload_bytes":10`
	j.confirma("c.txt", "c\n", "tercera")
	contiene(t, j.corre(0, "subir", j.repo), "1 confirmación nueva")
	j.cambioEnJighub("web.txt", "w\n", "cambio de la web")
	j.corre(0, "bajar", j.repo, "--git")
	j.confirma("d.txt", "d\n", "cuarta")
	for quiere, args := range map[int][]string{salidaBien: {"subir", j.repo, "--estado"}, salidaRechazo: {"subir", j.repo}} {
		dicho := j.corre(quiere, args...)
		contiene(t, dicho, "No cabe", "branch parte", "--rama parte")
		if strings.Contains(dicho, "strip-blobs") {
			t.Errorf("no hay archivos grandes: %s", dicho)
		}
	}
}

// protegerDesnudos deja puesto lo que Git 3 trae de fábrica: un repositorio desnudo hay que nombrarlo.
func protegerDesnudos(t *testing.T) {
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "safe.bareRepository")
	t.Setenv("GIT_CONFIG_VALUE_0", "explicit")
}

// Un repositorio SHA-256 sube, ve lo hecho en jighub, lo baja y vuelve a subir: el espejo es de su formato y el proyecto
// recién creado sigue sin contar como un cambio.
func TestSubirYBajarUnRepositorioSHA256(t *testing.T) {
	if err := exec.Command("git", "init", "-q", "--object-format=sha256", t.TempDir()).Run(); err != nil {
		t.Skip("este git no hace repositorios SHA-256")
	}
	protegerDesnudos(t)
	j := nuevoJighubDeFormato(t, "sha256")
	if sha := j.ok(j.repo, "rev-parse", "HEAD"); len(sha) != 64 {
		t.Fatalf("no es SHA-256: %s", sha)
	}
	contiene(t, j.corre(0, "subir", j.repo), "al día")
	j.cambioEnJighub("web.txt", "hecho en la web\n", "cambio de la web")
	contiene(t, j.corre(0, "subir", j.repo), "jighub avanzó 1", "jh bajar ")
	contiene(t, j.corre(0, "bajar", j.repo, "--git"), "Bajados 1 cambios")
	j.confirma("c.txt", "c\n", "después de bajar")
	contiene(t, j.corre(0, "subir", j.repo), "1 confirmación nueva")
	j.mismoContenido()
}

// Un repositorio desnudo tuyo se sigue leyendo aunque git ya no lo tome de la carpeta.
func TestGitEnUnRepositorioDesnudo(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("sin git")
	}
	dir := filepath.Join(t.TempDir(), "tienda.git")
	if out, err := exec.Command("git", "init", "-q", "--bare", dir).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	protegerDesnudos(t)
	ctx := context.Background()
	if es, err := salidaGit(ctx, dir, "rev-parse", "--is-bare-repository"); err != nil || es != "true" {
		t.Fatalf("salidaGit: %q %v", es, err)
	}
	if es, err := gitCon(ctx, dir, nil, "", "rev-parse", "--is-bare-repository"); err != nil || strings.TrimSpace(es) != "true" {
		t.Fatalf("gitCon: %q %v", es, err)
	}
}
