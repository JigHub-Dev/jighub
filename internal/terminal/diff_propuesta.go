package terminal

// El diff entero de una propuesta (el `gh pr diff`): para leerlo, o para aplicarlo en una carpeta y probarla.

import (
	"io"
	"os"
	"strings"
)

type diffPropuesta struct {
	Number  int      `json:"number"`
	Version int      `json:"version"`
	BaseTx  uint64   `json:"base_tx"`
	Diff    string   `json:"diff"`
	Omitted []string `json:"omitted"`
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
	if err := leer(p, ruta+"/diff", nil, func(x diffPropuesta) {
		if len(x.Omitted) > 0 { // por la salida de errores: no estropea el parche de quien lo pasa por una tubería
			var rutas []string
			for _, r := range x.Omitted {
				rutas = append(rutas, linea(r))
			}
			io.WriteString(p.err, "No van en el diff (binarios o demasiado grandes): "+strings.Join(rutas, ", ")+"\n")
		}
		if destino == "" {
			if limpiar(x.Diff) != x.Diff {
				io.WriteString(p.err, "Se quitaron caracteres de control: para aplicarlo usa --a ARCHIVO, que lo guarda tal cual.\n")
			}
			io.WriteString(p.out, x.Diff)
			return
		}
		if noGuardado = guardarNuevo(destino, x.Diff); noGuardado == nil {
			p.di("Guardado en %s: la versión %d de la propuesta #%d, hecha sobre @%d.", linea(destino), x.Version, x.Number, x.BaseTx)
			p.di("Para probarla, en una carpeta de «jig start»: patch -p1 < %s", linea(destino))
		}
	}); err != nil {
		return err
	}
	return noGuardado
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
		return mal
	}
	return nil
}
