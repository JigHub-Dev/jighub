package terminal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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

// repoCon hace en dir un repositorio con una confirmación y, si se da, con ese origen.
func repoCon(t *testing.T, dir, origen string, archivos ...string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("sin git")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Ana", "-c", "user.email=ana@example.com"}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	for _, a := range append([]string{"a.txt"}, archivos...) {
		if err := os.WriteFile(filepath.Join(dir, a), []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	git("add", "-A", "-f")
	git("commit", "-qm", "uno")
	if origen != "" {
		git("remote", "add", "origin", origen)
	}
}

// loteDePrueba hace de jighub y de jig para varios repositorios: apunta lo creado y lo subido.
type loteDePrueba struct {
	t               *testing.T
	sesion          string
	plan            string // lo que dice GET /api/v1/orgs/ana; «»: no se puede ver
	altas           string // «,"new_projects_left":N»
	rota            string // el proyecto de jig cuya subida falla
	creados, subido []string
}

func nuevoLoteDePrueba(t *testing.T) *loteDePrueba {
	t.Helper()
	l := &loteDePrueba{t: t}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		proyecto := func(slug string) string {
			return `{"org":"ana","slug":"` + slug + `","jig_project":"` + strings.ToLower(slug) + `","visibility":"private"}`
		}
		resto, esProyecto := strings.CutPrefix(r.URL.Path, "/api/v1/projects/ana/")
		slug, arbol := strings.CutSuffix(resto, "/tree")
		switch {
		case r.URL.Path == "/api/v1/user/upload":
			_, _ = io.WriteString(w, `{"jig_remote":"https://jig.example.com","personal_org":"ana"`+l.altas+`}`)
		case r.URL.Path == "/api/v1/orgs/ana" && l.plan != "":
			_, _ = io.WriteString(w, l.plan)
		case r.URL.Path == "/api/v1/orgs/ana/projects/empty":
			var in struct{ Slug string }
			_ = json.NewDecoder(r.Body).Decode(&in)
			l.creados = append(l.creados, in.Slug)
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"project":`+proyecto(in.Slug)+`,"upload_command":"x"}`)
		case esProyecto && slices.Contains(l.creados, slug) && arbol:
			_, _ = io.WriteString(w, `{"tx":1,"entries":[]}`)
		case esProyecto && slices.Contains(l.creados, slug):
			_, _ = io.WriteString(w, proyecto(slug))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"code":"not_found","message":"No existe."}}`)
		}
	}))
	t.Cleanup(srv.Close)
	l.sesion = conSesion(t, srv.URL)
	return l
}

func (l *loteDePrueba) corre(quiere int, args ...string) string {
	l.t.Helper()
	var salida, errores bytes.Buffer
	code := Ejecutar(context.Background(), Entorno{Args: args, Entrada: strings.NewReader(""), Salida: &salida, Errores: &errores,
		Var: func(k string) string {
			if k == variableConfig {
				return l.sesion
			}
			return ""
		},
		Jig: func(_ context.Context, _ string, a ...string) ([]byte, error) {
			if i := slices.Index(a, "--project"); i >= 0 && slices.Contains(a, "upload") {
				if a[i+1] == l.rota {
					return []byte(`{"ok":false,"error":{"message":"se cortó la subida"}}`), errors.New("exit 1")
				}
				l.subido = append(l.subido, a[i+1])
				return []byte(`{"ok":true,"result":{"commits":1,"tx":2}}`), nil
			}
			return []byte(`{"ok":true,"result":[]}`), nil
		}})
	todo := salida.String() + errores.String()
	if code != quiere {
		l.t.Fatalf("jh %v: salió %d, quería %d\n%s", args, code, quiere, todo)
	}
	return todo
}

func TestSubirVariosEnseñaElPlanSinCrearNada(t *testing.T) {
	uno, dos := t.TempDir(), t.TempDir()
	repoCon(t, filepath.Join(uno, "web"), "https://usuario:clave-secreta@github.com/acme/web.git")
	repoCon(t, filepath.Join(uno, "con-claves"), "", ".env")
	repoCon(t, filepath.Join(uno, "tienda"), "")
	repoCon(t, filepath.Join(dos, "Tienda"), "")
	if err := os.Mkdir(filepath.Join(uno, "apuntes"), 0o700); err != nil {
		t.Fatal(err)
	}
	l := nuevoLoteDePrueba(t)

	out := l.corre(0, "subir-varios", uno, dos)
	contiene(t, out, "no se ha creado ni subido nada", "ana/web", "ana/con-claves", ".env", "choca", "apuntes",
		"jh migrar ana/web github acme/web", "Por crear: 1.", "No caben: 3.", "--si")
	if strings.Contains(out, "clave-secreta") {
		t.Errorf("enseñó lo que había en la dirección: %s", out)
	}
	if len(l.creados) > 0 || len(l.subido) > 0 {
		t.Errorf("el plan creó %v y subió %v", l.creados, l.subido)
	}

	var plan lote
	if err := json.Unmarshal([]byte(l.corre(0, "subir-varios", uno, "--json")), &plan); err != nil {
		t.Fatal(err)
	}
	estados := map[string]string{}
	for _, r := range plan.Repos {
		estados[r.Nombre] = r.Estado
	}
	if plan.Aplicado || estados["web"] != loteCrear || estados["tienda"] != loteCrear || estados["con-claves"] != loteNoCabe || len(plan.Ignorados) != 1 {
		t.Errorf("plan: %v %v", estados, plan.Ignorados)
	}
}

func TestSubirVariosSigueSiUnoFallaYSeReanuda(t *testing.T) {
	carpeta := t.TempDir()
	for _, n := range []string{"alfa", "beta", "gamma"} {
		repoCon(t, filepath.Join(carpeta, n), "")
	}
	l := nuevoLoteDePrueba(t)
	l.rota = "beta"

	out := l.corre(salidaRechazo, "subir-varios", carpeta, "--si")
	contiene(t, out, "2 creados", "1 fallaron", "se cortó la subida", "--si")
	if !slices.Equal(l.subido, []string{"alfa", "gamma"}) {
		t.Fatalf("subidos: %v", l.subido)
	}

	l.rota = ""
	contiene(t, l.corre(0, "subir-varios", filepath.Join(carpeta, "beta"), "--si"), "1 subidos")
	if !slices.Equal(l.creados, []string{"alfa", "beta", "gamma"}) {
		t.Errorf("no debía crear beta otra vez: %v", l.creados)
	}
}

func TestSubirVariosRespetaElCupo(t *testing.T) {
	carpeta := t.TempDir()
	for _, n := range []string{"alfa", "beta", "gamma"} {
		repoCon(t, filepath.Join(carpeta, n), "")
	}
	l := nuevoLoteDePrueba(t)
	l.plan = `{"slug":"ana","plan":{"name":"Gratis"},"usage":{"projects":{"used":1,"limit":3}}}`
	l.altas = `,"new_projects_left":1`

	out := l.corre(0, "subir-varios", carpeta)
	contiene(t, out, "caben 2 proyectos más", "te quedan 1 altas", "Por crear: 1.", "No caben: 2.", "últimas 24 horas")
	l.altas = ""
	contiene(t, l.corre(0, "subir-varios", carpeta), "Por crear: 2.", "cupo de proyectos del plan de ana")
}

func TestSubirVariosNoRepiteLoYaSubido(t *testing.T) {
	j := nuevoJighubDePrueba(t)
	padre := filepath.Dir(j.repo)
	subidas := j.subidas

	contiene(t, j.corre(0, "subir-varios", padre, "--si"), "1 al día")
	if j.subidas != subidas {
		t.Fatalf("volvió a subir: %d", j.subidas)
	}
	j.confirma("c.txt", "c\n", "tercera")
	contiene(t, j.corre(0, "subir-varios", padre), "subir", "(1 confirmaciones)")
	contiene(t, j.corre(0, "subir-varios", padre, "--si"), "1 subidos")
}

func TestSubirVariosConLista(t *testing.T) {
	carpeta := t.TempDir()
	repoCon(t, filepath.Join(carpeta, "Mi Tienda"), "")
	lista := filepath.Join(t.TempDir(), "repos.txt")
	l := nuevoLoteDePrueba(t)

	if err := os.WriteFile(lista, []byte("# los míos\n"+filepath.Join(carpeta, "Mi Tienda")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	contiene(t, l.corre(0, "subir-varios", "--lista", lista), "No caben: 1.", "no sirve de organización/nombre")
	if err := os.WriteFile(lista, []byte(filepath.Join(carpeta, "Mi Tienda")+"\tmi-tienda\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	contiene(t, l.corre(0, "subir-varios", "--lista", lista, "--si"), "1 creados")
	if !slices.Equal(l.creados, []string{"mi-tienda"}) {
		t.Errorf("creados: %v", l.creados)
	}
	l.corre(salidaUso, "subir-varios")
}

func TestOrdenDeIssuesSegunElOrigen(t *testing.T) {
	for remoto, quiero := range map[string]string{
		"git@github.com:acme/web.git":                    "jh migrar o/p github acme/web",
		"ssh://git@github.com:22/acme/web":               "jh migrar o/p github acme/web",
		"https://x:clave@gitlab.com/grupo/sub/app.git":   "jh migrar o/p gitlab grupo/sub/app",
		"https://codeberg.org/acme/web":                  "jh migrar o/p gitea acme/web --instancia https://codeberg.org",
		"https://bitbucket.org/acme/web.git":             "jh migrar o/p bitbucket acme/web",
		"https://git.empresa.example/acme/web.git":       "",
		"https://github.com/acme/web/tree/main":          "",
		"/home/ana/copias/web.git":                       "",
		"https://github.com/acme/$(rm -rf .).git":        "",
		"git@github.com:--instancia/https://mal.example": "",
	} {
		if got := ordenDeIssues(remoto, "o/p"); got != quiero {
			t.Errorf("%s: %q, quería %q", remoto, got, quiero)
		}
	}
}
