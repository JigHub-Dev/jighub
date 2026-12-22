package jigd

import "testing"

// Un 404 que no viene de jig no dice que el proyecto no exista.
func TestSoloJigDiceQueYaNoExiste(t *testing.T) {
	proxy := decodeResponse("project_access", 404, []byte("<html>404 Not Found</html>"), nil)
	jig := decodeResponse("project_access", 404, []byte(`{"ok":false,"error":{"code":"NotFound","message":"no existe"}}`), nil)
	mudo := decodeResponse("project_access", 404, []byte(`{"ok":false}`), nil)
	if IsMissing(proxy) || IsMissing(mudo) || !IsMissing(jig) || !IsNotFound(proxy) {
		t.Fatalf("proxy %v, sin error %v, jig %v", proxy, mudo, jig)
	}
}
