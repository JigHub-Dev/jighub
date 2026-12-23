package web_test

import "testing"

// contiene: y -contiene: miran además el contenido del archivo.
func TestBuscarConContiene(t *testing.T) {
	e := newBusqEnv(t, busqRepo(0))
	b := expect(t, e.get(t, B+"&q=func+handle+contiene%3Atodo"), 200, "internal/web/a.go")
	notContain(t, "contiene:", b, "/internal/web/b.go#")
	b = expect(t, e.get(t, B+"&q=func+handle+-contiene%3ATODO"), 200, "internal/web/b.go")
	notContain(t, "-contiene:", b, "/internal/web/a.go#")
}

// «en» admite un marcador: verde busca en lo último verificado.
func TestBuscarEnUnMarcador(t *testing.T) {
	e := newBusqEnv(t, busqRepo(0))
	expect(t, e.get(t, B+"&q=hola&en=punta"), 200, "main.go")
	expect(t, e.get(t, B+"&q=hola&en=noexiste"), 200, "no es un @N ni un marcador")
}
