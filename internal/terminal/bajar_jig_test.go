package terminal

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestBajarUnaCarpetaNuevaEsDeJigYGitSePide(t *testing.T) {
	j := nuevoJighubDePrueba(t)
	contiene(t, j.corre(salidaChoque, "bajar", j.repo), "es un repositorio de git", "jh bajar "+citar(j.repo)+" --git", "--nombre tienda")
	nueva := filepath.Join(t.TempDir(), "tienda")
	contiene(t, j.corre(0, "bajar", nueva), "ana/tienda bajado", "jig land")
	contiene(t, j.corre(salidaChoque, "bajar", filepath.Dir(nueva)), "ya existe")
}

func TestBajarUnaCarpetaDeJigLaPoneAlDia(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".jig"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".jig", "folder.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	sync := `{"tip":9,"draft":1,"entered":{"total":2},"conflicts":[]}`
	var ordenes []string
	cfg := t.TempDir()
	correr := func(quiere int) string {
		t.Helper()
		var salida, errores bytes.Buffer
		code := Ejecutar(context.Background(), Entorno{Args: []string{"bajar", dir}, Entrada: strings.NewReader(""), Salida: &salida, Errores: &errores,
			Var: func(k string) string {
				if k == variableConfig {
					return cfg
				}
				return ""
			},
			Jig: func(_ context.Context, _ string, a ...string) ([]byte, error) {
				ordenes = append(ordenes, a[0])
				if a[0] == "sync" {
					return []byte(`{"ok":true,"result":` + sync + `}`), nil
				}
				return []byte(`{"ok":true,"result":{"project":"tienda","base_tx":7,"draft":{"total":1}}}`), nil
			}})
		todo := salida.String() + errores.String()
		if code != quiere {
			t.Fatalf("salió %d, quería %d\n%s", code, quiere, todo)
		}
		return todo
	}
	contiene(t, correr(0), "2 archivos (@9)", "sigue ahí", "jig land")
	if !slices.Equal(ordenes, []string{"status", "sync"}) {
		t.Errorf("órdenes: %q", ordenes)
	}
	sync = `{"tip":9,"conflicts":[{"path":"a b.txt"}]}`
	contiene(t, correr(salidaChoque), "lo mismo en a b.txt", "jig resolve 'a b.txt'", "jig land")
}
