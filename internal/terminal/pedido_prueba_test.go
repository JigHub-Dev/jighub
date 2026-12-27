package terminal

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// «pedido probar» deja cada archivo con un nombre propio y después manda la prueba que los nombra; si la prueba falla, dice
// cuáles quedaron dejados, y si algo de la orden está mal no deja ninguno.
func TestPedidoProbarDejaLasCapturasYMandaLaPrueba(t *testing.T) {
	var dejados []string
	var prueba string
	falla := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cuerpo, _ := io.ReadAll(r.Body)
		switch r.Method + " " + r.URL.Path {
		case "POST /api/v1/projects/o/p/requests/7/files":
			var x envioDejado
			_ = json.Unmarshal(cuerpo, &x)
			dejados = append(dejados, x.Name+"="+x.Content)
			_ = json.NewEncoder(w).Encode(map[string]any{"file": map[string]any{"name": x.Name, "rev": 1}})
		case "POST /api/v1/projects/o/p/requests/7/proof":
			if falla {
				w.WriteHeader(http.StatusUnprocessableEntity)
				_, _ = io.WriteString(w, `{"error":{"code":"invalid","message":"no es una imagen"}}`)
				return
			}
			prueba = string(cuerpo)
			_, _ = io.WriteString(w, `{"state":"current","rev":1,"what":"CSV","by":"claude-1","agent":true,"changes":[12,13]}`)
		case "GET /api/v1/projects/o/p/auto-requests/12/proof":
			_, _ = io.WriteString(w, `{"state":"outdated","rev":2,"what":"CSV","missing":[14,15],"shots":[{"before":{"name":"a.png"},"after":{"name":"b.png"},"same":true}]}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	cfg := conSesion(t, srv.URL)
	dir := t.TempDir()
	for ruta, dato := range map[string]string{"antes/p.png": "1", "despues/p.png": "2", "otra/p.png": "3", "nuevo.png": "4"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, ruta)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ruta), []byte(dato), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	en := func(ruta string) string { return filepath.Join(dir, ruta) }
	probar := func(mas ...string) (int, string, string) {
		dejados, prueba = nil, ""
		return correr(cfg, append([]string{"pedido", "probar", "o/p", "7", "--que", "CSV"}, mas...)...)
	}

	// Una pareja, algo nuevo y otra pareja: el orden en que se escriben dice qué va con qué.
	code, out, errs := probar("--antes", en("antes/p.png"), "--despues", en("despues/p.png"), "--despues", en("nuevo.png"),
		"--antes", en("antes/p.png"), "--despues", en("otra/p.png"), "--pie", "Lista", "--enlace", "https://example.com", "--cambios", "12,@13")
	if code != 0 || !strings.Contains(out, "Prueba al día") {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	if got := strings.Join(dejados, " "); got != "p-antes.png=MQ== p-despues.png=Mg== nuevo.png=NA== p-despues-3.png=Mw==" {
		t.Errorf("dejados: %s", got)
	}
	quiero := `{"what":"CSV","try_url":"https://example.com","changes":[12,13],"shots":[{"caption":"Lista","before":"p-antes.png","after":"p-despues.png"},{"after":"nuevo.png"},{"before":"p-antes.png","after":"p-despues-3.png"}]}`
	if prueba != quiero {
		t.Errorf("prueba:\n%s\n%s", prueba, quiero)
	}

	// Nada se deja si la orden está mal o falta un archivo.
	for _, mal := range [][]string{
		{"--antes", en("antes/p.png")},
		{"--antes", en("antes/p.png"), "--antes", en("otra/p.png"), "--despues", en("nuevo.png")},
		{"--despues", en("nuevo.png"), "--pie", "a", "--pie", "b"},
		{"--despues", en("nuevo.png"), "--despues", en("no-esta.png")},
		{"--despues", en("nuevo.png"), "--cambios", "x"},
	} {
		if code, _, _ := probar(mal...); code == 0 || len(dejados) != 0 || prueba != "" {
			t.Errorf("%v: %d %v %s", mal, code, dejados, prueba)
		}
	}

	falla = true
	code, _, errs = probar("--despues", en("nuevo.png"))
	if code != salidaRechazo || !strings.Contains(errs, "no es una imagen") || !strings.Contains(errs, "Quedaron dejados") || !strings.Contains(errs, "nuevo.png") {
		t.Errorf("fallo: %d %s", code, errs)
	}
	if _, _, errs = probar("--despues", en("nuevo.png"), "--json"); !strings.Contains(errs, `"left_files"`) || !strings.Contains(errs, "nuevo.png") {
		t.Errorf("fallo con --json: %s", errs)
	}

	code, out, errs = correr(cfg, "pedido", "prueba", "o/p", "@12")
	if code != 0 || !strings.Contains(out, "desactualizada: entraron @14, @15 después") || !strings.Contains(out, "son iguales") {
		t.Errorf("leer: %d %s %s", code, out, errs)
	}
}
