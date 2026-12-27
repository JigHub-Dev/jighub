package terminal

// «cambio donde»: en qué versión publicada salió un @N, qué troncos de versión lo tienen y en qué entornos está.

type salidaDeCambio struct {
	Tag string `json:"tag"`
	Tx  uint64 `json:"tx"`
}

func (p *peticion) cambioDonde() error {
	ruta, err := p.cambioRuta()
	if err != nil {
		return err
	}
	return leer(p, ruta+"/releases", nil, func(x struct {
		Tx       uint64          `json:"tx"`
		Reverted bool            `json:"reverted"`
		First    *salidaDeCambio `json:"first"`
		Stable   *salidaDeCambio `json:"stable"`
		Trunks   []struct {
			Trunk    string `json:"trunk"`
			Has      bool   `json:"has"`
			As       uint64 `json:"as"`
			BornFrom uint64 `json:"born_from"`
			CameFrom bool   `json:"came_from"`
		} `json:"trunks"`
		Environments []struct {
			Environment string `json:"environment"`
			Reverted    bool   `json:"reverted"`
			StillOn     bool   `json:"still_on"`
		} `json:"environments"`
		Incomplete bool `json:"incomplete"`
	}) {
		if x.Reverted {
			p.di("@%d está revertido hoy.", x.Tx)
		}
		switch {
		case x.First == nil:
			p.di("Ninguna versión publicada lo incluye todavía.")
		case x.Stable == nil:
			p.di("Desde %s (preliminar).", linea(x.First.Tag))
		case x.Stable.Tag == x.First.Tag:
			p.di("Desde %s.", linea(x.First.Tag))
		default:
			p.di("Desde %s (preliminar); estable desde %s.", linea(x.First.Tag), linea(x.Stable.Tag))
		}
		for _, t := range x.Trunks {
			como := p.tr("no lo tiene")
			switch {
			case t.As > 0:
				como = p.tr("lo tiene como @") + n10(t.As)
			case t.CameFrom:
				como = p.tr("de ahí llegó a principal")
			case t.BornFrom > 0:
				como = p.tr("lo trae desde que nació")
			}
			p.di("Tronco %s: %s.", linea(t.Trunk), como)
		}
		for _, e := range x.Environments {
			como := "puesto"
			switch {
			case e.Reverted:
				como = p.tr("ya con la reversión")
			case e.StillOn:
				como = p.tr("revertido en el tronco, pero allí sigue puesto")
			}
			p.di("Entorno %s: %s.", linea(e.Environment), como)
		}
		if x.Incomplete {
			p.di("No se pudo leer todo: vuelve a mirar en un momento.")
		}
	})
}
