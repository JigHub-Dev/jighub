package web_test

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Rutas de página completa que un usuario con sesión puede abrir en el entorno de prueba (proyecto equipo/jig con 3 cambios,
// un issue, una discusión y una propuesta sembrados por siembraA11y). Cada una pasa por checkA11y.
var paginasA11y = []string{
	"/proyectos", "/", "/colecciones", "/para-empezar", "/para-empezar/proyectos", "/enviado", "/buscar?q=jig", "/para-mirar", "/avisos", "/u/ana", "/equipo",
	"/ajustes/perfil", "/ajustes/seguridad", "/ajustes/registro", "/ajustes/tokens", "/ajustes/agentes", "/ajustes/conectar", "/ajustes/avisos", "/ajustes/bloqueados", "/ajustes/datos", "/ajustes/borrar",
	"/orgs", "/orgs/equipo/proyectos", "/orgs/equipo/miembros", "/orgs/equipo/equipos", "/orgs/equipo/agentes", "/orgs/equipo/auditoria", "/orgs/equipo/seguridad/scim", "/orgs/equipo/reglas", "/orgs/equipo/proyectos-nuevos", "/orgs/equipo/redes", "/orgs/equipo/referencias", "/orgs/equipo/roles",
	"/u/ana/reportar", "/u/ana/listas",
	"/equipo/jig/", "/equipo/jig/arbol/", "/equipo/jig/arbol/src", "/equipo/jig/archivo/README.md", "/equipo/jig/historia", "/equipo/jig/debajo?desde=1", "/equipo/jig/borrados", "/equipo/jig/peso", "/equipo/jig/mas-cambiados", "/equipo/jig/buscar?modo=cambios&q=hola",
	"/equipo/jig/editar/README.md", "/equipo/jig/crear/", "/equipo/jig/eliminar/README.md", "/equipo/jig/mover/README.md", "/equipo/jig/nueva-carpeta/", "/equipo/jig/subir/", "/equipo/jig/varios", "/equipo/jig/parche",
	"/equipo/jig/comparar/1..3", "/equipo/jig/tronco", "/equipo/jig/troncos",
	"/equipo/jig/cambio/2", "/equipo/jig/cambio/2/archivos", "/equipo/jig/cambio/2/revision",
	"/equipo/jig/issues", "/equipo/jig/issues/nuevo", "/equipo/jig/issues/plan", "/equipo/jig/issues/tablero", "/equipo/jig/issues/1", "/equipo/jig/hitos", "/equipo/jig/filtros", "/equipo/jig/etiquetas",
	"/equipo/jig/propuestas", "/equipo/jig/propuestas/nueva", "{prop}", "{prop}/archivos", "{prop}/versiones", "{prop}/repartir",
	"/equipo/jig/versiones", "/equipo/jig/versiones/nueva",
	"/equipo/jig/discusiones", "/equipo/jig/discusiones/nueva", "/equipo/jig/discusiones/1",
	"/equipo/jig/comunidad", "/equipo/jig/derivados", "/equipo/jig/derivar",
	"/equipo/jig/enjambre", "/equipo/jig/enjambre/listo", "/equipo/jig/enjambre/recados", "/equipo/jig/verificacion", "/equipo/jig/estadisticas", "/equipo/jig/trafico",
	"/equipo/jig/ajustes", "/equipo/jig/ajustes/acceso", "/equipo/jig/ajustes/presentacion", "/equipo/jig/ajustes/secciones", "/equipo/jig/ajustes/discusiones", "/equipo/jig/ajustes/preguntas", "/equipo/jig/notas-agentes", "/equipo/jig/ajustes/cola", "/equipo/jig/ajustes/alertas", "/equipo/jig/ajustes/copiar-enjambre", "/equipo/jig/ajustes/espacio", "/equipo/jig/moderacion", "/equipo/jig/reportar",
	"/equipo/jig/ajustes/ci", "/orgs/equipo/identidad-ci", "/equipo/jig/ajustes/reglas", "/equipo/jig/ajustes/referencias", "/equipo/jig/congelacion", "/equipo/jig/ajustes/notas-de-version", "/equipo/jig/ajustes/analisis",
	"/equipo/jig/entornos", "/equipo/jig/entornos/pruebas", "/equipo/jig/entornos/pruebas/subida", "/equipo/jig/ajustes/entornos",
}

// siembraA11y deja datos suficientes para que las páginas tengan listas, hilos y formularios con contenido.
func siembraA11y(t *testing.T, e *env) (prop string) {
	t.Helper()
	e.get(t, "/equipo/jig/tronco")
	base := "/equipo/jig/issues"
	e.post(t, base, url.Values{"titulo": {"Falla el arranque"}, "campo_que-paso": {"Mira @3 y la nota"}, "campo_esperaba": {"Que arranque"}, "plantilla": {"fallo"}}, nil)
	e.post(t, base+"/1/comentarios", url.Values{"body": {"Lo reproduzco"}}, nil)
	e.post(t, "/equipo/jig/hitos", url.Values{"titulo": {"v1"}, "fecha": {"2027-01-31"}}, nil)
	e.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"preguntas"}, "titulo": {"¿Cómo se prueba?"}, "texto": {"Quiero correr las pruebas."}})
	w := e.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {"Una guía"}, "descripcion": {"Cuenta **cómo**."}, "modo": {"archivo"}, "ruta": {"docs/guia.md", "", ""}, "contenido": {"# Guía\n", "", ""}})
	e.post(t, "/equipo/jig/cambio/2/comentarios", url.Values{"body": {"Revisa este caso"}}, nil)
	// Un entorno que pide visto bueno, con un pedido abierto.
	e.cpost(t, "/equipo/jig/ajustes/entornos", url.Values{"nuevo": {"1"}, "nombre": {"pruebas"}, "orden": {"1"}, "quien": {"entran"}, "aprobacion": {"1"}})
	e.cpost(t, "/equipo/jig/entornos/pruebas/desplegar", url.Values{"cambio": {"2"}, "nota": {"primera"}})
	if w.Code != 303 || w.Header().Get("Location") == "" {
		t.Fatalf("sembrar la propuesta: %d %s", w.Code, w.Body.String()[:min(len(w.Body.String()), 300)])
	}
	return w.Header().Get("Location")
}

// volcarA11y guarda el HTML de cada página en $JIGHUB_A11Y_DUMP (un archivo por ruta) para auditarlo con axe-core en un navegador.
func volcarA11y(t *testing.T, ruta, html string) {
	dir := os.Getenv("JIGHUB_A11Y_DUMP")
	if dir == "" {
		return
	}
	_ = os.MkdirAll(dir, 0o755)
	nombre := strings.Trim(strings.NewReplacer("/", "_", "?", "_", "=", "_", "..", "-").Replace(ruta), "_")
	if nombre == "" {
		nombre = "inicio"
	}
	if err := os.WriteFile(filepath.Join(dir, nombre+".html"), []byte(html), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestAccesibilidadDePaginas es la red barata de WCAG: cada pantalla debe tener un h1, landmarks, enlace de salto, nombres
// accesibles en controles, ids únicos y referencias ARIA válidas. No sustituye a axe ni a la revisión a mano (docs/ACCESIBILIDAD.md).
func TestAccesibilidadDePaginas(t *testing.T) {
	e := newEnv(t)
	// Anónimo, antes de que exista el dueño: el alta inicial.
	for _, ruta := range []string{"/registro"} {
		w := e.get(t, ruta)
		if w.Code != 200 {
			t.Errorf("%s: %d", ruta, w.Code)
			continue
		}
		b := body(w)
		volcarA11y(t, ruta, b)
		for _, f := range checkA11y(b) {
			t.Errorf("%s: %s", ruta, f)
		}
	}
	e.login(t)
	prop := siembraA11y(t, e)
	for _, ruta := range paginasA11y {
		ruta = strings.ReplaceAll(ruta, "{prop}", prop)
		w := e.get(t, ruta)
		if w.Code != 200 {
			t.Errorf("%s: código %d (la lista de páginas de a11y_test.go quedó vieja)", ruta, w.Code)
			continue
		}
		b := body(w)
		volcarA11y(t, ruta, b)
		for _, f := range checkA11y(b) {
			t.Errorf("%s: %s", ruta, f)
		}
	}
	// Sin sesión: entrar e invitaciones públicas.
	e.cookie = nil
	for _, ruta := range []string{"/entrar", "/", "/equipo/jig/"} {
		w := e.get(t, ruta)
		if w.Code != 200 {
			continue // el proyecto es privado: no hay página que revisar
		}
		b := body(w)
		volcarA11y(t, "anon"+ruta, b)
		for _, f := range checkA11y(b) {
			t.Errorf("anónimo %s: %s", ruta, f)
		}
	}
}
