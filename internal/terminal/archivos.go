package terminal

import "os"

// abrir abre un archivo corriente que la persona nombró.
func abrir(ruta string) (*os.File, error) {
	info, err := os.Stat(ruta)
	if err != nil || !info.Mode().IsRegular() {
		return nil, uso("No se pudo abrir el archivo «" + linea(ruta) + "».")
	}
	f, err := os.Open(ruta)
	if err != nil {
		return nil, uso("No se pudo abrir el archivo «" + linea(ruta) + "».")
	}
	return f, nil
}
