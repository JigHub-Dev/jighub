package terminal

// ---- quién sigue a quién: «yo» es quien tiene la sesión ----

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

func ordenesSeguidores() []orden {
	return []orden{
		{ruta: "seguidos", opts: "[--de seguidos|observados] [--quien N] [--tipo persona|agente] [--que cambios|versiones|anuncios|proyectos|estrellas|hechos] " + optPagina, valores: append([]string{"de", "quien", "tipo", "que"}, paginadas...), hacer: (*peticion).seguidosActividad,
			ayuda: "Lo que pasó en lo que sigues (cuentas, organizaciones y temas) y en los proyectos que observas, versiones publicadas\nincluidas. Con --que, solo una clase."},
		{ruta: "cuenta trabajo", args: "<nombre|yo>", opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).cuentaTrabajo, ayuda: "Qué ha hecho una persona o un agente en los proyectos que puedes leer."},
		{ruta: "cuenta seguidores", args: "<nombre|yo>", opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).cuentaSeguidores, ayuda: "Quién sigue a una persona o a un agente."},
		{ruta: "cuenta siguiendo", args: "<nombre|yo>", opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).cuentaSiguiendo, ayuda: "A quién sigue: personas, agentes y organizaciones."},
	}
}

func (p *peticion) cuentaSeguidores() error {
	return p.seguidos("followers", "No la sigue nadie que puedas ver.")
}

func (p *peticion) cuentaSiguiendo() error {
	return p.seguidos("following", "No sigue a nadie que puedas ver.")
}

// cuentaTrabajo son las tareas recientes, la última primero.
func (p *peticion) cuentaTrabajo() error {
	name, q, err := p.cuentaYPagina()
	if err != nil {
		return err
	}
	return lista(p, "/api/v1/users/"+name+"/work", q, "No hay trabajo de los últimos 90 días en proyectos que puedas leer.", func(x struct {
		Project  string `json:"project"`
		Motive   string `json:"motive"`
		LastTx   int64  `json:"last_tx"`
		Reverted bool   `json:"reverted"`
	}) {
		mark := ""
		if x.Reverted {
			mark = "  (con revertidos)"
		}
		p.di("%s @%d%s  %s", linea(x.Project), x.LastTx, mark, linea(x.Motive))
	})
}

// cuentaYPagina es la cuenta del primer argumento, lista para la ruta, y la página pedida.
func (p *peticion) cuentaYPagina() (string, url.Values, error) {
	if p.args[0] == "yo" {
		datos, err := p.api(http.MethodGet, "/api/v1/user", nil, nil)
		if err != nil {
			return "", nil, err
		}
		var me struct {
			Handle string `json:"handle"`
		}
		if json.Unmarshal(datos, &me) != nil || me.Handle == "" {
			return "", nil, fallo(salidaServidor, "El servidor contestó algo que no se entiende.")
		}
		p.args[0] = me.Handle
	}
	name, err := p.cuentaRuta()
	if err != nil {
		return "", nil, err
	}
	q, err := p.pagina()
	return name, q, err
}

func (p *peticion) seguidos(lado, vacia string) error {
	name, q, err := p.cuentaYPagina()
	if err != nil {
		return err
	}
	kinds := map[string]string{"person": "persona", "agent": "agente", "org": "organización"}
	return lista(p, "/api/v1/users/"+name+"/"+lado, q, vacia, func(x struct {
		Kind   string `json:"kind"`
		Handle string `json:"handle"`
	}) {
		p.di("%s  (%s)", linea(x.Handle), kinds[x.Kind])
	})
}

// seguidosActividad es la página Actividad en texto, lo más reciente primero.
func (p *peticion) seguidosActividad() error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	sources := map[string]string{"": "", "seguidos": "followed", "observados": "watched"}
	kinds := map[string]string{"": "", "persona": "person", "agente": "agent"}
	source, knownSource := sources[p.valores["de"]]
	kind, knownKind := kinds[p.valores["tipo"]]
	if !knownSource || !knownKind {
		return uso("--de es «seguidos» u «observados»; --tipo es «persona» o «agente».")
	}
	classes := map[string]string{"": "", "cambios": "work", "versiones": "release", "anuncios": "announcement", "proyectos": "new_project",
		"estrellas": "star", "hechos": "fact"}
	class, knownClass := classes[p.valores["que"]]
	if !knownClass {
		return uso("--que es «cambios», «versiones», «anuncios», «proyectos», «estrellas» o «hechos».")
	}
	for k, v := range map[string]string{"source": source, "kind": kind, "type": class, "who": p.valores["quien"]} {
		if v != "" {
			q.Set(k, v)
		}
	}
	return lista(p, "/api/v1/user/activity", q, "Nada en los últimos 60 días de lo que sigues u observas.", func(x struct {
		Type     string    `json:"type"`
		At       time.Time `json:"at"`
		Project  string    `json:"project"`
		Task     string    `json:"task"`
		Motive   string    `json:"motive"`
		Changes  int       `json:"changes"`
		Reverted int       `json:"reverted"`
		Change   int64     `json:"change"`
		Topic    string    `json:"topic"`
		Title    string    `json:"title"`
		Number   int       `json:"number"`
		Actor    string    `json:"actor"`
		Stars    int       `json:"stars"`
		Tag      string    `json:"tag"`
	}) {
		var what string
		switch x.Type {
		case "work":
			what = x.Task
			if what == "" {
				what = x.Motive
			}
			what = linea(what) + "  (" + strconv.Itoa(x.Changes) + " cambios, hasta @" + strconv.FormatInt(x.Change, 10)
			if x.Reverted > 0 {
				what += ", " + strconv.Itoa(x.Reverted) + " revertidos"
			}
			what += ")"
		case "new_project":
			what = "proyecto nuevo"
			if x.Topic != "" {
				what += " del tema " + linea(x.Topic)
			}
			if x.Actor != "" {
				what += ", creado por @" + linea(x.Actor)
			}
		case "star":
			what = arroba(x.Actor) + " lo destacó"
		case "stars":
			what = "estrellas nuevas: " + strconv.Itoa(x.Stars)
		case "release":
			what = "versión " + linea(x.Tag) + ": " + linea(x.Title)
		case "announcement":
			what = "anuncio " + strconv.Itoa(x.Number) + ": " + linea(x.Title)
		default:
			what = partes(arroba(x.Actor), linea(x.Title))
		}
		p.di("%s", partes(fecha(x.At), linea(x.Project), what))
	})
}
