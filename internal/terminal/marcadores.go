package terminal

// Los marcadores (nombres de un @N, como las etiquetas de git): lo mismo que la pantalla Troncos de la web. Lo decide todo
// /api/v1, también quién toca un nombre protegido.

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type marcador struct {
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	Tx         uint64 `json:"tx"`
	Reason     string `json:"reason"`
	CreatedBy  string `json:"created_by"`
	Protected  bool   `json:"protected"`
	RevertedBy uint64 `json:"reverted_by"`
	Warning    string `json:"warning"`
}

type historiaMarcador struct {
	Name   string `json:"name"`
	Tx     uint64 `json:"tx"`
	Events []struct {
		Op     string    `json:"op"`
		Tx     uint64    `json:"tx"`
		From   uint64    `json:"from"`
		By     string    `json:"by"`
		Reason string    `json:"reason"`
		At     time.Time `json:"at"`
	} `json:"events"`
	Truncated bool `json:"truncated"`
}

var tipoMarcador = map[string]string{"fixed": "fijo", "moving": "móvil", "auto": "del servidor", "server": "del servidor"}

func (p *peticion) marcadorLinea(m marcador) {
	tipo := p.tr(tipoMarcador[m.Kind])
	if tipo == "" {
		tipo = linea(m.Kind)
	}
	protegido, revertido := "", ""
	if m.Protected {
		protegido = "protegido"
	}
	if m.RevertedBy > 0 {
		revertido = p.tr("revertido con @") + n10(m.RevertedBy)
	}
	p.di("%s", partes("@"+linea(m.Name), tipo, "@"+n10(m.Tx), protegido, revertido, linea(m.CreatedBy), linea(m.Reason), linea(m.Warning)))
}

// marcadoresRuta es /markers del proyecto, y la consulta con --tronco.
func (p *peticion) marcadoresRuta() (string, url.Values, error) {
	base, err := p.proyecto(0)
	if err != nil {
		return "", nil, err
	}
	q := url.Values{}
	if t := p.valores["tronco"]; t != "" {
		q.Set("trunk", t)
	}
	return base + "/markers", q, nil
}

// marcadorNombre es el nombre del argumento 1, con o sin la arroba.
func (p *peticion) marcadorNombre() (string, error) {
	n := strings.TrimPrefix(p.args[1], "@")
	if n == "" || n == "." || n == ".." {
		return "", uso("Ese nombre de marcador no vale.")
	}
	return n, nil
}

// marcadorDestino lee --cambio y --motivo, que crear y mover piden siempre.
func (p *peticion) marcadorDestino() (uint64, string, error) {
	cambio, ok := p.valores["cambio"]
	if !ok {
		return 0, "", uso("Di a qué cambio apunta: --cambio @N.")
	}
	tx, err := numero(strings.TrimPrefix(cambio, "@"), "--cambio")
	if err != nil {
		return 0, "", err
	}
	motivo := strings.TrimSpace(p.valores["motivo"])
	if motivo == "" {
		return 0, "", uso("Di por qué con --motivo: queda en la historia.")
	}
	return tx, motivo, nil
}

func (p *peticion) marcadores() error {
	ruta, q, err := p.marcadoresRuta()
	if err != nil {
		return err
	}
	pag, err := p.pagina()
	if err != nil {
		return err
	}
	for k, v := range pag {
		q[k] = v
	}
	return lista(p, ruta, q, "No hay marcadores.", p.marcadorLinea)
}

func (p *peticion) marcadorCrear() error {
	ruta, q, err := p.marcadoresRuta()
	if err != nil {
		return err
	}
	nombre, err := p.marcadorNombre()
	if err != nil {
		return err
	}
	tx, motivo, err := p.marcadorDestino()
	if err != nil {
		return err
	}
	tipo := "fixed"
	if p.marcas["movil"] {
		tipo = "moving"
	}
	return hecho(p, http.MethodPost, ruta, q, map[string]any{"name": nombre, "kind": tipo, "tx": tx, "reason": motivo}, func(m marcador) {
		p.di("Creado @%s (%s) en @%s.", linea(m.Name), p.tr(tipoMarcador[m.Kind]), strconv.FormatUint(m.Tx, 10))
	})
}

func (p *peticion) marcadorMover() error {
	ruta, q, err := p.marcadoresRuta()
	if err != nil {
		return err
	}
	nombre, err := p.marcadorNombre()
	if err != nil {
		return err
	}
	tx, motivo, err := p.marcadorDestino()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta+"/"+url.PathEscape(nombre)+"/move", q, map[string]any{"tx": tx, "reason": motivo}, func(m marcador) {
		p.di("@%s apunta ahora a @%d.", linea(m.Name), m.Tx)
	})
}

func (p *peticion) marcadorBorrar() error {
	ruta, q, err := p.marcadoresRuta()
	if err != nil {
		return err
	}
	nombre, err := p.marcadorNombre()
	if err != nil {
		return err
	}
	motivo := strings.TrimSpace(p.valores["motivo"])
	if motivo == "" {
		return uso("Di por qué con --motivo: queda en la historia.")
	}
	q.Set("reason", motivo)
	return hecho(p, http.MethodDelete, ruta+"/"+url.PathEscape(nombre), q, nil, func(struct{}) {
		p.di("Borrado @%s. El nombre no se vuelve a usar.", linea(nombre))
	})
}

// marcadorHistoria es `marcador historia`: cada vez que se movió, desde dónde, quién y por qué.
func (p *peticion) marcadorHistoria() error {
	ruta, q, err := p.marcadoresRuta()
	if err != nil {
		return err
	}
	nombre, err := p.marcadorNombre()
	if err != nil {
		return err
	}
	return leer(p, ruta+"/"+url.PathEscape(nombre)+"/history", q, func(h historiaMarcador) {
		p.di("@%s está en @%s.", linea(h.Name), n10(h.Tx))
		if len(h.Events) == 0 {
			p.di("No guarda historia.")
		}
		for _, e := range h.Events {
			que := p.tr("creado en @") + n10(e.Tx)
			switch e.Op {
			case "move":
				que = p.tr("movido de @") + n10(e.From) + " a @" + n10(e.Tx)
			case "delete":
				que = "borrado"
			}
			p.di("%s", partes(fecha(e.At), que, linea(e.By), linea(e.Reason)))
		}
		if h.Truncated {
			p.di("Hay movimientos más viejos que no salen.")
		}
	})
}
