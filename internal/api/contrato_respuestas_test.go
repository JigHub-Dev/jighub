package api_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"jighub/internal/api"
)

// Lo que las rutas reciben y contestan en las pruebas tiene que estar en la especificación: cada parámetro de consulta de una
// petición que salió bien y cada campo de su respuesta. Lo miran `f.get` y `f.send`, así que vale para todas las pruebas que
// ya piden algo, sin escribir nada en cada una.

// contrato es la especificación tal como la sirve la API, con un mux que dice qué operación atiende cada petición.
type contrato struct {
	mu     sync.Mutex
	routes int
	mux    *http.ServeMux
	doc    map[string]any
}

func (k *contrato) load(a *api.API) {
	if n := len(a.Routes()); n != k.routes {
		k.routes, k.mux, k.doc = n, http.NewServeMux(), map[string]any{}
		for _, route := range a.Routes() {
			k.mux.HandleFunc(route, http.NotFound)
		}
		raw, _ := json.Marshal(a.Build().OpenAPI("test"))
		_ = json.Unmarshal(raw, &k.doc)
	}
}

func obj(v any, path ...string) map[string]any {
	m, _ := v.(map[string]any)
	for _, p := range path {
		m, _ = m[p].(map[string]any)
	}
	return m
}

// sinDeclarar apunta en out los campos de v que el esquema no nombra. Un esquema vacío o de mapa admite cualquiera.
func (k *contrato) sinDeclarar(v any, schema map[string]any, at string, out *[]string) {
	if ref, ok := schema["$ref"].(string); ok {
		schema = obj(k.doc, "components", "schemas", strings.TrimPrefix(ref, "#/components/schemas/"))
	}
	if one, ok := schema["oneOf"].([]any); ok && len(one) > 0 {
		k.sinDeclarar(v, obj(one[0]), at, out)
		return
	}
	switch x := v.(type) {
	case []any:
		for _, item := range x {
			k.sinDeclarar(item, obj(schema, "items"), at+"[]", out)
		}
	case map[string]any:
		props, named := schema["properties"].(map[string]any)
		for name, val := range x {
			switch {
			case !named:
				k.sinDeclarar(val, obj(schema, "additionalProperties"), at+"."+name, out)
			case props[name] == nil:
				*out = append(*out, at+"."+name)
			default:
				k.sinDeclarar(val, obj(props[name]), at+"."+name, out)
			}
		}
	}
}

// espia deja pasar la respuesta y se queda una copia.
type espia struct {
	http.ResponseWriter
	code int
	body bytes.Buffer
}

func (e *espia) WriteHeader(code int) {
	e.code = code
	e.ResponseWriter.WriteHeader(code)
}

func (e *espia) Write(b []byte) (int, error) {
	e.body.Write(b)
	return e.ResponseWriter.Write(b)
}

func (e *espia) Unwrap() http.ResponseWriter { return e.ResponseWriter }

func (e *espia) Flush() { _ = http.NewResponseController(e.ResponseWriter).Flush() }

// serve atiende una petición de la prueba con f.h y la coteja con la especificación.
func (f *fixture) serve(w http.ResponseWriter, r *http.Request) {
	method, path, query := r.Method, *r.URL, r.URL.Query()
	e := &espia{ResponseWriter: w, code: http.StatusOK}
	f.h.ServeHTTP(e, r)
	if e.code < 200 || e.code > 299 {
		return
	}
	k := &f.spec
	k.mu.Lock()
	defer k.mu.Unlock()
	k.load(f.a)
	_, pattern := k.mux.Handler(&http.Request{Method: method, URL: &path, Host: r.Host})
	_, route, found := strings.Cut(pattern, " ")
	op := obj(k.doc, "paths", route, strings.ToLower(method))
	if !found || op == nil {
		return
	}
	var declared []string
	params, _ := op["parameters"].([]any)
	for _, p := range params {
		if obj(p)["in"] == "query" {
			declared = append(declared, obj(p)["name"].(string))
		}
	}
	for name := range query {
		if !slices.Contains(declared, name) {
			f.t.Errorf("%s: el parámetro %q no está en la especificación", pattern, name)
		}
	}
	var body any
	if json.Unmarshal(e.body.Bytes(), &body) != nil {
		return
	}
	// El SBOM es el documento de SPDX o de CycloneDX: la especificación declara solo lo común de los dos.
	if strings.HasSuffix(route, "/dependencies/sbom") {
		return
	}
	var out []string
	k.sinDeclarar(body, obj(op, "responses", strconv.Itoa(e.code), "content", "application/json", "schema"), "", &out)
	if len(out) > 0 {
		slices.Sort(out)
		f.t.Errorf("%s (%d): la respuesta trae campos que la especificación no declara: %s", pattern, e.code, strings.Join(slices.Compact(out), ", "))
	}
}

// Sin base: lo que antes faltaba en la especificación, y que dos tipos no compartan el nombre de un esquema (se describiría
// uno con los campos del otro).
func TestLaEspecificacionDiceLoQueLasRutasReciben(t *testing.T) {
	a := api.New(api.Deps{BaseURL: "https://hub.example.com", Version: "test"})
	allRoutes := reflect.ValueOf(a)
	for i := range allRoutes.NumMethod() {
		if m := allRoutes.Method(i); strings.HasPrefix(allRoutes.Type().Method(i).Name, "Set") && m.Type().NumIn() == 1 {
			m.Call([]reflect.Value{reflect.Zero(m.Type().In(0))})
		}
	}
	sp := a.Build()
	if len(sp.Clashes) > 0 {
		t.Errorf("dos tipos con el mismo nombre de esquema: %v", sp.Clashes)
	}
	params := map[string][]string{}
	for _, g := range sp.Groups {
		for _, op := range g.Ops {
			for _, p := range op.Params {
				params[op.Method+" "+op.Path] = append(params[op.Method+" "+op.Path], p.Name)
			}
		}
	}
	project := "/api/v1/projects/{org}/{project}"
	for route, want := range map[string][]string{
		"GET /api/v1/instance/metering":                             {"month", "format"},
		"DELETE /api/v1/orgs/{org}/issue-types/{type}":              {"confirm"},
		"DELETE /api/v1/orgs/{org}/outside-collaborators/{account}": {"confirm", "project"},
		"GET /api/v1/orgs/{org}/projects":                           {"q"},
		"GET " + project + "/analysis/coverage":                     {"changed"},
		"GET " + project + "/discussions":                           {"limit", "cursor"},
		"GET " + project + "/discussions/{number}":                  {"limit", "cursor"},
		"GET " + project + "/discussion-categories":                 {"limit", "cursor"},
		"GET " + project + "/errands":                               {"limit", "cursor"},
		"DELETE " + project + "/markers/{name}":                     {"trunk"},
		"POST " + project + "/markers/{name}/move":                  {"trunk"},
	} {
		for _, p := range want {
			if !slices.Contains(params[route], p) {
				t.Errorf("%s no anuncia %q", route, p)
			}
		}
	}
	for schema, want := range map[string][]string{
		"SecretPage":       {"truncated"},
		"TicketPage":       {"hint"},
		"QueueAttemptPage": {"reverted", "reverted_total"},
		"NotificationPage": {"total", "by_type", "by_project", "truncated"},
		"TrunkList":        {"trunks", "open", "max", "tip"},
		"Diff":             {"kind", "table", "notebook"},
		"Comparison":       {"kind", "table", "notebook"},
		"PropDiff":         {"kind", "table", "notebook"},
	} {
		var have []string
		if s := sp.Components[schema]; s != nil {
			for _, f := range s.Fields {
				have = append(have, f.Name)
			}
		}
		for _, f := range want {
			if !slices.Contains(have, f) {
				t.Errorf("el esquema %s no declara %q", schema, f)
			}
		}
	}
}
