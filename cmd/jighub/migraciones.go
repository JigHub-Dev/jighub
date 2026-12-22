package main

import (
	"fmt"
	"io"
	"strconv"

	"jighub/internal/db"
)

// salida es el código con el que termina una orden que ya escribió su respuesta.
type salida int

func (s salida) Error() string { return "salida " + strconv.Itoa(int(s)) }

// salidaRequiereCorte distingue «no actualices sin parar la versión en marcha» de un fallo de la orden (1).
const salidaRequiereCorte salida = 3

// informarMigraciones escribe lo que falta y devuelve salidaRequiereCorte si no se puede actualizar sin cortes.
func informarMigraciones(w io.Writer, p db.Pendientes) error {
	if len(p.Desconocidas) > 0 {
		fmt.Fprintf(w, "La base tiene %d migraciones que este binario no conoce (es de una versión posterior): %v\n", len(p.Desconocidas), p.Desconocidas)
	}
	if len(p.Goose)+len(p.River) == 0 {
		fmt.Fprintln(w, "No hay migraciones pendientes: se puede actualizar sin corte.")
		return nil
	}
	fmt.Fprintf(w, "Pendientes: %d de jighub y %d de River.\n", len(p.Goose), len(p.River))
	if p.BaseVacia {
		fmt.Fprintln(w, "La base está vacía (instalación nueva): no hay versión en marcha que proteger.")
		return nil
	}
	for _, n := range p.Goose {
		fmt.Fprintln(w, "  "+n)
	}
	for _, v := range p.River {
		fmt.Fprintf(w, "  river %03d\n", v)
	}
	for _, h := range p.Hallazgos {
		nivel := "aviso"
		if h.Corte() {
			nivel = "CORTE"
		}
		fmt.Fprintf(w, "%s %s\n", nivel, h)
	}
	if p.RequiereCorte() {
		fmt.Fprintln(w, "REQUIERE CORTE: la versión en marcha no soporta estas migraciones. Párala antes de arrancar la nueva "+
			"(docs/ACTUALIZAR.md «Migraciones compatibles»).")
		return salidaRequiereCorte
	}
	fmt.Fprintln(w, "Compatibles con la versión en marcha: se puede actualizar sin corte.")
	return nil
}
