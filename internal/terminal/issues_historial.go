package terminal

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

// issueHistorial es `jh issue historial`: qué se le hizo a un issue, quién y cuándo.
func (p *peticion) issueHistorial() error {
	ruta, err := p.issueRuta()
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return leer(p, ruta+"/history", q, func(d struct {
		Data []struct {
			Event string `json:"event"`
			Actor struct {
				Handle string `json:"handle"`
			} `json:"actor"`
			At   time.Time      `json:"at"`
			Data map[string]any `json:"data"`
		} `json:"data"`
		NextCursor *string `json:"next_cursor"`
	}) {
		if len(d.Data) == 0 {
			p.di("Sin historia todavía.")
		}
		for _, e := range d.Data {
			var datos []string
			for _, k := range slices.Sorted(maps.Keys(e.Data)) {
				datos = append(datos, k+"="+fmt.Sprint(e.Data[k]))
			}
			p.di("%s  %s  %s  %s", e.At.UTC().Format("2006-01-02 15:04"), arroba(e.Actor.Handle), linea(e.Event), linea(strings.Join(datos, ", ")))
		}
		if d.NextCursor != nil {
			p.di("Hay más: --cursor %s", linea(*d.NextCursor))
		}
	})
}
