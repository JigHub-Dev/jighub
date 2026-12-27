package terminal

// ---- fuera: la cola de lo que abren cuentas sin rol en el proyecto, para revisarla y cerrarla de una vez ----

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

func ordenesFuera() []orden {
	return []orden{
		{ruta: "fuera ver", args: "<org/proyecto>", n: 1, hacer: (*peticion).fueraVer,
			ayuda: "Issues, discusiones y propuestas abiertos por cuentas sin rol en el proyecto. Pide poder entrar cambios."},
		{ruta: "fuera cerrar", args: "<org/proyecto>", opts: "[--issues 1,2] [--discusiones 3] [--propuestas 4] [--motivo no-se-hara|resuelto]", n: 1,
			valores: []string{"issues", "discusiones", "propuestas", "motivo"}, hacer: (*peticion).fueraCerrar,
			ayuda: "Cierra de una vez cosas de la cola de «fuera ver», con motivo. Cada una sigue su regla: la discusión de otra persona solo la cierra quien modera.\nOcultar, bloquear o limitar a alguien es moderar, y eso lo hace una persona."},
	}
}

type deFuera struct {
	Number    int       `json:"number"`
	Title     string    `json:"title"`
	Author    string    `json:"author"`
	Agent     bool      `json:"agent"`
	CreatedAt time.Time `json:"created_at"`
}

func (p *peticion) fueraVer() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return leer(p, base+"/outside", nil, func(c struct {
		Issues      []deFuera `json:"issues"`
		Discussions []deFuera `json:"discussions"`
		Proposals   []deFuera `json:"proposals"`
		More        bool      `json:"more"`
	}) {
		if len(c.Issues)+len(c.Discussions)+len(c.Proposals) == 0 {
			p.di("No hay nada abierto por cuentas sin rol en el proyecto.")
			return
		}
		for _, g := range []struct {
			nombre string
			lista  []deFuera
		}{{"Issues", c.Issues}, {"Discusiones", c.Discussions}, {"Propuestas", c.Proposals}} {
			if len(g.lista) == 0 {
				continue
			}
			p.di("%s:", g.nombre)
			for _, x := range g.lista {
				agente := ""
				if x.Agent {
					agente = " (agente)"
				}
				p.di("  #%d %s · @%s%s · %s", x.Number, linea(x.Title), linea(x.Author), agente, x.CreatedAt.UTC().Format("2006-01-02"))
			}
		}
		if c.More {
			p.di("Hay más cosas abiertas de las que se miran: aparecen al cerrar estas.")
		}
	})
}

// numerosDe lee «1,#2,3».
func numerosDe(texto, que string) ([]uint64, error) {
	out := []uint64{}
	for _, parte := range strings.Split(texto, ",") {
		if parte = strings.TrimPrefix(strings.TrimSpace(parte), "#"); parte == "" {
			continue
		}
		n, err := numero(parte, que)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, nil
}

func (p *peticion) fueraCerrar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	cuerpo := map[string]any{}
	total := 0
	for _, par := range [][2]string{{"issues", "issues"}, {"discusiones", "discussions"}, {"propuestas", "proposals"}} {
		lista, err := numerosDe(p.valores[par[0]], p.tr("Cada número de --")+par[0])
		if err != nil {
			return err
		}
		if len(lista) > 0 {
			cuerpo[par[1]] = lista
			total += len(lista)
		}
	}
	if total == 0 {
		return uso("Di qué cerrar con --issues, --discusiones o --propuestas.")
	}
	switch p.valores["motivo"] {
	case "", "no-se-hara":
		cuerpo["reason"] = "not_planned"
	case "resuelto":
		cuerpo["reason"] = "resolved"
	default:
		return uso("--motivo es no-se-hara o resuelto.")
	}
	return enBloque(p, http.MethodPost, base+"/outside/close", nil, cuerpo, func(r struct {
		Closed struct {
			Issues      []int `json:"issues"`
			Discussions []int `json:"discussions"`
			Proposals   []int `json:"proposals"`
		} `json:"closed"`
		Failed []struct {
			Kind    string `json:"kind"`
			Number  int    `json:"number"`
			Message string `json:"message"`
		} `json:"failed"`
	}) {
		lista := func(ns []int) string {
			if len(ns) == 0 {
				return "ninguno"
			}
			partes := make([]string, len(ns))
			for i, n := range ns {
				partes[i] = "#" + strconv.Itoa(n)
			}
			return strings.Join(partes, ", ")
		}
		p.di("Cerrado. Issues: %s. Discusiones: %s. Propuestas: %s.", lista(r.Closed.Issues), lista(r.Closed.Discussions), lista(r.Closed.Proposals))
		que := map[string]string{"issue": "el issue", "discussion": p.tr("la discusión"), "proposal": "la propuesta"}
		for _, f := range r.Failed {
			p.di("Sin cerrar, %s #%d: %s", que[f.Kind], f.Number, linea(f.Message))
		}
	})
}
