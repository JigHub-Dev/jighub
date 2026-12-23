package terminal

// «jh org config comparar»: en qué se diferencian dos organizaciones de la misma dueña (internal/api/copiar_org.go). Copiar
// lo hace una persona en la web.

import "net/url"

func ordenesConfigOrg() []orden {
	return []orden{
		{ruta: "org config comparar", args: "<organización> <origen>", n: 2, hacer: (*peticion).orgConfigComparar,
			ayuda: "En qué se diferencia <organización> de <origen>: privilegios de miembros, seguridad, roles propios y equipos. Hay que ser\ndueño de las dos; el permiso org.security.read se marca. No cambia nada: copiar se hace en la web."},
	}
}

func (p *peticion) orgConfigComparar() error {
	ruta, err := p.rutaOrg("/config-compare")
	if err != nil {
		return err
	}
	return leer(p, ruta, url.Values{"from": {p.args[1]}}, func(r struct {
		From    string `json:"from"`
		To      string `json:"to"`
		Changes []struct {
			Label string `json:"label"`
			From  string `json:"from"`
			To    string `json:"to"`
			Why   string `json:"not_copied_because"`
			Note  string `json:"note"`
		} `json:"changes"`
		OnlyInTarget  []string `json:"only_in_target"`
		ExistingTeams []string `json:"teams_in_both"`
	}) {
		if len(r.Changes) == 0 {
			p.di("Nada de %s falta ni es distinto en %s.", linea(r.From), linea(r.To))
		}
		for _, x := range r.Changes {
			p.di("%s", partes(linea(x.Label), "en "+linea(r.From)+": "+linea(x.From), "en "+linea(r.To)+": "+linea(x.To)))
			if x.Why != "" {
				p.di("  No se copia: %s", linea(x.Why))
			}
			if x.Note != "" {
				p.di("  %s", linea(x.Note))
			}
		}
		for _, x := range r.OnlyInTarget {
			p.di("Solo en %s: %s", linea(r.To), linea(x))
		}
		for _, x := range r.ExistingTeams {
			p.di("Equipo en las dos, no se toca: %s", linea(x))
		}
	})
}
