package api_test

import (
	"net/url"
	"slices"
	"testing"

	"jighub/internal/authz"
)

func TestLecturasJuntas(t *testing.T) {
	f := setup(t)
	f.a.SetBatchDispatch(f.a)
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead)
	q := url.Values{"get": {"/projects/acme/abierto", "/api/v1/projects/acme/noexiste", "/projects/acme/abierto/../cerrado", "/user/tokens"}}
	code, obj, _ := f.send("GET", "/api/v1/batch?"+q.Encode(), tok, "")
	if code != 200 {
		t.Fatalf("%d %v", code, obj)
	}
	var got []float64
	for _, x := range obj["results"].([]any) {
		got = append(got, x.(map[string]any)["status"].(float64))
	}
	if !slices.Equal(got, []float64{200, 404, 400, 400}) {
		t.Errorf("estados: %v", got)
	}
	// Los permisos son los de cada lectura.
	q = url.Values{"get": {"/projects/acme/cerrado"}}
	_, obj, _ = f.send("GET", "/api/v1/batch?"+q.Encode(), f.token(t, f.beto, f.beto, authz.ProjectRead), "")
	if x := obj["results"].([]any)[0].(map[string]any); x["status"] != float64(404) {
		t.Errorf("un privado ajeno no existe: %v", x)
	}
	if code, _, _ := f.send("GET", "/api/v1/batch", tok, ""); code != 400 {
		t.Errorf("sin get: %d", code)
	}
	if code, _, _ := f.send("GET", "/api/v1/batch?get=/user", "", ""); code != 401 {
		t.Errorf("sin token: %d", code)
	}
}
