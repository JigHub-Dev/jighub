package terminal

// `jh abrir` es lo contrario de «jh leer»: dice la dirección de la web de lo que se nombra en la terminal, para pasársela a una
// persona. No pide nada al servidor ni abre un navegador.

import (
	"encoding/json"

	"jighub/internal/enlaceweb"
)

const usoDeAbrir = "Di qué abrir: @12, @3..@9, #7, issue 7, propuesta 4, discusion 5, pagina inicio, ejecucion ID, version v1, buscar TEXTO o una ruta (main.go:3-9)."

func ordenAbrir() orden {
	return orden{ruta: "abrir", args: "<org/proyecto> [qué] [cuál]", opts: "[--cambio @N] [--tronco T]", n: 1, mas: 2, valores: []string{"cambio", "tronco"}, hacer: (*peticion).direccionWeb,
		ayuda: "La dirección en la web de lo que nombras: la imprime, no abre nada. Sin «qué», la del proyecto.\nQué: un cambio (@12, v1@12), una comparación (@3..@9), un issue (#7 o issue 7), propuesta N, discusion N, pagina NOMBRE,\nejecucion ID, version ETIQUETA, hito ID, despliegue ID, incidente ID, buscar TEXTO, issues, propuestas, discusiones, versiones,\nverificacion, o una ruta, con :3 o :3-9 para las líneas (una ruta como «docs/api», que parece un proyecto, se escribe ./docs/api\nsi usas JH_PROYECTO). --cambio @N fija la ruta en ese cambio y --tronco mira el de una versión.\nEjemplos:\n  jh abrir acme/api @40\n  jh abrir acme/api internal/server.go:120-140 --cambio @40\nLo contrario es «jh leer <enlace>»."}
}

func (p *peticion) direccionWeb() error {
	s, err := p.sesionVigente("")
	if err != nil {
		return err
	}
	a := p.args
	// Con JH_PROYECTO el proyecto se puede callar: lo que no tiene forma de proyecto es lo que se abre.
	if dicho := p.e.Var(variableProyecto); dicho != "" && !reProyecto.MatchString(a[0]) && reProyecto.MatchString(dicho) {
		a = append([]string{dicho}, a...)
	}
	if !reProyecto.MatchString(a[0]) || len(a) > 3 {
		return uso("El proyecto se escribe organización/proyecto. " + usoDeAbrir)
	}
	var que, cual string
	if len(a) > 1 {
		que = a[1]
	}
	if len(a) > 2 {
		cual = a[2]
	}
	e, ok := enlaceweb.Nombrado(a[0], que, cual, p.valores["cambio"], p.valores["tronco"])
	if !ok {
		return uso(usoDeAbrir)
	}
	dir, ok := enlaceweb.Direccion(s.Servidor, e)
	if !ok {
		return uso(usoDeAbrir)
	}
	if p.json() {
		b, err := json.Marshal(map[string]string{"url": dir})
		if err != nil {
			return err
		}
		return escribeJSON(p.e.Salida, p.ocultos, b)
	}
	p.di("%s", linea(dir))
	return nil
}
