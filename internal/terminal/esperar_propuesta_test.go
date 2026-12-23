package terminal

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// «esperar propuesta» sale con 0 si se puede unir o entró, 7 si piden cambios o algo falla y 6 si hay que volver a mirarla.
func TestEsperarPropuesta(t *testing.T) {
	const (
		espera = `{"number":3,"version":1,"state":"open","checks":[{"name":"aplica","state":"ok"},{"name":"verde","state":"pending"}]}`
		verde  = `{"number":3,"version":1,"state":"open","checks":[{"name":"aplica","state":"ok"},{"name":"verde","state":"ok"},{"name":"zonas","state":"info"}]}`
		habla  = `{"number":3,"version":1,"state":"open","comments":2,"checks":[{"name":"verde","state":"pending"}]}`
		roja   = `{"number":3,"version":1,"state":"open","checks":[{"name":"verde","state":"fail","detail":"una prueba"}]}`
		otra   = `{"number":3,"version":2,"state":"open","checks":[{"name":"verde","state":"ok"}]}`
		entro  = `{"number":3,"version":1,"state":"merged","merged_tx":9}`
		cerro  = `{"number":3,"version":1,"state":"closed"}`
		vacia  = `{"number":3,"version":1,"state":"open"}`

		listo = `{"items":[{"key":"draft","state":"done","title":"Lista para revisión"},{"key":"merger","state":"done","title":"Puedes unirla"}]}`
		ajena = `{"items":[{"key":"merger","state":"missing","title":"La tiene que unir otra persona"}]}`
		visto = `{"items":[{"key":"approval","state":"missing","title":"Falta el visto bueno"}]}`
		choca = `{"items":[{"key":"applies","state":"blocked","title":"Choca con el tronco","action":"Sube otra."}]}`

		nadie  = `{"verdicts":[]}`
		bueno  = `{"verdicts":[{"id":"r1","reviewer":{"handle":"ana"},"version":1,"verdict":"approve","counts":true}]}`
		pide   = `{"verdicts":[{"id":"r2","reviewer":{"handle":"ana"},"version":1,"verdict":"request_changes","counts":true}]}`
		vieja  = `{"verdicts":[{"id":"r0","reviewer":{"handle":"ana"},"version":0,"verdict":"request_changes","counts":true}]}`
		cambio = `{"items":[{"key":"changes","state":"blocked","title":"Cambios pedidos"}]}`

		borrador = `{"number":3,"version":1,"state":"draft","checks":[{"name":"verde","state":"pending"}]}`
		deFuera  = `{"number":3,"version":1,"state":"open","awaits_run_approval":true,"checks":[{"name":"verde","state":"pending"}]}`
		aprobada = `{"number":3,"version":1,"state":"open","checks":[{"name":"verde","state":"pending"}]}`
		dentro   = `{"items":[],"depends_on":[{"number":2,"state":"merged"}]}`
		sinDep   = `{"items":[],"depends_on":[{"number":2,"state":"open"}]}`
		rota     = `{"items":[],"depends_on":[{"number":2,"state":"reverted"}]}`
	)
	type paso struct{ propuesta, falta, revisiones string }
	for _, c := range []struct {
		nombre  string
		args    []string
		seguido []paso
		sale    int
		dice    string
	}{
		{"acaba en verde", nil, []paso{{espera, listo, nadie}, {verde, listo, nadie}}, salidaBien, "Esperando: verde."},
		{"la une otra persona", nil, []paso{{verde, ajena, nadie}}, salidaBien, ""},
		{"llega el visto bueno", nil, []paso{{verde, visto, nadie}, {verde, listo, bueno}}, salidaBien, "Falta el visto bueno"},
		{"entra", nil, []paso{{espera, listo, nadie}, {entro, listo, nadie}}, salidaBien, "Esperando: verde."},
		{"se cierra", nil, []paso{{cerro, listo, nadie}}, salidaChoque, "sin unir"},
		{"versión nueva", nil, []paso{{espera, listo, nadie}, {otra, listo, nadie}}, salidaChoque, "versión 2"},
		{"falla", nil, []paso{{espera, listo, nadie}, {roja, listo, nadie}}, salidaRechazo, "Fallan comprobaciones: verde."},
		{"choca", nil, []paso{{verde, choca, nadie}}, salidaRechazo, "Choca con el tronco. Sube otra."},
		{"piden cambios", nil, []paso{{verde, visto, nadie}, {verde, cambio, pide}}, salidaRechazo, "Piden cambios: @ana."},
		{"cambios de una versión anterior: se espera", nil, []paso{{verde, cambio, vieja}}, salidaPlazo, "Cambios pedidos"},
		{"comentario nuevo", nil, []paso{{espera, visto, nadie}, {habla, visto, nadie}}, salidaChoque, "2 comentario(s)"},
		{"revisión nueva", nil, []paso{{espera, visto, nadie}, {espera, visto, bueno}}, salidaChoque, "@ana da el visto bueno"},
		{"solo comentario", []string{"--comentario"}, []paso{{verde, listo, nadie}, {habla, listo, nadie}}, salidaBien, "un comentario o una revisión"},
		{"sin comprobaciones no es verde", nil, []paso{{vacia, listo, nadie}}, salidaPlazo, "sigue pendiente"},
		{"un borrador no avanza solo", []string{"--json"}, []paso{{borrador, listo, nadie}}, salidaRechazo, `"reason": "draft"`},
		{"pruebas sin aprobar", nil, []paso{{deFuera, listo, nadie}}, salidaRechazo, "Con --pruebas aguarda esa aprobación."},
		{"aprueban las pruebas", []string{"--pruebas"}, []paso{{deFuera, listo, nadie}, {aprobada, listo, nadie}}, salidaBien, "ya pueden correr"},
		{"entra la dependencia", []string{"--dependencias"}, []paso{{verde, sinDep, nadie}, {verde, dentro, nadie}}, salidaBien, "que entre #2"},
		{"la dependencia se revierte", []string{"--dependencias", "--json"}, []paso{{verde, rota, nadie}}, salidaRechazo, `"reason": "dependency_broken"`},
		{"el plazo, en --json", []string{"--json"}, []paso{{espera, listo, nadie}}, salidaPlazo, `"outcome": "pending"`},
	} {
		n := -1
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if strings.HasSuffix(r.URL.Path, "/proposals/3") {
				n++
			}
			x := c.seguido[max(0, min(n, len(c.seguido)-1))] // lo último se repite
			switch {
			case strings.HasSuffix(r.URL.Path, "/missing"), strings.HasSuffix(r.URL.Path, "/dependencies"):
				_, _ = io.WriteString(w, x.falta)
			case strings.HasSuffix(r.URL.Path, "/verdicts"):
				_, _ = io.WriteString(w, x.revisiones)
			default:
				_, _ = io.WriteString(w, x.propuesta)
			}
		}))
		dir := conSesion(t, srv.URL)
		reloj := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
		var out, errs bytes.Buffer
		code := Ejecutar(context.Background(), Entorno{Args: append([]string{"esperar", "propuesta", "o/p", "3", "--max", "2m"}, c.args...),
			Entrada: strings.NewReader(""), Salida: &out, Errores: &errs,
			Var: func(k string) string {
				if k == variableConfig {
					return dir
				}
				return ""
			},
			Ahora:  func() time.Time { return reloj },
			Dormir: func(_ context.Context, d time.Duration) error { reloj = reloj.Add(d); return nil },
		})
		if code != c.sale || !strings.Contains(out.String()+errs.String(), c.dice) {
			t.Errorf("%s: %d\n%s%s", c.nombre, code, out.String(), errs.String())
		}
		srv.Close()
	}
}
