package jighub

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
)

// Prueba de integración del SDK contra la especificación real de la API, sin base de datos ni el módulo raíz.
//
// testdata/openapi.json es exactamente lo que sirve GET /api/v1/openapi.json (lo escribe `go run ./cmd/sdkgen` y
// TestGeneratedIsUpToDate, en el módulo raíz, falla si no está al día). Un servidor falso solo acepta las rutas de esa
// especificación; la prueba llama por reflexión a cada método de cada servicio del cliente y comprueba que:
//   - cada llamada cae en una operación que existe (método HTTP y ruta) y cada operación de la especificación la usa algún método;
//   - solo manda parámetros de consulta declarados, y manda todos los declarados (salvo los que el SDK deja a mano, `skipQuery`);
//   - manda cuerpo JSON exactamente en las operaciones que declaran `requestBody`;
//   - los métodos *All (iteradores) llegan a la misma ruta que su página.

type specParam struct {
	Name string `json:"name"`
	In   string `json:"in"`
}

type specOp struct {
	ID          string          `json:"operationId"`
	Parameters  []specParam     `json:"parameters"`
	RequestBody json.RawMessage `json:"requestBody"`
	Responses   map[string]struct {
		Content map[string]struct {
			Schema struct {
				Type string `json:"type"`
			} `json:"schema"`
		} `json:"content"`
	} `json:"responses"`
	// Binary: sube o baja un archivo; el SDK no lo genera.
	Binary bool `json:"x-binary"`
}

type route struct {
	key      string // «GET /api/v1/...» tal como está en la especificación
	method   string
	re       *regexp.Regexp
	literals int
	query    map[string]bool
	body     bool
	list     bool // contesta una lista suelta, no un objeto
	id       string
}

// skipQuery son parámetros que la especificación declara y el SDK no expone en las opciones (cambian la forma de la respuesta);
// la misma lista que skipParams de cmd/sdkgen. La clave es «operationId:parámetro».
var skipQuery = map[string]bool{
	"get_projects_org_project_file:format": true,
	"get_instance_metering:format":         true, // `format=csv` no es JSON
}

// notInRaw son parámetros de una operación que un método escrito a mano no manda porque con su forma de respuesta no valen.
var notInRaw = map[string]bool{"Code.FileRaw:lines": true} // «lines» solo vale en json

func loadRoutes(t *testing.T) []*route {
	t.Helper()
	raw, err := os.ReadFile("testdata/openapi.json")
	if err != nil {
		t.Fatalf("falta testdata/openapi.json (go run ./cmd/sdkgen lo escribe): %v", err)
	}
	var doc struct {
		Paths map[string]map[string]specOp `json:"paths"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	var routes []*route
	for path, ops := range doc.Paths {
		for method, op := range ops {
			if op.Binary {
				continue
			}
			r := &route{key: strings.ToUpper(method) + " " + path, method: strings.ToUpper(method), query: map[string]bool{}, body: len(op.RequestBody) > 0, id: op.ID}
			for code, res := range op.Responses {
				if strings.HasPrefix(code, "2") && res.Content["application/json"].Schema.Type == "array" {
					r.list = true
				}
			}
			var pat []string
			for _, seg := range strings.Split(strings.Trim(path, "/"), "/") {
				if strings.HasPrefix(seg, "{") {
					pat = append(pat, "[^/]+")
					continue
				}
				r.literals++
				pat = append(pat, regexp.QuoteMeta(seg))
			}
			r.re = regexp.MustCompile("^/" + strings.Join(pat, "/") + "$")
			for _, p := range op.Parameters {
				if p.In == "query" {
					r.query[p.Name] = true
				}
			}
			routes = append(routes, r)
		}
	}
	sort.Slice(routes, func(i, j int) bool { return routes[i].key < routes[j].key })
	return routes
}

// fill da un valor distinto de cero a cada campo de unas opciones, para que el SDK mande todos sus parámetros.
func fill(v reflect.Value) {
	for i := 0; i < v.NumField(); i++ {
		f := v.Field(i)
		switch f.Kind() {
		case reflect.String:
			f.SetString("x")
		case reflect.Int64:
			f.SetInt(3)
		case reflect.Bool:
			f.SetBool(true)
		}
	}
}

func TestSDKCoversEverySpecOperation(t *testing.T) {
	routes := loadRoutes(t)

	var mu sync.Mutex
	hit := map[string]int{}
	var last *route
	var lastQuery map[string][]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		var best *route
		for _, rt := range routes {
			if rt.method == r.Method && rt.re.MatchString(r.URL.Path) && (best == nil || rt.literals > best.literals) {
				best = rt
			}
		}
		if best == nil {
			t.Errorf("el SDK pidió %s %s y la especificación no tiene esa operación", r.Method, r.URL.Path)
			http.Error(w, `{"error":{"code":"not_found","message":"sin ruta"}}`, http.StatusNotFound)
			return
		}
		hit[best.key]++
		last, lastQuery = best, r.URL.Query()
		if r.Header.Get("Authorization") != "Bearer jh_pat_t" || r.Header.Get("Accept") != "application/json" {
			t.Errorf("%s: faltan Authorization o Accept (%q, %q)", best.key, r.Header.Get("Authorization"), r.Header.Get("Accept"))
		}
		body, _ := io.ReadAll(r.Body)
		switch {
		case best.body && !json.Valid(body):
			t.Errorf("%s declara cuerpo y el SDK no mandó JSON válido: %q", best.key, body)
		case best.body && r.Header.Get("Content-Type") != "application/json":
			t.Errorf("%s: cuerpo sin Content-Type JSON", best.key)
		case !best.body && len(body) > 0:
			t.Errorf("%s no declara cuerpo y el SDK mandó uno: %q", best.key, body)
		}
		w.Header().Set("Content-Type", "application/json")
		answer := `{}`
		if best.list {
			answer = `[]`
		}
		_, _ = w.Write([]byte(answer))
	}))
	t.Cleanup(srv.Close)

	c := New(srv.URL, WithToken("jh_pat_t"))
	services := reflect.ValueOf(c.apiServices)
	calls := 0
	for i := 0; i < services.NumField(); i++ {
		svc := services.Field(i)
		for j := 0; j < svc.NumMethod(); j++ {
			name := services.Type().Field(i).Name + "." + svc.Type().Method(j).Name
			m := svc.Method(j)
			mt := m.Type()
			args := []reflect.Value{reflect.ValueOf(context.Background())}
			hasOpts := false
			for k := 1; k < mt.NumIn(); k++ {
				if mt.IsVariadic() && k == mt.NumIn()-1 {
					break
				}
				at := mt.In(k)
				switch {
				case at.Kind() == reflect.String:
					args = append(args, reflect.ValueOf("a"+string(rune('0'+k))).Convert(at))
				case at.Kind() == reflect.Int64:
					args = append(args, reflect.ValueOf(int64(7)).Convert(at))
				case at.Kind() == reflect.Struct:
					args = append(args, reflect.New(at).Elem())
				case at.Kind() == reflect.Ptr && at.Elem().Kind() == reflect.Struct:
					o := reflect.New(at.Elem())
					fill(o.Elem())
					args = append(args, o)
					hasOpts = true
				default:
					t.Fatalf("%s: argumento %d de tipo %s que la prueba no sabe llenar", name, k, at)
				}
			}
			mu.Lock()
			before := total(hit)
			last, lastQuery = nil, nil
			mu.Unlock()

			out := m.Call(args)
			if seq := out[0]; seq.Kind() == reflect.Func { // iter.Seq2[T, error]
				yield := reflect.MakeFunc(seq.Type().In(0), func(a []reflect.Value) []reflect.Value {
					if err, _ := a[1].Interface().(error); err != nil {
						t.Errorf("%s: %v", name, err)
					}
					return []reflect.Value{reflect.ValueOf(true)}
				})
				seq.Call([]reflect.Value{yield})
			} else if err, _ := out[len(out)-1].Interface().(error); err != nil {
				t.Errorf("%s: %v", name, err)
				continue
			}
			calls++

			mu.Lock()
			if total(hit) == before || last == nil {
				mu.Unlock()
				t.Errorf("%s no llegó a ninguna operación", name)
				continue
			}
			rt, q := last, lastQuery
			mu.Unlock()
			for k := range q {
				if !rt.query[k] {
					t.Errorf("%s manda el parámetro de consulta %q que %s no declara", name, k, rt.key)
				}
			}
			if hasOpts || len(rt.query) > 0 {
				for k := range rt.query {
					if _, ok := q[k]; !ok && !skipQuery[rt.id+":"+k] && !notInRaw[name+":"+k] {
						t.Errorf("%s no manda el parámetro de consulta %q que %s declara", name, k, rt.key)
					}
				}
			}
		}
	}

	if calls < 80 {
		t.Errorf("solo se probaron %d métodos: ¿cambió la forma de los servicios?", calls)
	}
	for _, rt := range routes {
		if hit[rt.key] == 0 {
			t.Errorf("la operación %s de la especificación no la usa ningún método del SDK", rt.key)
		}
	}
}

func total(m map[string]int) int {
	n := 0
	for _, v := range m {
		n += v
	}
	return n
}
