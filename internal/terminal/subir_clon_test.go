package terminal

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Con --dueno (un agente lo necesita en «bajar» y lo repite en «subir»), un clon de este jighub sigue sin mandar a «jig login».
func TestSubirUnClonConDuenoNoMandaAEntrar(t *testing.T) {
	j := nuevoJighubDePrueba(t)
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".jig"), 0o700); err != nil {
		t.Fatal(err)
	}
	marca := `{"folder":"tienda-01","project":"tienda","home":"/x/remotes/jig.example.com"}`
	if err := os.WriteFile(filepath.Join(dir, ".jig", "folder.json"), []byte(marca), 0o600); err != nil {
		t.Fatal(err)
	}
	var salida, errores bytes.Buffer
	code := Ejecutar(context.Background(), Entorno{Args: []string{"subir", dir, "--dueno", "ana"}, Entrada: strings.NewReader(""),
		Salida: &salida, Errores: &errores,
		Var: func(k string) string {
			if k == variableConfig {
				return j.sesion
			}
			return ""
		},
		Jig: func(_ context.Context, _ string, a ...string) ([]byte, error) {
			if slices.Contains(a, "push") {
				return []byte(`{"ok":false,"error":{"code":"Forbidden","details":{"reason":"not_signed_in"},"message":"not signed in to https://jig.example.com: jig login https://jig.example.com"}}`),
					errors.New("exit 1")
			}
			return []byte(`{"ok":true,"result":[]}`), nil
		}})
	todo := salida.String() + errores.String()
	if code != salidaRechazo || strings.Contains(todo, "jig login") {
		t.Fatalf("salió %d\n%s", code, todo)
	}
	contiene(t, todo, "es un clon de «tienda»", "jig land")
}
