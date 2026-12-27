package terminal

// El diff entero de una propuesta (el `gh pr diff`): para leerlo, o para aplicarlo en una carpeta y probarla.

import (
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"
)

type diffPropuesta struct {
	Number  int      `json:"number"`
	Version int      `json:"version"`
	BaseTx  uint64   `json:"base_tx"`
	Diff    string   `json:"diff"`
	Omitted []string `json:"omitted"`
	Since   int      `json:"since"`
	Mixed   []string `json:"mixed"`
	Hidden  int      `json:"hidden_lines"`
	Only    []string `json:"space_only"`
}

func (p *peticion) propuestaDiff() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	destino := p.valores["a"]
	if destino != "" && p.json() {
		return uso("Usa --a o --json, no los dos.")
	}
	var noGuardado error
	q := url.Values{}
	if err := p.desdeVersion(q); err != nil {
		return err
	}
	recortado, err := p.recorte(q)
	if err != nil {
		return err
	}
	if recortado && destino != "" {
		return uso("Con --sin-espacios o --contexto el diff es para leer, no para aplicar: no van con --a.")
	}
	if err := leer(p, ruta+"/diff", q, func(x diffPropuesta) {
		if len(x.Omitted) > 0 { // por la salida de errores: no estropea el parche de quien lo pasa por una tubería
			var rutas []string
			for _, r := range x.Omitted {
				rutas = append(rutas, linea(r))
			}
			io.WriteString(p.err, p.tr("No van en el diff (binarios o demasiado grandes): ")+strings.Join(rutas, ", ")+"\n")
		}
		if x.Since > 0 {
			if x.Since == x.Version {
				io.WriteString(p.err, p.tr("No cambió nada: la versión ")+strconv.Itoa(x.Since)+p.tr(" es la actual.\n"))
				if destino != "" {
					return
				}
			} else if x.Diff == "" && len(x.Omitted) == 0 {
				io.WriteString(p.err, p.tr("De la versión ")+strconv.Itoa(x.Since)+p.tr(" a la ")+strconv.Itoa(x.Version)+p.tr(" los archivos quedan igual.\n"))
			}
			if len(x.Mixed) > 0 {
				var rutas []string
				for _, r := range x.Mixed {
					rutas = append(rutas, linea(r))
				}
				io.WriteString(p.err, p.tr("El tronco también cambió estos archivos entre las dos versiones; su diff trae líneas suyas: ")+strings.Join(rutas, ", ")+"\n")
			}
		}
		if recortado {
			io.WriteString(p.err, p.tr("Diff recortado para leerlo: no lo apliques como parche.\n"))
			if n := p.notaEspacios(x.Hidden, false); n != "" {
				io.WriteString(p.err, n+"\n")
			}
			for _, r := range x.Only {
				io.WriteString(p.err, p.tr("Solo cambió en espacios, sin diff: ")+linea(r)+"\n")
			}
		}
		if destino == "" {
			if limpiar(x.Diff) != x.Diff {
				io.WriteString(p.err, p.tr("Se quitaron caracteres de control: para aplicarlo usa --a ARCHIVO, que lo guarda tal cual.\n"))
			}
			io.WriteString(p.out, x.Diff)
			return
		}
		if noGuardado = guardarNuevo(destino, x.Diff); noGuardado == nil && x.Since > 0 {
			p.di("Guardado en %s: lo que cambió de la versión %d a la %d de la propuesta #%d (para leer, no para aplicar).", linea(destino), x.Since, x.Version, x.Number)
		} else if noGuardado == nil {
			p.di("Guardado en %s: la versión %d de la propuesta #%d, hecha sobre @%d.", linea(destino), x.Version, x.Number, x.BaseTx)
			p.di("Para probarla, en una carpeta de «jig start»: patch -p1 < %s", linea(destino))
		}
	}); err != nil {
		return err
	}
	return noGuardado
}

// desdeVersion pone en q el since de --desde: el número de una versión o «revision».
func (p *peticion) desdeVersion(q url.Values) error {
	desde := p.valores["desde"]
	if desde == "" {
		return nil
	}
	if desde == "revision" {
		desde = "review"
	} else if n, err := strconv.Atoi(desde); err != nil || n < 1 {
		return uso("--desde es el número de una versión o «revision» (la última que revisaste).")
	}
	q.Set("since", desde)
	return nil
}

// guardarNuevo escribe un archivo que no existía, con el texto tal cual. No pisa nada.
func guardarNuevo(destino, texto string) error {
	mal := fallo(salidaOtro, "No se guardó en "+linea(destino)+": ya existe o no se puede escribir ahí.")
	f, err := os.OpenFile(destino, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return mal
	}
	_, err = f.WriteString(texto)
	if cerrar := f.Close(); err == nil {
		err = cerrar
	}
	if err != nil {
		_ = os.Remove(destino) // lo creó esta orden: a medias estorbaría al repetirla
		return mal
	}
	return nil
}
