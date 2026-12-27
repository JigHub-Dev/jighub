package terminal

// jh cola-de-land: la cola de land (internal/api/cola_de_land.go). Lo que escribió otra persona sale en una sola línea.

import (
	"net/url"
	"strconv"
	"strings"
)

func ordenesColaDeLand() []orden {
	return []orden{
		{ruta: "cola-de-land", args: "<org/proyecto>", opts: "[--limite N]", n: 1, valores: []string{"limite"}, hacer: (*peticion).colaDeLand,
			ayuda: "Quién espera su turno para entrar al tronco, el lote que se une ahora y cómo les fue a los últimos (por qué no entró cada uno)."},
	}
}

type miembroDeLote struct {
	Agent   string `json:"agent"`
	Folder  string `json:"folder"`
	Task    string `json:"task"`
	Outcome string `json:"outcome"`
	Why     string `json:"why"`
	Tx      uint64 `json:"tx"`
}

type colaDeLandVista struct {
	Running *struct {
		ID      int64           `json:"id"`
		Phase   string          `json:"phase"`
		Seconds int64           `json:"elapsed_seconds"`
		Stuck   bool            `json:"stuck"`
		Members []miembroDeLote `json:"members"`
	} `json:"running"`
	Waiting []struct {
		Position int    `json:"position"`
		Agent    string `json:"agent"`
		Task     string `json:"task"`
		Files    int    `json:"files"`
		Seconds  int64  `json:"waiting_seconds"`
		Stuck    bool   `json:"stuck"`
	} `json:"waiting"`
	Recent []struct {
		ID      int64           `json:"id"`
		Txs     []uint64        `json:"txs"`
		Outcome string          `json:"outcome"`
		Members []miembroDeLote `json:"members"`
	} `json:"recent"`
}

func (p *peticion) colaDeLand() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{}
	if l := p.valores["limite"]; l != "" {
		q.Set("limit", l)
	}
	return leer(p, base+"/land-queue", q, func(x colaDeLandVista) {
		atascado := func(si bool) string {
			if si {
				return "atascado"
			}
			return ""
		}
		if r := x.Running; r != nil {
			p.di("%s", partes(p.tr("Uniendo el lote ")+strconv.FormatInt(r.ID, 10), p.enClaro(r.Phase), strconv.FormatInt(r.Seconds, 10)+" s", atascado(r.Stuck)))
			for _, m := range r.Members {
				p.di("  %s", partes(arroba(m.Agent), linea(m.Task)))
			}
		} else {
			p.di("No se está uniendo ningún lote.")
		}
		if len(x.Waiting) == 0 {
			p.di("Nadie espera su turno.")
		} else {
			p.di("\nEsperan (%d):", len(x.Waiting))
			for _, w := range x.Waiting {
				p.di("  %d. %s", w.Position, partes(arroba(w.Agent), linea(w.Task), strconv.Itoa(w.Files)+" arch.", strconv.FormatInt(w.Seconds, 10)+" s", atascado(w.Stuck)))
			}
		}
		if len(x.Recent) == 0 {
			return
		}
		p.di("\nÚltimos lotes:")
		for _, b := range x.Recent {
			var entraron []string
			for _, tx := range b.Txs {
				entraron = append(entraron, "@"+n10(tx))
			}
			p.di("  %s", partes("lote "+strconv.FormatInt(b.ID, 10), p.enClaro(b.Outcome), strings.Join(entraron, " ")))
			for _, m := range b.Members {
				if m.Outcome != "entered" {
					p.di("    %s", partes(arroba(m.Agent), linea(m.Task), p.enClaro(m.Outcome), linea(m.Why)))
				}
			}
		}
	})
}
