package terminal

// «propuesta archivo»: un archivo entero como queda con la propuesta (GET …/proposals/{n}/file).

import (
	"fmt"
	"net/url"
	"strings"
)

func (p *peticion) propuestaArchivo() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	q := url.Values{"path": {p.args[2]}}
	if destino, ok := p.valores["a"]; ok {
		return p.archivoGuardar(ruta, destino, q) // misma forma que la del código: <ruta>/file?format=raw
	}
	desde, hasta, err := tramoLineas(p.valores["lineas"])
	if err != nil {
		return err
	}
	return leer(p, ruta+"/file", q, func(f struct {
		Version  int    `json:"version"`
		BaseTx   uint64 `json:"base_tx"`
		Size     int64  `json:"size"`
		Encoding string `json:"encoding"`
		Content  string `json:"content"`
	}) {
		if f.Encoding != "utf-8" {
			p.di("No es texto (%d B). Guárdalo con --a ARCHIVO.", f.Size)
		} else {
			// El contenido es de otra persona: el filtro de salida le quita los caracteres de control.
			texto := strings.TrimSuffix(f.Content, "\n")
			if desde > 0 {
				todas := strings.Split(texto, "\n")
				if desde > len(todas) {
					p.di("El archivo tiene %d líneas: no hay línea %d.", len(todas), desde)
					return
				}
				texto = strings.Join(todas[desde-1:min(hasta, len(todas))], "\n")
			}
			p.di("%s", texto)
		}
		// Va por la salida de errores: la salida es el archivo y puede ir a parar a otro.
		fmt.Fprintf(p.err, "Como queda con la versión %d de la propuesta, sobre @%s.\n", f.Version, n10(f.BaseTx))
	})
}
