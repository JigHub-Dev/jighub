package terminal

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// Lo que jh pide a jig por la red cae en lo que publica el proxy (JIGD_OPS de deploy/linux). «projects» no está: enseñaría la
// lista de proyectos, y con ella «jh subir» y «jh bajar» fallaban detrás del proxy.
func TestLoQueJhPideAJigPasaElProxy(t *testing.T) {
	p := &peticion{e: &Entorno{}}
	if _, err := p.jigNeutro("--server", "https://jig.example.com", "projects"); err == nil || !strings.Contains(err.Error(), "proxy") {
		t.Errorf("«jig projects» por la red: %v", err)
	}
	guion, err := os.ReadFile("../../deploy/linux/jighub-servidor.sh")
	if os.IsNotExist(err) {
		t.Log("este árbol no trae deploy/linux: la lista del proxy no se compara")
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	_, resto, ok := strings.Cut(string(guion), "\nJIGD_OPS=(\n")
	cuerpo, _, cierra := strings.Cut(resto, "\n)\n")
	if !ok || !cierra {
		t.Fatal("no encuentro JIGD_OPS")
	}
	var publicadas []string
	for _, l := range strings.Split(cuerpo, "\n") {
		if campos := strings.Fields(l); len(campos) > 0 {
			publicadas = append(publicadas, campos[0])
		}
	}
	for orden, ops := range ordenesPorRed {
		for _, op := range ops {
			if !slices.Contains(publicadas, op) {
				t.Errorf("«jig %s» manda %s, que el proxy no publica", orden, op)
			}
		}
	}
}
