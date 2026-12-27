package terminal

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func TestNombreDeMarcador(t *testing.T) {
	for etiqueta, quiero := range map[string]string{"v1.0": "v1.0", "1.0": "v1.0", "V2-RC1": "v2-rc1", "rel/año": "rel-a-o", "-x": "v-x", "___": "v___"} {
		if got := nombreDeMarcador(etiqueta); got != quiero {
			t.Errorf("%q: %q, quería %q", etiqueta, got, quiero)
		}
	}
}

// Las etiquetas quedan como marcadores en el @N de su confirmación; las que no tienen @N propio se nombran, y las que ya
// están no se vuelven a poner.
func TestSubirDejaLasEtiquetasComoMarcadores(t *testing.T) {
	repo := repoDeEjemplo(t)
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=Ana", "-c", "user.email=ana@example.com"}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	rama := git("symbolic-ref", "--short", "HEAD")
	primera, segunda := git("rev-parse", "HEAD~1"), git("rev-parse", "HEAD")
	git("tag", "1.0", primera)
	git("tag", "-a", "v2.0", "-m", "dos", segunda)
	git("tag", "ya", primera)
	git("switch", "-qc", "lateral")
	git("commit", "-q", "--allow-empty", "-m", "aparte")
	git("tag", "fuera")
	git("switch", "-q", rama)

	var puestos []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v1/user/upload":
			_, _ = io.WriteString(w, `{"jig_remote":"https://jig.example.com","personal_org":"ana","leaves_out":true}`)
		case r.URL.Path == "/api/v1/orgs/ana/projects/empty":
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"project":{"org":"ana","slug":"Tienda","jig_project":"tienda","visibility":"private"},"upload_command":"x"}`)
		case r.URL.Path == "/api/v1/projects/ana/Tienda/markers" && r.Method == http.MethodGet:
			_, _ = io.WriteString(w, `{"data":[{"name":"ya","tx":1}],"next_cursor":null}`)
		case r.URL.Path == "/api/v1/projects/ana/Tienda/markers":
			b, _ := io.ReadAll(r.Body)
			puestos = append(puestos, string(b))
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"code":"not_found","message":"No existe."}}`)
		}
	}))
	defer srv.Close()

	var salida, errores strings.Builder
	cfg := conSesion(t, srv.URL)
	code := Ejecutar(context.Background(), Entorno{Args: []string{"subir", repo}, Entrada: strings.NewReader(""), Salida: &salida, Errores: &errores,
		Var: func(k string) string {
			if k == variableConfig {
				return cfg
			}
			return ""
		},
		Jig: func(_ context.Context, _ string, a ...string) ([]byte, error) {
			switch {
			case slices.Contains(a, "upload"):
				return []byte(`{"ok":true,"result":{"commits":2,"tx":2}}`), nil
			// jig da el registro por tramos: la primera confirmación solo sale al pedir el siguiente.
			case slices.Contains(a, "@1..@1"):
				return []byte(`{"ok":true,"result":{"records":[{"tx":1,"git_commit":"` + primera + `"}]}}`), nil
			case slices.Contains(a, "log") && slices.Contains(a, "1000"):
				return []byte(`{"ok":true,"result":{"records":[{"tx":2,"origin_commit":"` + segunda + `"}]}}`), nil
			}
			return []byte(`{"ok":true,"result":[]}`), nil
		}})
	if code != 0 {
		t.Fatalf("salió %d: %s%s", code, salida.String(), errores.String())
	}
	slices.Sort(puestos)
	quiero := []string{`{"kind":"fixed","name":"v1.0","reason":"Etiqueta de git «1.0»","tx":1}`, `{"kind":"fixed","name":"v2.0","reason":"Etiqueta de git «v2.0»","tx":2}`}
	if !slices.Equal(puestos, quiero) {
		t.Errorf("puso %v", puestos)
	}
	contiene(t, salida.String(), "puestas como marcadores (2)", "v1.0 (@1)", "v2.0 (@2)", "no está en la rama subida", "fuera")
}

func TestSubirUnaDireccionDiceComoClonar(t *testing.T) {
	for dada, quiero := range map[string]string{
		"https://github.com/ana/web.git":            "git clone https://github.com/ana/web.git web\n  jh subir web",
		"https://ana:secreto@example.com/ana/web":   "git clone https://example.com/ana/web web",
		"ssh://git:secreto@example.com/ana/web.git": "git clone ssh://git@example.com/ana/web.git web",
		"git@github.com:ana/web.git":                "git clone git@github.com:ana/web.git web",
	} {
		_, err := abrirRepo(context.Background(), dada, "")
		if err == nil || !strings.Contains(err.Error(), quiero) || strings.Contains(err.Error(), "secreto") {
			t.Errorf("%q: %v", dada, err)
		}
	}
	for _, carpeta := range []string{"no/existe", "c:nada"} {
		if _, _, ok := direccionDeGit(carpeta); ok {
			t.Errorf("%q no es una dirección", carpeta)
		}
	}
}
