package web_test

import (
	"strings"
	"testing"
	"time"
)

// Con el índice de rutas vacío, cada pantalla que lee de él dice que se está calculando y no presenta el hueco como un dato;
// cuando se llena, enseñan lo suyo.
func TestPantallasConElIndiceDeRutasVacio(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	lastJigd.mu.Lock()
	lastJigd.noShow = true
	lastJigd.mu.Unlock()

	for _, c := range []struct {
		path      string
		says, not []string
	}{
		{"/equipo/jig/historia/a.go", []string{"El índice de rutas todavía se está armando"}, []string{"Ningún cambio tocó esa ruta"}},
		{"/equipo/jig/comparar/@1..@3?ruta=a.go", []string{"la lista de cambios que tocaron este archivo aparece"}, []string{"en medio", "Cambios incluidos"}},
		{"/equipo/jig/archivo/src/a.go", []string{"quién escribió esta versión y su historia aparecen"}, nil},
		{"/equipo/jig/buscar?modo=significado&q=a.go", []string{"El índice de archivos todavía se está armando"}, []string{"No encontramos nada"}},
		{"/paleta?en=equipo/jig&q=a.go", []string{"Los archivos todavía se están indexando"}, nil},
		{"/equipo/jig/simbolos?q=zzz", []string{"El índice de rutas todavía no llega"}, []string{"No encontramos ese símbolo"}},
		{"/equipo/jig/simbolos/archivo/src/a.go", []string{"El índice de rutas todavía no llega"}, []string{"No hay definiciones"}},
		{"/equipo/jig/simbolos/referencias?nombre=zzz", []string{"El índice de rutas todavía no llega"}, []string{"No encontramos otras apariciones"}},
		{"/equipo/jig/comunidad", []string{"aún no sabemos qué archivos tiene el tronco", "Comprobando"}, []string{">Falta<", "Cómo añadirlo", "Cumple "}},
		{"/equipo/jig/comunidad/conducta", []string{"Todavía no sabemos si hay Código de conducta"}, []string{"Este proyecto no tiene"}},
		{"/equipo/jig/contribuir", []string{"Todavía se está leyendo el tronco"}, []string{"no publicó una guía"}},
	} {
		b := expect(t, e.get(t, c.path), 200, c.says...)
		for _, n := range c.not {
			if strings.Contains(b, n) {
				t.Errorf("%s: con el índice vacío no puede decir %q", c.path, n)
			}
		}
	}

	lastJigd.mu.Lock()
	lastJigd.noShow = false
	lastJigd.mu.Unlock()
	e.srv.AdvanceCacheForTest(3 * time.Second) // caducan las memorias cortas (rutas, estado y paleta)
	if b := expect(t, e.get(t, "/equipo/jig/historia/a.go"), 200, "rompe una prueba", "primero"); strings.Contains(b, "se está armando") {
		t.Error("con el índice lleno la historia no puede decir que se está armando")
	}
	if b := expect(t, e.get(t, "/equipo/jig/comunidad"), 200, "Cómo añadirlo"); strings.Contains(b, "Comprobando") {
		t.Error("con el índice lleno Comunidad ya sabe lo que falta")
	}
}
