package web_test

import "testing"

// «Solo nombres de archivo» en la búsqueda entre proyectos: los que se llaman así, solo de lo que se puede leer.
func TestBuscarNombresEntreProyectos(t *testing.T) {
	e := globalEnv(t)
	// Vale con que el nombre lleve lo escrito: db.go también lleva «b.go», así que son dos por proyecto.
	b := expect(t, e.get(t, "/buscar/codigo?nombres=1&q=b.go"), 200, "4 archivos en 2 proyectos", `href="/equipo/jig/archivo/@2/internal/web/b.go"`,
		`href="/equipo/otro/archivo/@2/internal/web/b.go"`, `name="nombres" value="1" checked`)
	notContain(t, "privado ajeno", b, "zzoculto", "zzajena", "Avisarme si aparece")
	expect(t, e.get(t, "/buscar/codigo?nombres=1&q=nohaynada"), 200, "Ningún archivo se llama así")
}
