package api_test

import "testing"

func TestAnuncioDeProyectoSinPermisoNoSeEscribe(t *testing.T) {
	f := setup(t)
	f.withCommunity()
	const ruta = "/api/v1/projects/acme/abierto/announcement"

	code, obj, _, _ := f.get(ruta, "")
	if code != 200 || obj["text"] != "" {
		t.Fatalf("un público sin anuncio: %d %v", code, obj)
	}
	if code, _, _, _ := f.get("/api/v1/projects/acme/cerrado/announcement", ""); code != 404 {
		t.Errorf("un privado no se ve sin cuenta: %d", code)
	}
	for _, method := range []string{"PUT", "DELETE"} {
		if code, _, _ := f.send(method, ruta, "", `{"text":"hola"}`); code != 401 {
			t.Errorf("%s sin cuenta: %d", method, code)
		}
	}
}
