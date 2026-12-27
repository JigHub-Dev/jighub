package terminal

// Hasta la versión 2251 había una sola sesión, en sesion.json en la raíz de la carpeta de `jh`. Ya no se usa (ranuras.go) ni
// se migra, pero su credencial puede seguir viva: al entrar otra vez en ese mismo jighub se cierra y se borra.

import (
	"errors"
	"io/fs"
	"os"

	"jighub/internal/terminalid"
)

// limpiarVieja se llama con la sesión nueva ya guardada. El archivo de otro jighub no se toca, y si la sesión no se puede
// cerrar en el servidor tampoco se borra: quedaría viva sin nada que la recuerde.
func (p *peticion) limpiarVieja(nueva sesion) {
	ruta := p.alm.archivo()
	if _, err := os.Lstat(ruta); errors.Is(err, fs.ErrNotExist) {
		return
	}
	vieja, err := p.alm.leer()
	if errors.Is(err, errSinSesion) { // otra orden lo borró entretanto
		return
	} else if err != nil {
		p.di("Queda %s, de una versión anterior, y no se pudo leer: no se tocó. Cierra su sesión en Ajustes → Máquinas y claves → Máquinas, y borra el archivo.", ruta)
		return
	}
	if vieja.Servidor != nueva.Servidor {
		return
	}
	p.ocultos.anota(vieja.Token, vieja.Refresco)
	// Igual que «salir»: solo se cierra lo que es una sesión; un token pegado sigue valiendo hasta que se revoque en jighub.
	if vieja.Clase == claseDispositivo && p.revocar(vieja) != nil {
		p.di("La sesión de una versión anterior no se pudo cerrar en %s y sigue en %s: ciérrala en Ajustes → Máquinas y claves → Máquinas, y borra el archivo, o repite «%s entrar %s».",
			vieja.Servidor, ruta, terminalid.Nombre, vieja.Servidor)
		return
	}
	if err := os.Remove(ruta); err != nil && !errors.Is(err, fs.ErrNotExist) {
		p.di("No se pudo borrar %s, de una versión anterior: bórralo a mano.", ruta)
		return
	}
	switch {
	case vieja.Clase == claseDispositivo:
		p.di("Se cerró en %s la sesión de una versión anterior y se borró %s.", vieja.Servidor, ruta)
	case vieja.Token != nueva.Token:
		p.di("Se borró %s, de una versión anterior. Su token sigue valiendo: revócalo en jighub si ya no lo quieres.", ruta)
	default:
		p.di("Se borró %s, de una versión anterior.", ruta)
	}
}
