package terminal

// `jh eventos`: lo que pasó desde el último cursor, lo tuyo (GET /user/events) o lo de un proyecto (GET …/events). El cursor
// lo guarda quien llama: la orden dice con cuál seguir. Con --seguir no sale: pide con «wait», que aguarda en el servidor, e
// imprime según llega.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	esperaEventos = 30 * time.Second // lo más que aguarda el servidor en una petición
	// pausaEventos es lo que se deja pasar cuando contesta sin aguardar (demasiadas esperas, se está reiniciando).
	pausaEventos = 10 * time.Second
)

// evento junta un aviso y un evento de proyecto: comparten casi todo y cada uno trae sus campos.
type evento struct {
	ID        any        `json:"id"`
	Type      string     `json:"type"`
	Kind      string     `json:"kind"`
	State     string     `json:"state"`
	Actor     string     `json:"actor"`
	Tx        *int64     `json:"tx"`
	Title     string     `json:"title"`
	URL       string     `json:"url"`
	Project   string     `json:"project"`
	Count     int        `json:"count"`
	UpdatedAt *time.Time `json:"updated_at"`
	CreatedAt *time.Time `json:"created_at"`
	Data      struct {
		URL    string `json:"url"`
		Number int64  `json:"number"`
	} `json:"data"`
	HiddenText bool `json:"hidden_text"`
}

func ordenesEventos() []orden {
	return []orden{
		{ruta: "eventos", opts: "[--proyecto org/proyecto] [--ruta R,R] [--desde-ahora] [--seguir] [--max T] " + optPagina, marcas: []string{"desde-ahora", "seguir"},
			valores: append([]string{"proyecto", "max", "ruta"}, paginadas...), hacer: (*peticion).eventos,
			ayuda: "Lo que pasó desde tu último cursor, de lo más viejo a lo más nuevo: tus avisos y menciones o, con --proyecto, todo lo del\nproyecto. Termina diciendo el --cursor con el que seguir. Con --desde-ahora solo da el cursor de este momento. Lo tuyo tarda\nunos 10 segundos en salir. Con --seguir no sale: imprime cada cosa según llega, hasta Ctrl-C o hasta que pase --max (90s, 30m,\n2h; 24h como mucho). Con --proyecto y --ruta src/,go.mod, de los cambios y las propuestas solo lo que toca esas rutas."},
	}
}

func (p *peticion) eventos() error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	if p.marcas["desde-ahora"] {
		if q.Get("cursor") != "" {
			return uso("--desde-ahora es para empezar: no va con --cursor.")
		}
		q.Set("start", "now")
	}
	ruta, proyecto := "/api/v1/user/events", p.valores["proyecto"]
	if proyecto != "" {
		if !reProyecto.MatchString(proyecto) {
			return uso("--proyecto se escribe organización/proyecto.")
		}
		org, nombre, _ := strings.Cut(proyecto, "/")
		ruta = "/api/v1/projects/" + url.PathEscape(org) + "/" + url.PathEscape(nombre) + "/events"
	}
	de := ""
	if proyecto != "" {
		de = " --proyecto " + linea(proyecto)
	}
	if v := p.valores["ruta"]; v != "" {
		if proyecto == "" {
			return uso("--ruta va con --proyecto.")
		}
		for _, r := range strings.Split(v, ",") {
			q.Add("path", strings.TrimSpace(r))
		}
		de += " --ruta " + linea(v)
	}
	if p.marcas["seguir"] {
		return p.seguirEventos(ruta, de, q)
	}
	if _, hay := p.valores["max"]; hay {
		return uso("--max va con --seguir.")
	}
	return leer(p, ruta, q, func(pg pagina[evento]) {
		for _, e := range pg.Data {
			p.pintaSuceso(e)
		}
		if len(pg.Data) == 0 {
			p.di("Nada nuevo.")
		}
		if pg.NextCursor != nil && *pg.NextCursor != "" {
			p.di("Para seguir: eventos%s --cursor %s", de, linea(*pg.NextCursor))
		}
	})
}

func (p *peticion) pintaSuceso(e evento) {
	id, _ := e.ID.(string)
	if n, ok := e.ID.(float64); ok {
		id = strconv.FormatInt(int64(n), 10)
	}
	cuando, tipo, url := e.CreatedAt, e.Type, e.Data.URL
	if e.Type == "" {
		cuando, tipo, url = e.UpdatedAt, e.Kind, e.URL
	}
	hora, cambio, numero, veces := "", "", "", ""
	if cuando != nil {
		hora = fecha(*cuando)
	}
	if e.Tx != nil {
		cambio = "@" + strconv.FormatInt(*e.Tx, 10)
	}
	if e.Data.Number > 0 {
		numero = "#" + strconv.FormatInt(e.Data.Number, 10)
	}
	if e.Count > 1 {
		veces = "x" + strconv.Itoa(e.Count)
	}
	p.di("[%s] %s", linea(id), partes(hora, linea(tipo), p.enClaro(e.State), linea(e.Project), arroba(e.Actor), numero, cambio, linea(e.Title), veces))
	if url != "" {
		p.di("  %s", linea(url))
	}
	p.abrelo(url)
	p.escondido(e.HiddenText)
}

// seguirEventos pide una y otra vez desde el último cursor hasta Ctrl-C o --max, y entonces dice en stderr con cuál seguir.
// Con --json escribe cada página que traiga algo.
func (p *peticion) seguirEventos(ruta, de string, q url.Values) error {
	var hasta time.Time
	if v, hay := p.valores["max"]; hay {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 || d > maxEspera {
			return uso("--max es un tiempo como 90s, 30m o 2h, de 24h como mucho.")
		}
		hasta = p.e.Ahora().Add(d)
	}
	fallos := 0
	for p.ctx.Err() == nil {
		espera := esperaEventos
		if !hasta.IsZero() {
			queda := hasta.Sub(p.e.Ahora())
			if queda <= 0 {
				break
			}
			espera = min(espera, queda)
		}
		segundos := int((espera + time.Second - 1) / time.Second)
		q.Set("wait", strconv.Itoa(segundos))
		antes := p.e.Ahora()
		datos, err := p.api(http.MethodGet, ruta, q, nil)
		var pausa time.Duration
		if err != nil {
			if p.ctx.Err() != nil {
				break
			}
			var f *falla
			if fallos++; !errors.As(err, &f) || f.salida != salidaServidor || fallos >= fallosSeguidos {
				return err
			}
			pausa = max(pasoEspera, time.Duration(f.espera)*time.Second)
		} else {
			fallos = 0
			var pg pagina[evento]
			if json.Unmarshal(datos, &pg) != nil || pg.NextCursor == nil || *pg.NextCursor == "" {
				return noSeEntiende()
			}
			switch {
			case len(pg.Data) == 0:
				if p.e.Ahora().Sub(antes) < time.Duration(segundos)*time.Second/2 {
					pausa = pausaEventos
				}
			case p.json():
				if err := escribeJSON(p.e.Salida, p.ocultos, datos); err != nil {
					return fallo(salidaServidor, err.Error())
				}
			default:
				for _, e := range pg.Data {
					p.pintaSuceso(e)
				}
			}
			q.Set("cursor", *pg.NextCursor)
			q.Del("start")
		}
		if pausa > 0 {
			if !hasta.IsZero() {
				pausa = max(0, min(pausa, hasta.Sub(p.e.Ahora())))
			}
			if p.e.Dormir(p.ctx, pausa) != nil {
				break
			}
		}
	}
	if c := q.Get("cursor"); c != "" {
		fmt.Fprintf(p.err, p.tr("Para seguir: eventos%s --seguir --cursor %s\n"), de, linea(c))
	}
	return nil
}
