package terminal

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"jighub/internal/terminalid"
)

func TestCompletarEnFish(t *testing.T) {
	code, out, errs := correr(t.TempDir(), "completar", "fish")
	if code != 0 || !strings.Contains(out, "complete -c "+terminalid.Nombre+" ") {
		t.Fatal(code, errs)
	}
	fish, err := exec.LookPath("fish")
	if err != nil {
		t.Skip("sin fish")
	}
	casa := t.TempDir()
	guion := filepath.Join(casa, "guion.fish")
	if err := os.WriteFile(guion, []byte(out), 0o600); err != nil {
		t.Fatal(err)
	}
	// Se le pregunta a fish de verdad qué ofrecería.
	for _, c := range []struct{ linea, quiero, sobra string }{
		{"jh pro", "proyectos\tLos proyectos", ""},
		{"jh proyecto primeros", "primeros-pasos\t", ""},
		{"jh proyecto crear acme/api --leng", "--lenguaje", ""},
		{"jh completar --serv", "--servidor", ""},
		{"jh proyecto ", "ver\t", "guion.fish"},
	} {
		linea := strings.Replace(c.linea, "jh", terminalid.Nombre, 1)
		orden := exec.Command(fish, "--no-config", "-c", "source "+guion+"; complete -C '"+linea+"'")
		orden.Dir = casa
		orden.Env = append(os.Environ(), "HOME="+casa)
		sale, err := orden.CombinedOutput()
		if err != nil || !strings.Contains(string(sale), c.quiero) || (c.sobra != "" && strings.Contains(string(sale), c.sobra)) {
			t.Errorf("%q: %v\n%s", c.linea, err, sale)
		}
	}
}
