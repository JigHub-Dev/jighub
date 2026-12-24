package api_test

import (
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"jighub/internal/api"
)

// Las rutas registradas, el OpenAPI, docs/API.md y el SDK dicen lo mismo. TestOpenAPIIsConsistent mira que cada ruta salga en la
// especificación y que no sobre ninguna; TestGeneratedIsUpToDate (cmd/sdkgen) y TestSDKCoversEverySpecOperation (sdk/go) atan el
// SDK a la especificación. Aquí va lo que faltaba: cada ruta con su entrada en `docs` y nombrada en docs/API.md, y docs/API.md sin
// rutas que no existen.
//
// En docs/API.md una ruta se escribe entre comillas invertidas: «GET …/trunk». `…/` es lo que va delante, `[…]` es opcional y
// `?…` no cuenta. En la primera columna de la tabla de rutas, una sin método hereda el de la anterior de su celda y, si no hay,
// nombra a toda su familia (`…/webhooks` vale por sus subrutas).

// allRoutes arma la API sin base de datos, llamando a todos sus SetXxx para que un grupo nuevo de rutas no se quede sin mirar.
func allRoutes() []string {
	a := api.New(api.Deps{BaseURL: "https://hub.example.com", Version: "test"})
	v := reflect.ValueOf(a)
	for i := range v.NumMethod() {
		if m := v.Method(i); strings.HasPrefix(v.Type().Method(i).Name, "Set") && m.Type().NumIn() == 1 {
			m.Call([]reflect.Value{reflect.Zero(m.Type().In(0))})
		}
	}
	return a.Routes()
}

func TestCadaRutaTieneSuEntradaEnElOpenAPI(t *testing.T) {
	documented := api.DocumentedPatterns()
	for _, route := range allRoutes() {
		if !slices.Contains(documented, route) {
			t.Errorf("%s no tiene entrada en `docs` (internal/api/openapi*.go)", route)
		}
	}
}

var (
	fenceRE    = regexp.MustCompile("(?ms)^\\s*```.*?^\\s*```")
	spanRE     = regexp.MustCompile("`([^`\n]+)`")
	docRouteRE = regexp.MustCompile(`^(?:((?:GET|POST|PUT|PATCH|DELETE)(?:/(?:GET|POST|PUT|PATCH|DELETE))*) )?((?:…/|/|changes/)[^ ]*)$`)
	paramRE    = regexp.MustCompile(`\{[^}]*\}`)
	optionalRE = regexp.MustCompile(`^(.*)\[(.*)\](.*)$`)
)

// namedRoute es una ruta tal como la nombra docs/API.md.
type namedRoute struct {
	text    string
	methods []string // vacío: cualquiera
	paths   []string // con los parámetros como {}; dos si lleva una parte opcional
	family  bool     // vale también por lo que cuelga de ella
	covers  bool     // sirve para dar por nombrada una ruta
}

func (n namedRoute) matches(method, route string) bool {
	if len(n.methods) > 0 && !slices.Contains(n.methods, method) {
		return false
	}
	return slices.ContainsFunc(n.paths, func(doc string) bool {
		family := n.family
		if len(doc) > len("…") && strings.HasSuffix(doc, "…") {
			doc, family = strings.TrimSuffix(doc, "…"), true
		}
		if tail, ok := strings.CutPrefix(doc, "…"); ok {
			return strings.HasSuffix(route, tail) || family && strings.Contains(route, tail+"/")
		}
		for _, full := range []string{doc, "/projects/{}/{}/" + strings.TrimPrefix(doc, "/")} {
			if route == full || family && strings.HasPrefix(route, full+"/") {
				return true
			}
		}
		return false
	})
}

func docsAPI(md string) []namedRoute {
	var out []namedRoute
	for _, line := range strings.Split(fenceRE.ReplaceAllString(md, ""), "\n") {
		cellEnd := 0 // dónde acaba la primera columna, si la línea es una fila
		if strings.HasPrefix(line, "| ") {
			for i := 1; i < len(line); i++ {
				if line[i] == '|' && line[i-1] != '\\' {
					cellEnd = i
					break
				}
			}
		}
		var inherited []string
		for _, loc := range spanRE.FindAllStringSubmatchIndex(line, -1) {
			text := line[loc[2]:loc[3]]
			m := docRouteRE.FindStringSubmatch(text)
			if m == nil || strings.Contains(text, "/insignia/") { // la insignia no es de la API
				continue
			}
			path, _, _ := strings.Cut(m[2], "?")
			path = strings.TrimPrefix(path, "/api/v1")
			n := namedRoute{text: text, paths: []string{path}, covers: true}
			if o := optionalRE.FindStringSubmatch(path); o != nil {
				n.paths = []string{o[1] + o[3], o[1] + o[2] + o[3]}
			}
			for i := range n.paths {
				n.paths[i] = paramRE.ReplaceAllString(n.paths[i], "{}")
			}
			first := loc[0] < cellEnd
			switch {
			case m[1] != "":
				n.methods = strings.Split(m[1], "/")
				if first {
					inherited = n.methods
				}
			case first:
				n.methods, n.family = inherited, len(inherited) == 0
			case strings.HasPrefix(path, "…"): // mencionada en el texto: tiene que existir, pero no documenta nada
				n.covers = false
			default:
				continue
			}
			out = append(out, n)
		}
	}
	return out
}

func TestDocsAPINombraLasRutasQueHay(t *testing.T) {
	md, err := os.ReadFile("../../docs/API.md")
	if err != nil {
		t.Fatal(err)
	}
	notas, _ := os.ReadFile("../../docs/API-NOTAS.md") // internas: en la copia pública no están
	named := docsAPI(string(md) + "\n" + string(notas))
	type route struct{ method, path, pattern string }
	var routes []route
	for _, pattern := range allRoutes() {
		method, path, _ := strings.Cut(pattern, " ")
		routes = append(routes, route{method, paramRE.ReplaceAllString(strings.TrimPrefix(path, "/api/v1"), "{}"), pattern})
	}
	for _, r := range routes {
		if !slices.ContainsFunc(named, func(n namedRoute) bool { return n.covers && n.matches(r.method, r.path) }) {
			t.Errorf("docs/API.md no nombra %s", r.pattern)
		}
	}
	for _, n := range named {
		methods := n.methods
		if len(methods) == 0 {
			methods = []string{""}
		}
		for _, method := range methods {
			exists := slices.ContainsFunc(routes, func(r route) bool {
				return (method == "" || r.method == method) && n.matches(r.method, r.path)
			})
			if !exists {
				t.Errorf("docs/API.md nombra `%s`, que no existe (%s)", n.text, method)
			}
		}
	}
}
