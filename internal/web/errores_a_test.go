package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// jigFalla hace que el jigd de juguete falle las peticiones que diga cual.
func jigFalla(cual func(op string, args map[string]any) bool) {
	lastJigd.mu.Lock()
	defer lastJigd.mu.Unlock()
	lastJigd.hook = func(op string, args map[string]any) (any, *jigd.Error, bool) {
		if cual(op, args) {
			return nil, &jigd.Error{Code: "Internal", Message: "roto a propósito"}, true
		}
		return nil, nil, false
	}
}

// Lo que no se pudo leer se dice: ninguna pantalla lo enseña como vacío, cero o «no hay».
func TestLoQueNoSePudoLeerSeDiceA(t *testing.T) {
	es := func(x idioma.Texto) string { return x.En(idioma.ES) }
	coleccion := func(t *testing.T, e *env) {
		e.sql(t, `UPDATE projects SET visibility = 'public' WHERE slug = 'jig'`)
		w := e.post(t, "/colecciones", url.Values{"titulo": {"Cosas"}, "donde": {"equipo"}, "proyectos": {"equipo/jig"}}, nil)
		if w.Code != http.StatusSeeOther {
			t.Fatalf("no se creó la colección: %d", w.Code)
		}
	}
	agente := func(t *testing.T, e *env) {
		if w := e.post(t, "/ajustes/agentes", url.Values{"handle": {"robot"}}, nil); w.Code != http.StatusSeeOther {
			t.Fatalf("no se creó el agente: %d", w.Code)
		}
	}
	tabla := func(nombre string) string { return "ALTER TABLE " + nombre + " RENAME TO " + nombre + "_fuera" }
	columna := func(tabla, col string) string {
		return "ALTER TABLE " + tabla + " RENAME COLUMN " + col + " TO " + col + "_fuera"
	}

	// perfilNuevo lee antes la raíz del proyecto, que queda en caché, y crea «perfil»: al romper la tabla solo la suya falla.
	perfilNuevo := func(t *testing.T, e *env) {
		ctx := context.Background()
		for range 2 {
			if w := e.get(t, "/equipo/jig/comunidad/guia"); w.Code != http.StatusOK {
				t.Fatalf("sin romper nada: %d", w.Code)
			}
		}
		org, err := e.q.GetOrgBySlug(ctx, "equipo")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "perfil", Name: "perfil", JigdProject: "perfil", Visibility: "public"}); err != nil {
			t.Fatal(err)
		}
	}

	casos := []struct {
		nombre  string
		prepara func(t *testing.T, e *env)
		rompe   []string
		ruta    string
		estado  int // 0: 200
		dice    []string
	}{
		{nombre: "editar una colección", prepara: coleccion, rompe: []string{columna("collection_items", "position")},
			ruta: "/colecciones/cosas/editar", estado: 500, dice: []string{"No pudimos leer los proyectos de la colección"}},
		{nombre: "una colección", prepara: coleccion, rompe: []string{columna("collection_items", "position")},
			ruta: "/colecciones/cosas", dice: []string{es(textos.ErrAColeccionSinLeer)}},
		{nombre: "las colecciones", rompe: []string{tabla("collection_items")},
			ruta: "/colecciones", dice: []string{es(textos.ErrAColeccionesSinLeer)}},
		{nombre: "agentes silenciados", rompe: []string{tabla("muted_agents")},
			ruta: "/ajustes/avisos", dice: []string{es(textos.ErrASilenciadosSinLeer)}},
		{nombre: "quién espera en la organización", rompe: []string{"ALTER VIEW team_reach RENAME TO team_reach_fuera"},
			ruta: "/orgs/equipo/esperan", estado: 500, dice: []string{es(textos.EnjambreAgentesEsperaSinLeer)}},
		{nombre: "passkeys en dos pasos", rompe: []string{tabla("webauthn_credentials")},
			ruta: "/ajustes/dos-pasos", estado: 500, dice: []string{es(textos.CuentasEntrarSinLeerDosPasos)}},
		{nombre: "análisis de un archivo", rompe: []string{tabla("analysis_report")},
			ruta: "/equipo/jig/archivo/src/a.go", dice: []string{es(textos.ErrAAnalisisSinLeer)}},
		{nombre: "análisis de un cambio", rompe: []string{tabla("analysis_report")},
			ruta: "/equipo/jig/cambio/2", dice: []string{es(textos.ErrAAnalisisSinLeer)}},
		{nombre: "cobertura de lo añadido", prepara: func(t *testing.T, e *env) {
			e.sql(t, `INSERT INTO analysis_report (project_id, tx, kind, tool) SELECT id, 2, 'coverage', 'lcov' FROM projects WHERE slug = 'jig'`)
		}, rompe: []string{tabla("analysis_coverage")}, ruta: "/equipo/jig/cambio/2", dice: []string{es(textos.ErrAAnalisisCambiadas)}},
		{nombre: "avisos de análisis", rompe: []string{tabla("analysis_follow")},
			ruta: "/equipo/jig/analisis", dice: []string{es(textos.ErrAAnalisisSiAvisamos)}},
		{nombre: "pruebas inestables", rompe: []string{tabla("test_case")},
			ruta: "/equipo/jig/analisis", dice: []string{es(textos.ErrAAnalisisPruebas)}},
		{nombre: "comprobaciones de un cambio", rompe: []string{tabla("change_checks")},
			ruta: "/equipo/jig/cambio/2", dice: []string{es(textos.ErrAComprobacionesLeer)}},
		{nombre: "archivos de comunidad", rompe: []string{tabla("path_current")},
			ruta: "/equipo/jig/comunidad", dice: []string{es(textos.ErrAArchivosSinLeer)}},
		{nombre: "un archivo de comunidad heredado", prepara: perfilNuevo, rompe: []string{tabla("path_current")},
			ruta: "/equipo/jig/comunidad/guia", estado: 500, dice: []string{"No pudimos leer los archivos del proyecto"}},
		{nombre: "quién destacó", rompe: []string{columna("stars", "created_at")},
			ruta: "/equipo/jig/comunidad", dice: []string{es(textos.ErrAGenteSinLeer)}},
		{nombre: "quién observa", rompe: []string{columna("project_subscriptions", "updated_at")},
			ruta: "/equipo/jig/comunidad", dice: []string{es(textos.ErrAGenteSinLeer)}},
		{nombre: "reportes abiertos", rompe: []string{tabla("appeals")},
			ruta: "/equipo/jig/comunidad", dice: []string{es(textos.ErrAModeracionSinLeer)}},
		{nombre: "issues para empezar", rompe: []string{tabla("issues")},
			ruta: "/equipo/jig/contribuir", dice: []string{es(textos.ErrAContribIssues)}},
		{nombre: "propuestas abiertas", rompe: []string{tabla("proposals")},
			ruta: "/equipo/jig/contribuir", dice: []string{es(textos.ErrAContribPropuestas)}},
		{nombre: "lo de hoy de los agentes", prepara: agente, rompe: []string{"ALTER VIEW team_reach RENAME TO team_reach_fuera"},
			ruta: "/ajustes/agentes", dice: []string{es(textos.ErrAAgenteHoySinLeer)}},
		{nombre: "resumen y traspasos de agentes", prepara: agente, rompe: []string{tabla("agent_transfers")},
			ruta: "/ajustes/agentes", dice: []string{es(textos.ErrAAgenteHoySinLeer), es(textos.ErrATraspasosSinLeer)}},
		{nombre: "el proyecto que jig tiene con ese nombre", prepara: func(t *testing.T, e *env) {
			e.sql(t, `UPDATE users SET is_instance_admin = true WHERE handle = 'ana'`)
			e.sql(t, `UPDATE projects SET jigd_unlinked_name = 'jig' WHERE slug = 'jig'`)
			jigFalla(func(op string, _ map[string]any) bool { return op == "project_info" })
		}, ruta: "/equipo/jig/enlace", dice: []string{es(textos.ErrAEnlaceSinMirar)}},
		{nombre: "corridas de pruebas", prepara: func(*testing.T, *env) {
			jigFalla(func(op string, _ map[string]any) bool { return op == "runs" })
		}, ruta: "/equipo/jig/estadisticas", dice: []string{es(textos.ErrACorridasSinLeer)}},
		{nombre: "el contenido de un archivo", prepara: func(*testing.T, *env) {
			jigFalla(func(op string, args map[string]any) bool {
				return op == "cat" && args["inline"] == true && args["path"] == "src/a.go"
			})
		}, ruta: "/equipo/jig/archivo/src/a.go", estado: -1},
		{nombre: "con qué volver a identificarse", prepara: func(t *testing.T, e *env) {
			e.sql(t, `INSERT INTO identities (user_id, provider, subject) SELECT id, 'github', '1' FROM users WHERE handle = 'ana'`)
			e.cookie = e.sesionSinConfirmar(t, "ana")
			// Las dos primeras lecturas (qué prueba hace falta) van bien y la tercera, la lista para elegir, falla.
			e.sql(t, `CREATE SEQUENCE lecturas`)
			e.sql(t, `ALTER TABLE identities RENAME TO identities_real`)
			e.sql(t, `CREATE VIEW identities AS SELECT * FROM identities_real WHERE CASE WHEN nextval('lecturas') > 2 THEN 1 / (currval('lecturas') - currval('lecturas')) = 1 ELSE true END`)
		}, ruta: "/ajustes/confirmar", estado: 500, dice: []string{es(textos.CuentasEntrarSinLeerCuenta)}},
	}
	for _, c := range casos {
		t.Run(c.nombre, func(t *testing.T) {
			e := newEnv(t)
			e.login(t)
			if c.prepara != nil {
				c.prepara(t, e)
			}
			for _, q := range c.rompe {
				e.sql(t, q)
			}
			w := e.get(t, c.ruta)
			switch {
			case c.estado == -1: // cualquier fallo vale: lo que no vale es pintarlo como binario
				if w.Code < 500 {
					t.Fatalf("%s: %d sin haber leído el archivo", c.ruta, w.Code)
				}
				return
			case c.estado == 0:
				c.estado = http.StatusOK
			}
			if w.Code != c.estado {
				t.Fatalf("%s: %d, se esperaba %d", c.ruta, w.Code, c.estado)
			}
			for _, dice := range c.dice {
				if !strings.Contains(body(w), dice) {
					t.Errorf("%s: no dice %q", c.ruta, dice)
				}
			}
		})
	}
}
