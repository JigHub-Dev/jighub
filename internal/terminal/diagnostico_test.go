package terminal

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
)

// maquina es una máquina de mentira: su HOME, su PATH y lo que contesta jig al preguntarle por el servidor.
type maquina struct {
	casa, bin string
	enPath    bool
	jigDice   string
}

func guion(t *testing.T, ruta, cuerpo string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(ruta), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ruta, []byte("#!/bin/sh\n"+cuerpo+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
}

func nuevaMaquina(t *testing.T) *maquina {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("los programas de mentira son guiones de sh")
	}
	m := &maquina{casa: t.TempDir(), bin: t.TempDir(), jigDice: `{"ok":true,"result":{"projects":[]}}`}
	guion(t, filepath.Join(m.bin, "git"), "echo 'git version 2.45.0'")
	return m
}

// conJig deja en ~/.jig/bin un jig de ese cambio; sube dice si sabe «git upload».
func (m *maquina) conJig(t *testing.T, cambio string, sube, enPath bool) {
	t.Helper()
	ayuda := "echo '  jig git export <dir>'"
	if sube {
		ayuda = "echo '  jig git upload <repo local> --project <nombre>'"
	}
	guion(t, filepath.Join(m.casa, ".jig", "bin", "jig"), "case \"$1\" in\n--version) echo 'jig 0.1.0 (tronco @"+cambio+")' ;;\ngit) "+ayuda+" ;;\nesac")
	// El de verdad no conoce «--version»: lo dice por los errores y sale con 2.
	guion(t, filepath.Join(m.casa, ".jig", "bin", "jigd"), "echo 'jigd: argumento desconocido: --version' >&2\nexit 2")
	m.enPath = enPath
}

func (m *maquina) correr(cfg string, args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	path := m.bin
	if m.enPath {
		path = filepath.Join(m.casa, ".jig", "bin") + string(os.PathListSeparator) + path
	}
	code := Ejecutar(context.Background(), Entorno{Args: args, Entrada: strings.NewReader(""), Salida: &out, Errores: &errb,
		Var: func(k string) string {
			return map[string]string{variableConfig: cfg, "HOME": m.casa, "PATH": path, "SHELL": "/bin/zsh"}[k]
		},
		Jig:     m.jig,
		Sistema: "linux amd64"})
	return code, out.String(), errb.String()
}

// jig contesta a «log» de un proyecto como jig detrás del proxy: llega a los de la lista de jigDice; de los demás dice que no
// están. Si jigDice es un fallo, ese.
func (m *maquina) jig(_ context.Context, _ string, args ...string) ([]byte, error) {
	var dice struct {
		OK     bool `json:"ok"`
		Result struct {
			Projects []string `json:"projects"`
		} `json:"result"`
	}
	if json.Unmarshal([]byte(m.jigDice), &dice) != nil || !dice.OK {
		return []byte(m.jigDice), nil
	}
	if i := slices.Index(args, "--project"); i >= 0 && i+1 < len(args) && !slices.Contains(dice.Result.Projects, args[i+1]) {
		return []byte(`{"ok":false,"error":{"message":"no existe el proyecto ` + args[i+1] + ` en jig.example.com o tu cuenta no tiene acceso"}}`), nil
	}
	return []byte(`{"ok":true,"result":{"records":[]}}`), nil
}

// jighubSano contesta lo que mira el diagnóstico; instalador es la versión de jig que reparte.
func jighubSano(t *testing.T, instalador string) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var metodos []string
	rutas := map[string]string{
		"/api/v1/user":                   `{"handle":"ana","kind":"person","orgs":[{"slug":"ana","role":"owner"}]}`,
		"/api/v1/user/upload":            `{"jig_remote":"https://jig.example.com","personal_org":"ana"}`,
		"/api/v1/orgs/ana/what-can-i-do": `{"org":"ana","role":"owner","can":[{"permission":"project.create"}]}`,
		"/api/v1/orgs/ana":               `{"plan":{"name":"Libre"},"usage":{"projects":{"used":1,"limit":3}}}`,

		"/api/v1/projects/ana/web":                     `{"jig_project":"web"}`,
		"/api/v1/projects/ana/web/what-can-i-do":       `{"role":"maintainer","can":[{"permission":"project.read"},{"permission":"project.land"}]}`,
		"/api/v1/projects/ana/leido":                   `{"jig_project":"leido"}`,
		"/api/v1/projects/ana/leido/what-can-i-do":     `{"role":"reader","can":[{"permission":"project.read"},{"permission":"project.comment"}],"cannot":[{"permission":"project.land","reason":"role","how":"Pide el rol.","needs_role":"contributor"}]}`,
		"/api/v1/projects/ana/sin-marca":               `{"jig_project":"sin-marca"}`,
		"/api/v1/projects/ana/sin-marca/what-can-i-do": `{"role":"maintainer","can":[{"permission":"project.read"}],"cannot":[{"permission":"project.land","reason":"token_permission","how":"Tu token no lo lleva."}]}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		metodos = append(metodos, r.Method)
		mu.Unlock()
		if r.URL.Path == "/install.sh" {
			_, _ = io.WriteString(w, "#!/bin/sh\nJIG_DEFAULT_VERSION='"+instalador+"'\n")
			return
		}
		if x, ok := rutas[r.URL.Path]; ok {
			_, _ = io.WriteString(w, x)
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"error":{"code":"not_found","message":"No existe."}}`)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(metodos)
	}
}

func leerInforme(t *testing.T, out string) informeDiagnostico {
	t.Helper()
	var x informeDiagnostico
	if err := json.Unmarshal([]byte(out), &x); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return x
}

// arregloDe es el estado y las órdenes de la primera comprobación con ese id.
func arregloDe(x informeDiagnostico, id string) (string, string) {
	for _, c := range x.Cosas {
		if c.ID == id {
			return c.Estado, strings.Join(c.Arreglo, "\n")
		}
	}
	return "", ""
}

func repoLimpio(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("sin git")
	}
	dir := filepath.Join(t.TempDir(), "tienda")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("uno\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"commit", "-qm", "uno"}} {
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Ana", "-c", "user.email=ana@example.com"}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	return dir
}

func TestDiagnosticoConTodoBienYUnaCarpetaNoCambiaNada(t *testing.T) {
	m := nuevaMaquina(t)
	m.conJig(t, "300", true, true)
	srv, metodos := jighubSano(t, "300")
	repo := repoLimpio(t)
	code, out, errs := m.correr(conSesion(t, srv.URL), "doctor", repo, "--json")
	if code != salidaBien {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	x := leerInforme(t, out)
	if !x.Bien || x.Fallas != 0 || x.Avisos != 0 {
		t.Errorf("había de salir limpio: %s", out)
	}
	if len(x.Orgs) != 1 || x.Orgs[0].Crear == nil || !*x.Orgs[0].Crear || x.Orgs[0].Proyectos == nil || *x.Orgs[0].Proyectos != 2 {
		t.Errorf("organizaciones: %s", out)
	}
	if x.Carpeta == nil || x.Carpeta.Estado != loteCrear || x.Carpeta.Org != "ana" || x.Carpeta.Nombre != "tienda" {
		t.Errorf("carpeta: %s", out)
	}
	if _, sigue := arregloDe(x, "carpeta"); !strings.HasPrefix(sigue, "jh subir ") {
		t.Errorf("no dice cómo seguir: %q", sigue)
	}
	for _, metodo := range metodos() {
		if metodo != http.MethodGet {
			t.Errorf("escribió en el servidor: %s", metodo)
		}
	}
	if strings.Contains(out+errs, tokenAgente) {
		t.Error("salió el token")
	}
}

func TestDiagnosticoSinSesionNiJig(t *testing.T) {
	m := nuevaMaquina(t)
	// La carpeta lleva la dirección de jigd; a jh se entra en la del emisor.
	sesion := filepath.Join(m.casa, ".jig", "remotes", "jigd.example.com", "session.json")
	if err := os.MkdirAll(filepath.Dir(sesion), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sesion, []byte(`{"issuer":"https://jighub.example.com"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, _ := m.correr(filepath.Join(t.TempDir(), "cfg"), "doctor")
	if code != salidaSesion {
		t.Fatalf("%d %s", code, out)
	}
	for _, quiero := range []string{"jh entrar https://jighub.example.com", "No está jig"} {
		if !strings.Contains(out, quiero) {
			t.Errorf("falta %q: %s", quiero, out)
		}
	}
}

func TestDiagnosticoJigViejoYFueraDelPath(t *testing.T) {
	m := nuevaMaquina(t)
	m.conJig(t, "243", false, true)
	srv, _ := jighubSano(t, "301-r26")
	code, out, errs := m.correr(conSesion(t, srv.URL), "doctor", "--json")
	x := leerInforme(t, out)
	if estado, arreglo := arregloDe(x, "jig"); code != salidaOtro || estado != diagFalla || arreglo != "curl -fsSL "+srv.URL+"/install.sh | sh -s -- --update" {
		t.Errorf("jig viejo: %d %q %q %s", code, estado, arreglo, errs)
	}

	m = nuevaMaquina(t)
	m.conJig(t, "300", true, false)
	code, out, errs = m.correr(conSesion(t, srv.URL), "doctor", "--json")
	x = leerInforme(t, out)
	if code != salidaBien {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	if estado, arreglo := arregloDe(x, "path"); estado != diagAviso || !strings.Contains(arreglo, `export PATH="$HOME/.jig/bin:$PATH"`) || !strings.Contains(arreglo, "~/.zshrc") {
		t.Errorf("PATH: %q %q", estado, arreglo)
	}
	if estado, arreglo := arregloDe(x, "jig-version"); estado != diagAviso || !strings.HasSuffix(arreglo, "--update") {
		t.Errorf("versión de jig: %q %q", estado, arreglo)
	}
}

func TestDiagnosticoJigSinSesion(t *testing.T) {
	m := nuevaMaquina(t)
	m.conJig(t, "300", true, true)
	m.jigDice = `{"ok":false,"error":{"message":"esta máquina no ha entrado en https://jig.example.com: jig login https://jig.example.com"}}`
	srv, _ := jighubSano(t, "300")
	code, out, _ := m.correr(conSesion(t, srv.URL), "doctor", "--json")
	x := leerInforme(t, out)
	if estado, arreglo := arregloDe(x, "jig-sesion"); code != salidaSesion || estado != diagFalla || arreglo != "jig login https://jig.example.com" {
		t.Errorf("%d %q %q %s", code, estado, arreglo, out)
	}
}

func TestDiagnosticoUnAgenteNoNecesitaJigLogin(t *testing.T) {
	m := nuevaMaquina(t)
	m.conJig(t, "300", true, true)
	m.jigDice = `{"ok":false,"error":{"code":"Forbidden","details":{"reason":"not_signed_in"},"message":"not signed in to https://jig.example.com: jig login https://jig.example.com"}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/user":
			_, _ = io.WriteString(w, `{"handle":"bot","kind":"agent","orgs":[{"slug":"ana","role":"contributor"}]}`)
		case "/api/v1/user/upload":
			_, _ = io.WriteString(w, `{"jig_remote":"https://jig.example.com","jig_agent":true}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"code":"not_found","message":"No existe."}}`)
		}
	}))
	defer srv.Close()
	_, out, _ := m.correr(conSesion(t, srv.URL), "doctor", "--json")
	x := leerInforme(t, out)
	if estado, _ := arregloDe(x, "jig-sesion"); estado != diagAviso || !strings.Contains(out, "jig <org/proyecto> -- clone") {
		t.Errorf("%q %s", estado, out)
	}
}

func TestDiagnosticoDiceQueFallaElCertificado(t *testing.T) {
	m := nuevaMaquina(t)
	m.conJig(t, "300", true, true)
	srv := httptest.NewUnstartedServer(http.NotFoundHandler())
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	defer srv.Close()
	code, out, _ := m.correr(conSesion(t, srv.URL), "doctor")
	if code != salidaServidor || !strings.Contains(out, "certificado") {
		t.Errorf("%d %s", code, out)
	}
}

func TestDiagnosticoDeUnaCarpetaSinRepositorioDaLasOrdenes(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("sin git")
	}
	m := nuevaMaquina(t)
	m.conJig(t, "300", true, true)
	srv, _ := jighubSano(t, "300")
	_, out, _ := m.correr(conSesion(t, srv.URL), "doctor", t.TempDir(), "--json")
	if estado, arreglo := arregloDe(leerInforme(t, out), "carpeta"); estado != diagFalla || !strings.Contains(arreglo, "jh subir ") {
		t.Errorf("%q %q %s", estado, arreglo, out)
	}
	limites := fallo(salidaRechazo, "No cabe.\n- Archivos grandes: a.bin. Para quitarlos: git filter-repo --strip-blobs-bigger-than 10M\n- Claves: .env. Quítalos con «git filter-repo --invert-paths --path ARCHIVO».")
	if got := ordenesDelMensaje(limites); !slices.Equal(got, []string{"git filter-repo --strip-blobs-bigger-than 10M", "git filter-repo --invert-paths --path ARCHIVO"}) {
		t.Errorf("órdenes dentro de la frase: %q", got)
	}
	if code, _, _ := correr(t.TempDir(), "doctor", "--nombre", "x"); code != salidaUso {
		t.Errorf("--nombre sin carpeta: %d", code)
	}
}
