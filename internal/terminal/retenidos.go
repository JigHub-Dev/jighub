package terminal

// Leer lo que cambiaría un cambio retenido (GET …/approvals/{id}/diff). Solo leer: a quien es parte, decidirlo se lo niega el
// servidor.

import (
	"io"
	"net/http"
	"net/url"
	"strings"
)

func (p *peticion) aprobacionVer() error {
	ruta, err := p.aprobacionRuta()
	if err != nil {
		return err
	}
	q := url.Values{}
	if v := p.valores["tronco"]; v != "" {
		q.Set("trunk", v)
	}
	if v := p.valores["ruta"]; v != "" {
		q.Set("path", v)
	}
	return leer(p, ruta+"/diff", q, func(x struct {
		ID        string   `json:"id"`
		State     string   `json:"state"`
		Agent     string   `json:"agent"`
		Task      string   `json:"task"`
		Motive    string   `json:"motive"`
		Zones     []string `json:"zones"`
		Why       []string `json:"why"`
		BaseTx    uint64   `json:"base_tx"`
		Supported bool     `json:"supported"`
		Added     int      `json:"added"`
		Removed   int      `json:"removed"`
		Hidden    int      `json:"hidden_files"`
		Files     []struct {
			Path    string `json:"path"`
			OldPath string `json:"old_path"`
			Op      string `json:"op"`
			Added   int    `json:"added"`
			Removed int    `json:"removed"`
			Note    string `json:"note"`
			Diff    string `json:"diff"`
		} `json:"files"`
	}) {
		p.di("%s", partes(linea(x.ID), p.enClaro(x.State), arroba(x.Agent), "sobre @"+n10(x.BaseTx), p.motivoCorto(x.Motive)))
		if x.Task != "" {
			p.di("Tarea: %s", linea(x.Task))
		}
		if por := append(append([]string{}, x.Zones...), x.Why...); len(por) > 0 {
			p.di("Retenido por: %s", linea(strings.Join(por, ", ")))
		}
		if !x.Supported {
			p.di("Este servidor de jig no da el contenido de lo retenido.")
			return
		}
		p.di("+%d −%d", x.Added, x.Removed)
		if x.Hidden > 0 {
			p.di("Hay %d archivos más que no se enseñan.", x.Hidden)
		}
		for _, f := range x.Files {
			ruta := linea(f.Path)
			if f.OldPath != "" {
				ruta = linea(f.OldPath) + " → " + ruta
			}
			p.di("\n%s", partes(linea(f.Op), ruta, linea(f.Note)))
			if f.Diff != "" {
				io.WriteString(p.out, strings.TrimRight(f.Diff, "\n")+"\n")
			}
		}
	})
}

// Retirar un cambio retenido propio: POST …/approvals/{id}/withdraw. Quién puede lo decide el servidor (un agente, solo lo que él mismo
// dejó retenido).
func ordenesRetirar() []orden {
	return []orden{
		{ruta: "retirar", args: "<org/proyecto> <id>", opts: "[--tronco T]", n: 2, valores: []string{"tronco"}, hacer: (*peticion).retirar,
			ayuda: "Retira un cambio retenido (A3) que dejaste tú, para que no entre. Es para agentes: una persona lo retira en la web."},
	}
}

func (p *peticion) retirar() error {
	ruta, err := p.aprobacionRuta()
	if err != nil {
		return err
	}
	var q url.Values
	if tronco := p.valores["tronco"]; tronco != "" {
		q = url.Values{"trunk": {tronco}}
	}
	return hecho(p, http.MethodPost, ruta+"/withdraw", q, nil, func(struct{}) { p.di("Retirado.") })
}
