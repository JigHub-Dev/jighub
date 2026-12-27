package terminal

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestEnLaMismaCarpetaJigGanaAGit(t *testing.T) {
	casa, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(casa, "demo")
	for _, d := range []string{filepath.Join(dir, ".git"), filepath.Join(casa, ".jig")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	p := &peticion{e: &Entorno{Var: func(k string) string {
		if k == "HOME" {
			return casa
		}
		return ""
	}}}
	if hay := p.mirarCarpeta(dir); hay.clase != hayGit {
		t.Fatalf("solo git: %+v", hay)
	}
	escribir(t, filepath.Join(casa, ".jig", "client-sources.json"), []byte(`{"`+filepath.ToSlash(dir)+`":"demo"}`), 0o600)
	if hay := p.mirarCarpeta(dir); hay.clase != hayJig || hay.proyecto != "demo" {
		t.Fatalf("git y jig: %+v", hay)
	}
}

func TestLoQueJigNoLleva(t *testing.T) {
	d := t.TempDir()
	if err := os.WriteFile(filepath.Join(d, "grande.bin"), make([]byte, 20), 0o600); err != nil {
		t.Fatal(err)
	}
	for nombre, a := range map[string]string{"fuera": "/etc/hosts", "arriba": "../x", "dentro": "grande.bin"} {
		if err := os.Symlink(a, filepath.Join(d, nombre)); err != nil {
			t.Fatal(err)
		}
	}
	grandes, enlaces := loQueJigNoLleva(d, 10)
	if grandes.texto() != "grande.bin" || len(enlaces.orden) != 2 {
		t.Errorf("grandes %q, enlaces %q", grandes.texto(), enlaces.texto())
	}
}

func TestPushSinNadaNuevoNoEsUnFallo(t *testing.T) {
	p := &peticion{e: &Entorno{Jig: func(context.Context, string, ...string) ([]byte, error) {
		return []byte("El destino ya está al día (@2).\n"), nil
	}}}
	got, err := p.jigEn("", "push", "https://x.example", "demo")
	if err != nil || string(got) != `{"up_to_date":true}` {
		t.Errorf("%s %v", got, err)
	}
}

func TestDesdeUnaCopiaNoSeMuestraElAvisoDeSesionDeJig(t *testing.T) {
	var visto strings.Builder
	a := &avanceJig{w: sinRenglonDeFallo{&visto}}
	if _, err := a.Write([]byte("jig push: esta máquina no ha entrado en https://x.example: jig login https://x.example\notra cosa\n")); err != nil {
		t.Fatal(err)
	}
	if visto.String() != "otra cosa\n" || !strings.Contains(string(a.cola), "no ha entrado en") {
		t.Errorf("%q %q", visto.String(), a.cola)
	}
}

func TestElFalloDeJigPushNoSaleConSusOrdenes(t *testing.T) {
	var visto strings.Builder
	a := &avanceJig{w: sinRenglonDeFallo{&visto}}
	if _, err := a.Write([]byte("jig push: pide haber leído el ensayo: jig push x y --dry-run\notra cosa\n")); err != nil {
		t.Fatal(err)
	}
	if visto.String() != "otra cosa\n" || !strings.Contains(string(a.cola), "haber leído el ensayo") {
		t.Errorf("%q %q", visto.String(), a.cola)
	}
}

func TestOrdenDeClonarVaConElNombreDeJig(t *testing.T) {
	if got := ordenDeClonar("https://jig.example.com", "tienda-7f"); got != "jig clone https://jig.example.com/tienda-7f" {
		t.Error(got)
	}
}

func TestSubirPideElInformeConLaOrdenDeJh(t *testing.T) {
	got := errorDePush(&errorDeJig{msg: "jig push: x", motivo: jigSinLeer}, "tienda --nombre web")
	if !strings.Contains(got, "subir tienda --nombre web --estado") || strings.Contains(got, "jig push") {
		t.Error(got)
	}
}

// Un proyecto con historia propia no recibe la de otra carpeta: se dice antes de abrirle historia y de sacar el informe.
func TestSubirAUnProyectoConHistoriaPropiaNoTocaNada(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/user/upload":
			_, _ = io.WriteString(w, `{"jig_remote":"https://jig.example.com","personal_org":"ana"}`)
		case "/api/v1/projects/ana/web":
			_, _ = io.WriteString(w, `{"org":"ana","slug":"web","jig_project":"web","visibility":"private"}`)
		case "/api/v1/projects/ana/web/tree":
			_, _ = io.WriteString(w, `{"tx":3,"entries":[{}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	cfg, casa, dir := conSesion(t, srv.URL), t.TempDir(), t.TempDir()
	var ordenes []string
	var salida, errores strings.Builder
	code := Ejecutar(context.Background(), Entorno{Args: []string{"subir", dir, "--nombre", "web"}, Entrada: strings.NewReader(""),
		Salida: &salida, Errores: &errores,
		Var: func(k string) string {
			switch k {
			case variableConfig:
				return cfg
			case "HOME":
				return casa
			}
			return ""
		},
		Jig: func(_ context.Context, _ string, a ...string) ([]byte, error) {
			ordenes = append(ordenes, strings.Join(a, " "))
			return []byte(`{"ok":true,"result":[]}`), nil
		}})
	if code != salidaChoque || !strings.Contains(errores.String(), "historia propia") {
		t.Fatalf("salió %d: %s%s", code, salida.String(), errores.String())
	}
	for _, o := range ordenes {
		if strings.Contains(o, "init") || strings.Contains(o, "push") {
			t.Errorf("llamó a jig: %s", o)
		}
	}
}

// Una carpeta con varios repositorios dentro no sube su historia sin que se diga.
func TestReposDentro(t *testing.T) {
	dir := t.TempDir()
	for _, d := range []string{"uno/.git", "dos"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "uno", ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := reposDentro(dir); !slices.Equal(got, []string{"uno"}) {
		t.Errorf("%v", got)
	}
}
