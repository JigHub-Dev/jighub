package terminal

import "os"

// guardarNotas escribe el markdown de unas notas tal cual, para corregirlo y devolverlo con --notas-de: en pantalla va
// sangrado. No pisa nada.
func (p *peticion) guardarNotas(destino, notas string) error {
	f, err := os.OpenFile(destino, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return fallo(salidaOtro, "No se guardó en "+linea(destino)+": ya existe o no se puede escribir ahí.")
	}
	_, err = f.WriteString(notas)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(destino) // lo creó esta orden: a medias estorbaría al repetirla
		return fallo(salidaOtro, "No se pudo escribir "+linea(destino)+".")
	}
	p.di("Notas guardadas en %s.", linea(destino))
	return nil
}
