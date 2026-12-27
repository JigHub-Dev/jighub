package terminal

// `jh en-rojo`: cuáles de tus proyectos, o de una organización, están en rojo. Lo mismo que `red_projects` de /mcp.

import (
	"strconv"
	"time"
)

var ordenEnRojo = orden{ruta: "en-rojo", opts: "[--org O] " + optPagina, valores: append([]string{"org"}, paginadas...), hacer: (*peticion).enRojo,
	ayuda: "Cuáles de tus proyectos están en rojo según la última corrida del verificador, el que lleva más tiempo primero. Con --org, los que\npuedes ver de esa organización. El detalle de uno, con «incidentes»."}

func (p *peticion) enRojo() error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	if v := p.valores["org"]; v != "" {
		q.Set("org", v)
	}
	return lista(p, "/api/v1/user/red-projects", q, "Ninguno en rojo, según las corridas del verificador que jighub ha visto.", func(x struct {
		Project  string    `json:"project"`
		RedSince time.Time `json:"red_since"`
		Tip      int64     `json:"tip"`
		GreenTip int64     `json:"green_tip"`
	}) {
		verde := p.tr("nunca estuvo en verde")
		if x.GreenTip > 0 {
			verde = p.tr("último verde @") + strconv.FormatInt(x.GreenTip, 10)
		}
		p.di("%s", partes(linea(x.Project), p.tr("en rojo desde ")+fecha(x.RedSince), "probado hasta @"+strconv.FormatInt(x.Tip, 10), verde))
	})
}
