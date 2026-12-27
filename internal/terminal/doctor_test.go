package terminal

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// lineaDe es la primera línea de la salida que lleva el texto.
func lineaDe(out, texto string) string {
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, texto) {
			return l
		}
	}
	return ""
}

func TestDoctorSinJigdDiceQueCloneFallaYComoPonerlo(t *testing.T) {
	m := nuevaMaquina(t)
	m.conJig(t, "302", true, true)
	if err := os.Remove(filepath.Join(m.casa, ".jig", "bin", "jigd")); err != nil {
		t.Fatal(err)
	}
	srv, _ := jighubSano(t, "302")
	code, out, errs := m.correr(conSesion(t, srv.URL), "doctor")
	if code != salidaOtro {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	l := lineaDe(out, "No está jigd")
	for _, quiero := range []string{"FALLA", "jig clone", "Arréglalo: curl -fsSL ", "/install.sh | sh -s -- --update"} {
		if !strings.Contains(l, quiero) {
			t.Errorf("la línea no dice %q: %q", quiero, out)
		}
	}
}

func TestDoctorJigdQueNoArrancaYJigdEnMarchaViejo(t *testing.T) {
	m := nuevaMaquina(t)
	m.conJig(t, "302", true, true)
	jigd := filepath.Join(m.casa, ".jig", "bin", "jigd")
	guion(t, jigd, "exit 126")
	srv, _ := jighubSano(t, "302")
	_, out, _ := m.correr(conSesion(t, srv.URL), "doctor", "--json")
	if estado, _ := arregloDe(leerInforme(t, out), "jigd"); estado != diagFalla {
		t.Errorf("no arranca: %q %s", estado, out)
	}

	m.conJig(t, "302", true, true)
	guion(t, filepath.Join(m.casa, ".jig", "bin", "jig"), "case \"$1\" in\n--version) echo '{\"built_from\":302,\"server\":{\"built_from\":\"300\",\"version\":\"0.1.0\"},\"version\":\"0.1.0\"}' ;;\ngit) echo '  jig git upload <repo>' ;;\nesac")
	_, out, _ = m.correr(conSesion(t, srv.URL), "doctor", "--json")
	if estado, arreglo := arregloDe(leerInforme(t, out), "jigd"); estado != diagAviso || arreglo != "pkill -x jigd" {
		t.Errorf("en marcha viejo: %q %q %s", estado, arreglo, out)
	}
}

func TestDoctorRelojDescuadrado(t *testing.T) {
	d := &diagnostico{p: &peticion{e: &Entorno{Sistema: "linux amd64"}}}
	for _, c := range []struct {
		desfase time.Duration
		estado  string
	}{{time.Second, diagBien}, {45 * time.Second, diagAviso}, {90 * time.Second, diagFalla}} {
		d.inf.Cosas = nil
		d.reloj("https://jighub.example.com", c.desfase)
		if len(d.inf.Cosas) != 1 || d.inf.Cosas[0].Estado != c.estado {
			t.Errorf("%v: %+v", c.desfase, d.inf.Cosas)
		}
	}
}

func TestDoctorDeUnProyectoDiceSiSeLeeYSeEscribe(t *testing.T) {
	m := nuevaMaquina(t)
	m.conJig(t, "302", true, true)
	m.jigDice = `{"ok":true,"result":{"projects":["web","leido","sin-marca"]}}`
	srv, metodos := jighubSano(t, "302")
	cfg := conSesion(t, srv.URL)

	code, out, errs := m.correr(cfg, "doctor", "ana/web", "--json")
	x := leerInforme(t, out)
	if estado, sigue := arregloDe(x, "leer"); code != salidaBien || estado != diagBien || sigue != "jig clone https://jig.example.com/web" {
		t.Errorf("leer: %d %q %q %s %s", code, estado, sigue, out, errs)
	}
	if estado, _ := arregloDe(x, "escribir"); estado != diagBien {
		t.Errorf("escribir: %s", out)
	}
	if x.Carpeta != nil {
		t.Errorf("ana/web es un proyecto, no una carpeta: %s", out)
	}

	code, out, _ = m.correr(cfg, "doctor", "ana/leido", "--json")
	if estado, arreglo := arregloDe(leerInforme(t, out), "escribir"); code != salidaPermiso || estado != diagFalla || arreglo != "jh proyecto pedir-acceso ana/leido contributor" {
		t.Errorf("sin papel para escribir: %d %q %q %s", code, estado, arreglo, out)
	}

	// La sesión de jh se aprobó sin «entrar al tronco»: la cuenta sí puede, así que no es un fallo.
	code, out, _ = m.correr(cfg, "doctor", "ana/sin-marca", "--json")
	if estado, _ := arregloDe(leerInforme(t, out), "escribir"); code != salidaBien || estado != diagAviso {
		t.Errorf("sin la marca: %d %q %s", code, estado, out)
	}

	// Un privado sin papel en el proyecto contesta como si no existiera.
	code, out, _ = m.correr(cfg, "doctor", "ana/secreto")
	l := lineaDe(out, "No puedes leer ana/secreto")
	if code != salidaNoExiste || !strings.Contains(l, "en el proyecto") || !strings.Contains(l, srv.URL+"/ana/secreto/ajustes/acceso") {
		t.Errorf("privado: %d %s", code, out)
	}
	for _, metodo := range metodos() {
		if metodo != http.MethodGet {
			t.Errorf("escribió en el servidor: %s", metodo)
		}
	}
}

// Sin «entrar», con JH_TOKEN y JH_SERVIDOR: doctor mira ese token y no manda a entrar.
func TestDoctorUsaElTokenDelEntorno(t *testing.T) {
	srv, _ := jighubSano(t, "302")
	_, out := correrConEntorno(map[string]string{variableConfig: filepath.Join(t.TempDir(), "cfg"), "HOME": t.TempDir(),
		variableToken: tokenAgente, variableServidor: srv.URL}, "doctor")
	if strings.Contains(out, "No has entrado") || !strings.Contains(out, "token del entorno") || !strings.Contains(out, "@ana") {
		t.Errorf("doctor con el token del entorno: %s", out)
	}
}

func TestEscribirUnArchivoQueNoEstaLoDice(t *testing.T) {
	_, _, err := leerParaSubir(filepath.Join(t.TempDir(), "nohay.go"), 1<<20)
	if err == nil || !strings.Contains(err.Error(), "No existe") {
		t.Errorf("%v", err)
	}
}
