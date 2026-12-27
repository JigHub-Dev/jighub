package terminal

// «propuesta archivo»: un archivo entero como queda con la propuesta (GET …/proposals/{n}/file).

import (
	"fmt"
	"net/url"
	"strings"

	"jighub/internal/terminalid"
)

func (p *peticion) propuestaArchivo() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	q := url.Values{"path": {p.args[2]}}
	if p.marcas["mezclado"] {
		return p.propuestaArchivoMezclado(ruta, q)
	}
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
		fmt.Fprintf(p.err, p.tr("Como queda con la versión %d de la propuesta, sobre @%s.\n"), f.Version, n10(f.BaseTx))
	})
}

// propuestaArchivoMezclado baja el archivo ya juntado con la punta (--mezclado) y dice cómo subirlo resuelto.
func (p *peticion) propuestaArchivoMezclado(ruta string, q url.Values) error {
	destino, guardar := p.valores["a"]
	if _, hay := p.valores["lineas"]; hay {
		return uso("--mezclado y --lineas no van juntos.")
	}
	if guardar && p.json() {
		return uso("--a y --json no van juntos.")
	}
	q.Set("on_tip", "true")
	var fallido error
	err := leer(p, ruta+"/file", q, func(f struct {
		Number    int    `json:"number"`
		Version   int    `json:"version"`
		BaseTx    uint64 `json:"base_tx"`
		Path      string `json:"path"`
		Encoding  string `json:"encoding"`
		Content   string `json:"content"`
		Marked    bool   `json:"marked"`
		MovedFrom string `json:"moved_from"`
	}) {
		local := "ARCHIVO"
		switch {
		case f.Encoding != "utf-8":
			fallido = fallo(salidaOtro, "No es texto: no hay nada que mezclar por líneas.")
			return
		case guardar:
			if fallido = guardarNuevo(destino, f.Content); fallido != nil {
				return
			}
			local = destino
			p.di("Guardado en %s.", linea(destino))
		default:
			p.di("%s", strings.TrimSuffix(f.Content, "\n"))
		}
		if f.MovedFrom != "" {
			fmt.Fprintf(p.err, p.tr("El original renombró %s: ahora es %s.\n"), linea(f.MovedFrom), linea(f.Path))
		}
		que := p.tr("Ya va junto con lo del original: revísalo.")
		if f.Marked {
			que = p.tr("Lleva las dos versiones entre marcas: deja lo que deba quedar y borra las marcas.")
		}
		fmt.Fprintf(p.err, p.tr("Sobre @%s (versión %d). %s\nSúbelo: %s propuesta version %s %d --de %d --base @%s --poner %s --mantener\n"),
			n10(f.BaseTx), f.Version, que, terminalid.Nombre, linea(p.args[0]), f.Number, f.Version, n10(f.BaseTx), paraOrden(linea(f.Path)+"="+linea(local)))
	})
	if err != nil {
		return err
	}
	return fallido
}

// paraOrden entrecomilla lo que un intérprete de órdenes partiría.
func paraOrden(s string) string {
	if !strings.ContainsAny(s, " \t'\"$`\\&|;<>()*?[]{}#~!") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
