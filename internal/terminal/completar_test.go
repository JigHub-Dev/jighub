package terminal

import (
	"os/exec"
	"strings"
	"testing"

	"jighub/internal/terminalid"
)

func TestCompletarConElTabulador(t *testing.T) {
	code, out, errs := correr(t.TempDir(), "completar", "bash")
	if code != 0 || !strings.Contains(out, "complete -o default -F") {
		t.Fatal(code, errs)
	}
	if code, out, _ := correr(t.TempDir(), "completar", "zsh"); code != 0 || !strings.Contains(out, "bashcompinit") {
		t.Errorf("zsh: %d", code)
	}
	if code, _, _ := correr(t.TempDir(), "completar", "tcsh"); code != salidaUso {
		t.Errorf("otro intérprete: %d", code)
	}
	// La ayuda dice la forma que sí carga en el bash 3.2 de macOS.
	if _, ayuda, _ := correr(t.TempDir(), "ayuda", "completar"); !strings.Contains(ayuda, `eval "$(`+terminalid.Nombre+` completar bash)"`) {
		t.Errorf("ayuda: %s", ayuda)
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("sin bash")
	}
	// Se ejecuta de verdad: la segunda palabra de una orden y las opciones detrás de sus argumentos.
	for _, c := range []struct{ linea, cword, quiero string }{
		{`jh pro`, "1", "proyecto"},
		{`jh proyecto primeros`, "2", "primeros-pasos"},
		{`jh proyecto crear acme/api --leng`, "4", "--lenguaje"},
	} {
		linea := strings.Replace(c.linea, "jh", terminalid.Nombre, 1)
		guion := out + "\nCOMP_WORDS=(" + linea + ")\nCOMP_CWORD=" + c.cword + "\n_" + terminalid.Nombre + "_completar\nprintf '%s\\n' \"${COMPREPLY[@]}\"\n"
		// Por la entrada estándar: el guion pasa de 128 KB, el tope de Linux para un solo argumento de «bash -c».
		orden := exec.Command(bash)
		orden.Stdin = strings.NewReader(guion)
		sale, err := orden.CombinedOutput()
		if err != nil || !strings.Contains(string(sale), c.quiero) {
			t.Errorf("%q: %v %s", c.linea, err, sale)
		}
	}
}
