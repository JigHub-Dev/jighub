package terminal

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
)

// Lo que se vigila de un proyecto para recibir avisos. Son de personas: a un agente la API se lo niega.

func ordenesVigilar() []orden {
	return []orden{
		{ruta: "vigilar", args: "<org/proyecto> [ruta...]", opts: "[--desde @N] [--tronco T] [--plazo T] [--simbolo S,S] [--sin-agente A] [--todo]", n: 1, mas: 50,
			valores: []string{"desde", "tronco", "plazo", "simbolo", "sin-agente"}, marcas: []string{"todo"}, hacer: (*peticion).vigilar, // cambios_debajo.go
			ayuda: "Aguarda a que otro cambie lo tuyo: archivos, carpetas (acabadas en «/»), líneas (src/a.go:10-40) o --simbolo archivo#Nombre; sin\nrutas, todo. Sin --desde empieza en la punta y sin --plazo aguarda 30m. No cuenta lo de tu agente (JIG_AGENT) salvo --todo.\nAl terminar dice con qué seguir, con tus líneas donde hayan quedado. Ejemplo: jh vigilar acme/api src/ --desde @110 --plazo 10m" + ayudaSalidaEspera},
		{ruta: "tronco novedades", args: "<org/proyecto>", opts: "[--visto]", n: 1, marcas: []string{"visto"}, hacer: (*peticion).troncoNovedades,
			ayuda: "Qué entró en el tronco principal desde la última vez que lo diste por visto, sin contar lo tuyo. Con --visto, lo apunta."},
		{ruta: "vigilar versiones", args: "<org/proyecto>", opts: "[--versiones si|no] [--marcadores A,B]", n: 1,
			valores: []string{"versiones", "marcadores"}, hacer: (*peticion).vigilarVersiones,
			ayuda: "Enseña o cambia tus avisos de versiones y marcadores móviles. Sin opciones solo los enseña; --marcadores cambia la lista entera\ny con \"\" la vacía. Solo para personas."},
		{ruta: "marcador seguir", args: "<org/proyecto> <nombre|patrón>", n: 2, hacer: (*peticion).marcadorSeguir,
			ayuda: "Te avisa cuando ese marcador móvil se mueva o se borre, o, con un patrón entre comillas (\"entorno-*\"), cuando se cree, se mueva o\nse borre uno que encaje. El aviso llega a «Para mirar» con el @N de antes y el de después; lo que muevas tú no avisa. Solo para personas."},
		{ruta: "marcador dejar", args: "<org/proyecto> <nombre|patrón>", n: 2, hacer: (*peticion).marcadorDejar,
			ayuda: "Deja de avisarte de ese marcador o patrón (el texto, como lo seguiste). Solo para personas."},
		{ruta: "vigilar rutas", args: "<org/proyecto>", opts: optLista, n: 1, valores: enLista, hacer: (*peticion).vigilarRutas,
			ayuda: "Enseña o cambia las rutas de las que recibes aviso cuando entra un cambio. Sin opciones solo las enseña. Solo para personas."},
	}
}

type vigiliaVersiones struct {
	Releases bool `json:"releases"`
	Markers  []struct {
		Name     string `json:"name"`
		Watching bool   `json:"watching"`
	} `json:"markers"`
}

func siNo(v bool) string {
	if v {
		return "si"
	}
	return "no"
}

func (p *peticion) vigilarVersiones() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	ruta += "/release-watch"
	pintar := func(v vigiliaVersiones) {
		p.di("Versiones: %s", siNo(v.Releases))
		for _, m := range v.Markers {
			p.di("Marcador %s: %s", linea(m.Name), siNo(m.Watching))
		}
	}
	versiones, cambiaVersiones := p.valores["versiones"]
	marcadores, cambiaMarcadores := p.valores["marcadores"]
	if !cambiaVersiones && !cambiaMarcadores {
		return leer(p, ruta, nil, pintar)
	}
	if cambiaVersiones && versiones != "si" && versiones != "no" {
		return fallo(salidaUso, "--versiones es «si» o «no».")
	}
	// El PUT sustituye todo: lo que no se pide cambiar se lee antes.
	datos, err := p.api(http.MethodGet, ruta, nil, nil)
	if err != nil {
		return err
	}
	var hay vigiliaVersiones
	if json.Unmarshal(datos, &hay) != nil {
		return fallo(salidaServidor, "El servidor contestó algo que no se entiende.")
	}
	if cambiaVersiones {
		hay.Releases = versiones == "si"
	}
	nombres := []string{}
	if cambiaMarcadores {
		for _, m := range strings.Split(marcadores, ",") {
			if m = strings.TrimSpace(m); m != "" {
				nombres = append(nombres, m)
			}
		}
	} else {
		for _, m := range hay.Markers {
			if m.Watching {
				nombres = append(nombres, m.Name)
			}
		}
	}
	return hecho(p, http.MethodPut, ruta, nil, map[string]any{"releases": hay.Releases, "markers": nombres}, pintar)
}

func (p *peticion) marcadorSeguir() error { return p.marcadorAviso(true) }

func (p *peticion) marcadorDejar() error { return p.marcadorAviso(false) }

// marcadorAviso añade o quita uno de lo que se vigila: el PUT sustituye todo, así que se parte de lo que hay.
func (p *peticion) marcadorAviso(seguir bool) error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	nombre, err := p.marcadorNombre()
	if err != nil {
		return err
	}
	ruta += "/release-watch"
	datos, err := p.api(http.MethodGet, ruta, nil, nil)
	if err != nil {
		return err
	}
	var hay vigiliaVersiones
	if json.Unmarshal(datos, &hay) != nil {
		return fallo(salidaServidor, "El servidor contestó algo que no se entiende.")
	}
	nombres := []string{}
	for _, m := range hay.Markers {
		if m.Watching && m.Name != nombre {
			nombres = append(nombres, m.Name)
		}
	}
	if seguir {
		nombres = append(nombres, nombre)
	}
	return hecho(p, http.MethodPut, ruta, nil, map[string]any{"releases": hay.Releases, "markers": nombres}, func(vigiliaVersiones) {
		if seguir {
			p.di("Sigues %s.", linea(nombre))
		} else {
			p.di("Ya no sigues %s.", linea(nombre))
		}
	})
}

type vigiliaRutas struct {
	Paths []string `json:"paths"`
}

func (p *peticion) vigilarRutas() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	ruta += "/path-watch"
	pintar := func(v vigiliaRutas) {
		if len(v.Paths) == 0 {
			p.di("No vigilas ninguna ruta.")
		}
		for _, x := range v.Paths {
			p.di("%s", linea(x))
		}
	}
	poner, quitar := comas(p.valores["poner"]), comas(p.valores["quitar"])
	if len(poner) == 0 && len(quitar) == 0 {
		return leer(p, ruta, nil, pintar)
	}
	// El PUT sustituye la lista entera: se parte de la que hay.
	datos, err := p.api(http.MethodGet, ruta, nil, nil)
	if err != nil {
		return err
	}
	var hay vigiliaRutas
	if json.Unmarshal(datos, &hay) != nil {
		return fallo(salidaServidor, "El servidor contestó algo que no se entiende.")
	}
	quedan := []string{}
	for _, x := range append(hay.Paths, poner...) {
		if !slices.Contains(quitar, x) && !slices.Contains(quedan, x) {
			quedan = append(quedan, x)
		}
	}
	return hecho(p, http.MethodPut, ruta, nil, vigiliaRutas{Paths: quedan}, pintar)
}
