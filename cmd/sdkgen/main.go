// Comando sdkgen genera los SDK (Go en sdk/go/jighub, TypeScript en sdk/typescript/src, Python en sdk/python/jighub) desde la
// especificación de la API de jighub.
//
//	go run ./cmd/sdkgen            # reescribe los *_gen.* de cada SDK
//	go run ./cmd/sdkgen -check     # falla si lo escrito no coincide con la especificación
//
// Lee la especificación directamente de internal/api (sin base de datos), la misma que sirve /api/v1/openapi.json. Solo escribe
// los archivos *_gen.*; el resto de cada paquete (cliente, errores, paginación) está escrito a mano.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"maps"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"jighub/internal/api"
)

// buildSpec arma la API sin base de datos, como hace internal/api/openapi_test.go: registrar rutas no toca los servicios.
// Si se añade otro `SetXxx` a la API, añádelo aquí también (TestSpecCoversDocumentedRoutes avisa si falta alguno).
func buildAPI() *api.API {
	a := api.New(api.Deps{BaseURL: "https://hub.example.com", Version: "sdk"})
	a.SetIssues(api.IssueTools{})
	a.SetTools(api.Tools{})
	a.SetProposals(api.ProposalTools{})
	a.SetForks(api.ForkTools{})
	a.SetProjectExports(api.ProjectExportTools{})
	a.SetReleases(api.ReleaseTools{})
	a.SetPackages(api.PackageTools{})
	a.SetChecks(api.CheckTools{})
	a.SetSecrets(nil)
	a.SetAutomations(api.AutomationTools{})
	a.SetCommunity(api.CommunityTools{})
	a.SetWiki(api.WikiTools{})
	a.SetDeployments(api.DeploymentTools{})
	a.SetSites(api.SiteTools{})
	a.SetIssueFiles(api.IssueFileTools{})
	a.SetIssueImages(api.IssueImageTools{})
	a.SetDesign(nil)
	return a
}

func buildSpec() api.Spec { return buildAPI().Build() }

// specPath es el JSON de /api/v1/openapi.json que usa la prueba de integración del SDK (el módulo sdk/go no puede importar
// el módulo raíz), relativo a la carpeta del paquete jighub.
const specPath = "testdata/openapi.json"

// specJSON es lo que sirve GET /api/v1/openapi.json de esa misma API, sin base de datos.
func specJSON() ([]byte, error) {
	req := httptest.NewRequest("GET", "/api/v1/openapi.json", nil)
	req.RemoteAddr = "198.51.100.8:1"
	rec := httptest.NewRecorder()
	buildAPI().ServeHTTP(rec, req)
	if rec.Code != 200 {
		return nil, fmt.Errorf("sdkgen: openapi.json respondió %d", rec.Code)
	}
	return rec.Body.Bytes(), nil
}

// target es la carpeta de un SDK y lo que se genera en ella.
type target struct {
	name  string
	dir   string
	files map[string][]byte
}

// targets genera todos los SDK desde una sola especificación. El de Go lleva además el JSON que usa su prueba.
func targets(goDir, tsDir, pyDir string) ([]target, error) {
	sp := buildSpec()
	if len(sp.Clashes) > 0 {
		return nil, fmt.Errorf("sdkgen: dos tipos con el mismo nombre de esquema (añade uno a compNames, internal/api/openapi.go):\n%s", strings.Join(sp.Clashes, "\n"))
	}
	goFiles, err := generate(sp)
	if err != nil {
		return nil, err
	}
	spec, err := specJSON()
	if err != nil {
		return nil, err
	}
	tsFiles, err := generateTS(sp)
	if err != nil {
		return nil, err
	}
	pyFiles, err := generatePython(sp)
	if err != nil {
		return nil, err
	}
	return []target{{"Go", goDir, withSpec(goFiles, spec)}, {"TypeScript", tsDir, tsFiles}, {"Python", pyDir, pyFiles}}, nil
}

const (
	goDir = "sdk/go/jighub"
	tsDir = "sdk/typescript/src"
	pyDir = "sdk/python/jighub"
)

func main() {
	out := flag.String("out", goDir, "carpeta del paquete jighub de Go, desde la raíz del repositorio")
	ts := flag.String("ts", tsDir, "carpeta del código de TypeScript, desde la raíz del repositorio")
	py := flag.String("py", pyDir, "carpeta del paquete de Python, desde la raíz del repositorio")
	check := flag.Bool("check", false, "no escribe: falla si los archivos generados no están al día")
	flag.Parse()
	all, err := targets(*out, *ts, *py)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if *check {
		var stale []string
		for _, t := range all {
			if diff := compare(t); diff != "" {
				stale = append(stale, diff)
			}
		}
		if len(stale) > 0 {
			fmt.Fprintln(os.Stderr, strings.Join(stale, "\n"))
			os.Exit(1)
		}
		return
	}
	for _, t := range all {
		for _, name := range slices.Sorted(maps.Keys(t.files)) {
			path := filepath.Join(t.dir, name)
			err := os.MkdirAll(filepath.Dir(path), 0o755)
			if err == nil {
				err = os.WriteFile(path, t.files[name], 0o644)
			}
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			fmt.Println("escrito", path)
		}
	}
}

// withSpec junta el código generado y la especificación: compare recibe todo de una vez, porque lo que no venga se da por sobrante.
func withSpec(files map[string][]byte, spec []byte) map[string][]byte {
	all := map[string][]byte{specPath: spec}
	maps.Copy(all, files)
	return all
}

// compare dice qué archivos generados de un SDK faltan, sobran o difieren de lo que sale hoy de la especificación ("" si
// está al día). Sobra todo *_gen.* de la carpeta que ya no se genere.
func compare(t target) string {
	var problems []string
	for name, src := range t.files {
		got, err := os.ReadFile(filepath.Join(t.dir, name))
		switch {
		case err != nil:
			problems = append(problems, name+": falta")
		case !bytes.Equal(got, src):
			problems = append(problems, name+": no coincide con la especificación")
		}
	}
	existing, _ := filepath.Glob(filepath.Join(t.dir, "*_gen.*"))
	for _, p := range existing {
		if _, ok := t.files[filepath.Base(p)]; !ok {
			problems = append(problems, filepath.Base(p)+": ya no se genera; bórralo")
		}
	}
	if len(problems) == 0 {
		return ""
	}
	sort.Strings(problems)
	return "El SDK de " + t.name + " no está al día (" + strings.Join(problems, "; ") + "). Regenera con: go run ./cmd/sdkgen"
}
