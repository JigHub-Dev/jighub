// Comando sdkgen genera el SDK de Go (sdk/go/jighub) desde la especificación de la API de jighub.
//
//	go run ./cmd/sdkgen            # reescribe sdk/go/jighub/*_gen.go
//	go run ./cmd/sdkgen -check     # falla si lo escrito no coincide con la especificación
//
// Lee la especificación directamente de internal/api (sin base de datos), la misma que sirve /api/v1/openapi.json. Solo escribe
// los archivos *_gen.go; el resto del paquete (cliente, errores, paginación, webhooks) está escrito a mano.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"maps"
	"net/http/httptest"
	"os"
	"path/filepath"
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
	a.SetReleases(api.ReleaseTools{})
	a.SetPackages(api.PackageTools{})
	a.SetChecks(api.CheckTools{})
	a.SetSecrets(nil)
	a.SetBoards(api.BoardTools{})
	a.SetAutomations(api.AutomationTools{})
	a.SetCommunity(api.CommunityTools{})
	a.SetWiki(api.WikiTools{})
	a.SetDeployments(api.DeploymentTools{})
	a.SetSites(api.SiteTools{})
	a.SetIssueFiles(api.IssueFileTools{})
	a.SetIssueImages(api.IssueImageTools{})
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

func main() {
	out := flag.String("out", "sdk/go/jighub", "carpeta del paquete jighub, desde la raíz del repositorio")
	check := flag.Bool("check", false, "no escribe: falla si los archivos generados no están al día")
	flag.Parse()
	files, err := generate(buildSpec())
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	spec, err := specJSON()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if *check {
		if diff := compare(*out, withSpec(files, spec)); diff != "" {
			fmt.Fprintln(os.Stderr, diff)
			os.Exit(1)
		}
		return
	}
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(*out, name), src, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("escrito", filepath.Join(*out, name))
	}
	err = os.MkdirAll(filepath.Join(*out, filepath.Dir(specPath)), 0o755)
	if err == nil {
		err = os.WriteFile(filepath.Join(*out, specPath), spec, 0o644)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("escrito", filepath.Join(*out, specPath))
}

// withSpec junta el código generado y la especificación: compare recibe todo de una vez, porque lo que no venga se da por sobrante.
func withSpec(files map[string][]byte, spec []byte) map[string][]byte {
	all := map[string][]byte{specPath: spec}
	maps.Copy(all, files)
	return all
}

// compare dice qué archivos generados faltan, sobran o difieren de lo que sale hoy de la especificación ("" si está al día).
func compare(dir string, want map[string][]byte) string {
	var problems []string
	for name, src := range want {
		got, err := os.ReadFile(filepath.Join(dir, name))
		switch {
		case err != nil:
			problems = append(problems, name+": falta")
		case !bytes.Equal(got, src):
			problems = append(problems, name+": no coincide con la especificación")
		}
	}
	existing, _ := filepath.Glob(filepath.Join(dir, "*_gen.go"))
	for _, p := range existing {
		if _, ok := want[filepath.Base(p)]; !ok {
			problems = append(problems, filepath.Base(p)+": ya no se genera; bórralo")
		}
	}
	if len(problems) == 0 {
		return ""
	}
	sort.Strings(problems)
	return "El SDK de Go no está al día (" + strings.Join(problems, "; ") + "). Regenera con: go run ./cmd/sdkgen"
}
