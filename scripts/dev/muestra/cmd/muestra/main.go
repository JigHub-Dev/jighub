// Comando muestra evalúa las expresiones que recibe como argumentos o por la entrada estándar.
package main

import (
	"bufio"
	"fmt"
	"os"

	"muestra.local/calculadora/internal/almacen"
	"muestra.local/calculadora/internal/calc"
)

func main() {
	h := almacen.Nuevo(20)
	if len(os.Args) > 1 {
		for _, expr := range os.Args[1:] {
			imprimir(h, expr)
		}
		return
	}
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		imprimir(h, sc.Text())
	}
}

func imprimir(h *almacen.Historial, expr string) {
	v, err := calc.Evaluar(expr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", expr, err)
		return
	}
	h.Agregar(expr, v)
	fmt.Printf("%s = %g\n", expr, v)
}
