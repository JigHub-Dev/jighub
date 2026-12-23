package terminal

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
)

func TestGuiaCabeEnUnaPantallaYSoloNombraOrdenesQueExisten(t *testing.T) {
	code, out, errs := correr(t.TempDir(), "guia")
	if code != 0 {
		t.Fatal(code, errs)
	}
	todas := ordenes()
	for _, g := range gruposGuia {
		for _, ruta := range g.rutas {
			if _, ok := buscarOrden(todas, ruta); !ok {
				t.Errorf("la guía nombra %q, que no está en la tabla", ruta)
			}
			if !strings.Contains(out, " "+ruta) {
				t.Errorf("la guía no enseña %q", ruta)
			}
		}
	}
	// Lo del ciclo que no tiene línea propia va nombrado en el título de su grupo.
	for _, nombrada := range []string{"estado", "avisos", "eventos", "enjambre", "enjambre parte", "cola pausar", "proyecto descargar", "ficha", "notas", "nota dejar",
		"cola siguiente", "cola renovar", "recado visto", "tronco", "cambios", "cambio ver", "archivos", "esquema", "simbolo", "autoria", "quien-habla", "comparar", "leer", "abrir",
		"quien-esta", "voy-a-tocar", "verificacion prueba", "issue cerrar", "issue plan", "issue avance", "proyecto primeros-pasos", "revision pedir", "cambia-con",
		"cambio falta", "archivo cambiar", "proyecto derivar", "contribuir", "cambio resumen", "propuesta resumen", "propuesta ver", "propuesta descargar", "propuesta falta",
		"cambio comentarios", "cambio comentar", "propuesta comentar", "vigilar", "tareas", "tarea registro", "cupo", "mis-topes", "puedo-entrar", "esperar turno",
		"quien", "subir", "proyecto crear", "doctor", "documentacion buscar", "mcp", "api",
		"en-rojo", "issues-todos", "issue lote", "docs-atrasadas", "pagina editar"} {
		if _, ok := buscarOrden(todas, nombrada); !ok || !strings.Contains(out, nombrada) {
			t.Errorf("la guía debe nombrar una orden que exista: %q", nombrada)
		}
	}
	// Cada opción que cita es de alguna orden (o de todas: --json, --campos y --todo).
	opciones := map[string]bool{"--json": true, "--campos": true, "--todo": true}
	reOpcion := regexp.MustCompile(`--[a-z][a-z-]*`)
	for _, o := range todas {
		for _, x := range reOpcion.FindAllString(o.opts+" "+o.args, -1) {
			opciones[x] = true
		}
	}
	for _, x := range reOpcion.FindAllString(out, -1) {
		if !opciones[x] {
			t.Errorf("la guía cita la opción %q, que ninguna orden tiene", x)
		}
	}
	// Los «esperar X» que enumera existen todos.
	for _, que := range []string{"respuesta", "propuesta", "cambio", "revision", "verde", "retenido", "cola", "plan", "issue", "turno", "ruta", "discusion", "tarea", "despliegue", "evento"} {
		if _, ok := buscarOrden(todas, "esperar "+que); !ok || !strings.Contains(out, que) {
			t.Errorf("la guía debe nombrar «esperar %s», que exista", que)
		}
	}
	// Lo que le puede impedir seguir, y qué hacer entonces.
	for _, dice := range []string{"parado", "En pausa", "sin presupuesto", "fuera de horario", "congelado", "--si-nadie", "tope de la tarea", "jig land"} {
		if !strings.Contains(out, dice) {
			t.Errorf("la guía no dice nada de %q", dice)
		}
	}
	if n := strings.Count(out, "\n"); n > 45 {
		t.Errorf("la guía no cabe en una pantalla: %d líneas", n)
	}
	if got := obligatorias("--titulo T [--a [--b]] (--c | --d) [--e]"); got != "--titulo T (--c | --d)" {
		t.Errorf("obligatorias: %q", got)
	}
}

func TestAyudaJSONSaleDeLaTabla(t *testing.T) {
	var x struct {
		Commands []ordenJSON `json:"commands"`
	}
	code, out, errs := correr(t.TempDir(), "ayuda", "--json")
	if code != 0 {
		t.Fatal(code, errs)
	}
	if err := json.Unmarshal([]byte(out), &x); err != nil {
		t.Fatal(err)
	}
	todas := ordenes()
	if len(x.Commands) != len(todas) {
		t.Fatalf("órdenes: %d de %d", len(x.Commands), len(todas))
	}
	for i, o := range todas {
		if c := x.Commands[i]; c.Nombre != o.ruta || c.Uso != usoDe(o) || c.Ayuda != o.ayuda || c.JSON == o.sinJSON {
			t.Errorf("no coincide con la tabla: %q", o.ruta)
		}
	}
	if code, out, _ := correr(t.TempDir(), "ayuda", "issue", "ver", "--json"); code != 0 || json.Unmarshal([]byte(out), &x) != nil || len(x.Commands) != 1 || x.Commands[0].Nombre != "issue ver" {
		t.Errorf("una sola: %d %s", code, out)
	}
	if code, _, _ := correr(t.TempDir(), "ayuda", "nada", "--json"); code != salidaUso {
		t.Errorf("desconocida: %d", code)
	}
}

// Pedir la ayuda de algo que no hay no vuelca las cientos de órdenes. Y la guía nombra con qué se organiza el trabajo.
func TestAyudaDeLoQueNoHayYLaGuíaNombraCómoOrganizar(t *testing.T) {
	code, out, errs := correr(t.TempDir(), "ayuda", "hitoss")
	if code != salidaUso || !strings.Contains(errs, "jh hito") || strings.Count(out+errs, "\n") > 4 {
		t.Errorf("mal escrita: %d %q %q", code, out, errs)
	}
	if code, out, _ := correr(t.TempDir(), "ayuda", "issue"); code != 0 || !strings.Contains(out, "jh issue ver") {
		t.Errorf("la ayuda de un grupo: %d %s", code, out)
	}
	_, out, _ = correr(t.TempDir(), "guia")
	for _, orden := range []string{"triaje", "issue etiquetas", "issue padre", "issue depende", "issue mapa", "hitos", "tableros"} {
		if !strings.Contains(out, orden) || !hayOrdenes(orden) {
			t.Errorf("la guía debe nombrar %q y debe existir", orden)
		}
	}
}
