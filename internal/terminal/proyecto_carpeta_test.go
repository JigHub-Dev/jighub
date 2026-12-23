package terminal

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// vinculado es un jighub de mentira con proyectos en dos páginas; apunta lo que se le pide de ellos.
type vinculado struct {
	url     string
	mu      sync.Mutex
	pedidos []string
}

func nuevoVinculado(t *testing.T, segunda string) *vinculado {
	t.Helper()
	v := &vinculado{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasPrefix(r.URL.Path, "/api/v1/projects") {
			v.mu.Lock()
			v.pedidos = append(v.pedidos, r.Method+" "+r.URL.Path)
			v.mu.Unlock()
		}
		switch {
		case r.URL.Path == "/api/v1/projects" && r.URL.Query().Get("cursor") == "":
			_, _ = io.WriteString(w, `{"data":[{"org":"acme","slug":"web","jig_project":"web"}],"next_cursor":"acme/web"}`)
		case r.URL.Path == "/api/v1/projects":
			_, _ = io.WriteString(w, `{"data":[`+segunda+`],"next_cursor":null}`)
		default:
			_, _ = io.WriteString(w, `{"data":[]}`)
		}
	}))
	t.Cleanup(srv.Close)
	v.url = srv.URL
	return v
}

func (v *vinculado) visto() []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	x := v.pedidos
	v.pedidos = nil
	return x
}

const unoVinculado = `{"org":"acme","slug":"api","jig_project":"demo"}`

func carpetaDeJig(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	escribir(t, filepath.Join(dir, ".jig", "folder.json"), []byte("{}"), 0o644)
	return dir
}

func enCarpeta(cfg, dir string, args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := Ejecutar(context.Background(), Entorno{Args: args, Entrada: strings.NewReader(""), EntradaEsTerminal: true, Salida: &out, Errores: &errb,
		Var: func(k string) string {
			if k == variableConfig {
				return cfg
			}
			return ""
		}, Maquina: "prueba", Sistema: "prueba", Dir: dir, Jig: carpetaFalsa{dir: dir, proyecto: "demo", tronco: "principal"}.jig})
	return code, out.String(), errb.String()
}

func TestElProyectoSaleDeLaCarpetaDeJig(t *testing.T) {
	v := nuevoVinculado(t, unoVinculado)
	cfg, dir := conSesion(t, v.url), carpetaDeJig(t)

	code, _, errs := enCarpeta(cfg, dir, "issues")
	pedidos := v.visto()
	if code != salidaBien || !slices.Contains(pedidos, "GET /api/v1/projects/acme/api/issues") {
		t.Fatalf("leer: %d %s %v", code, errs, pedidos)
	}
	if strings.Contains(errs, "Proyecto usado") {
		t.Errorf("leer no cambia nada: %s", errs)
	}

	_, _, errs = enCarpeta(cfg, dir, "issue", "comentar", "3", "--texto", "hola")
	if !strings.Contains(errs, "Proyecto usado: acme/api (el de esta carpeta de jig)") {
		t.Errorf("escribir lo dice: %s %v", errs, v.visto())
	}
	v.visto()

	// Lo escrito manda y no se pregunta por los proyectos.
	enCarpeta(cfg, dir, "issues", "otra/cosa")
	if pedidos := v.visto(); slices.Contains(pedidos, "GET /api/v1/projects") || !slices.Contains(pedidos, "GET /api/v1/projects/otra/cosa/issues") {
		t.Errorf("escrito: %v", pedidos)
	}
}

func TestLaCarpetaDeJigNoAdivina(t *testing.T) {
	v := nuevoVinculado(t, unoVinculado)
	cfg, dir := conSesion(t, v.url), carpetaDeJig(t)
	for _, args := range [][]string{
		{"pagina", "borrar", "Inicio"},  // borra
		{"propuesta", "unir", "3"},      // entra al tronco
		{"revertir", "@3"},              // entra al tronco
		{"issue", "ver", "acme/web"},    // quizá falta el número
		{"archivo", "ver", "docs/x.md"}, // quizá es el proyecto
	} {
		code, _, errs := enCarpeta(cfg, dir, args...)
		if pedidos := v.visto(); code != salidaUso || len(pedidos) != 0 {
			t.Errorf("%v: %d %s %v", args, code, errs, pedidos)
		}
	}
	if code, _, errs := enCarpeta(cfg, t.TempDir(), "issues"); code != salidaUso || len(v.visto()) != 0 {
		t.Errorf("fuera de una carpeta de jig: %d %s", code, errs)
	}

	for que, segunda := range map[string]string{
		"ninguno": `{"org":"acme","slug":"api","jig_project":"otro"}`,
		"dos":     unoVinculado + `,{"org":"otra","slug":"copia","jig_project":"demo"}`,
	} {
		x := nuevoVinculado(t, segunda)
		code, _, errs := enCarpeta(conSesion(t, x.url), dir, "issues")
		if code != salidaUso || !strings.Contains(errs, "«demo»") || len(x.visto()) != 2 {
			t.Errorf("%s: %d %s", que, code, errs)
		}
	}
}

// La carpeta de jig dice el proyecto, nunca el servidor.
func TestLaCarpetaDeJigNoEligeServidor(t *testing.T) {
	a, b := nuevoEspia(t, "a"), nuevoEspia(t, "b")
	code, _, errs := enCarpeta(conSesiones(t, a, b), carpetaDeJig(t), "issues")
	if code != salidaUso {
		t.Errorf("dos sesiones y nada que decida: %d %s", code, errs)
	}
	nada(t, "sin elegir", a, b)
}

func TestLasOrdenesQueDeducenExistenYNoBorranNiEntran(t *testing.T) {
	todas := ordenes()
	vistas := map[string]bool{}
	for _, ruta := range ordenesConProyectoDeCarpeta {
		o, ok := buscarOrden(todas, ruta)
		if !ok || !deduceDeCarpeta(o) || o.n < 1 {
			t.Errorf("%q no es una orden que empiece por el proyecto", ruta)
		}
		if vistas[ruta] {
			t.Errorf("%q está dos veces", ruta)
		}
		vistas[ruta] = true
		for _, palabra := range strings.Fields(ruta) {
			if slices.Contains([]string{"borrar", "eliminar", "quitar", "unir", "aprobar", "revertir", "deshacer", "restaurar", "traer",
				"llevar", "aplicar", "poner", "ejecutar", "repetir"}, palabra) {
				t.Errorf("%q no puede deducir el proyecto", ruta)
			}
		}
	}
}
