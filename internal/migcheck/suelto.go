package migcheck

import "strings"

// Suelto revisa las migraciones de un proyecto alojado, no las de jighub: una tras otra, en orden y sin su historial (un índice
// único solo se reconoce por su nombre).
func Suelto() *Revisor { return &Revisor{unicos: map[string]bool{}, nuevas: map[string]bool{}} }

// Peligros devuelve, de una migración, lo que la versión que está puesta puede no soportar. Sin marcas de goose vale el archivo
// entero.
func (r *Revisor) Peligros(nombre, src string) []Hallazgo {
	if !strings.Contains(src, "-- +goose Up") {
		src = "-- +goose Up\n" + src
	}
	var out []Hallazgo
	for _, h := range r.revisarTexto(nombre, src) {
		// El aviso de `org_id` solo vale para el aislamiento por organización de jighub.
		if h.Rompe && !strings.Contains(h.Detalle, "org_id") {
			out = append(out, h)
		}
	}
	return out
}
