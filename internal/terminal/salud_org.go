package terminal

// «jh organizacion comunidad»: qué les falta en comunidad a los proyectos de una organización (GET …/community-health).

import "strings"

func (p *peticion) organizacionComunidad() error {
	ruta, err := p.rutaOrg("")
	if err != nil {
		return err
	}
	return leer(p, ruta+"/community-health", nil, func(x struct {
		Projects []struct {
			Project string `json:"project"`
			Met     int    `json:"met"`
			Total   int    `json:"total"`
			Missing []struct {
				Label string `json:"label"`
			} `json:"missing"`
		} `json:"projects"`
		Missing []struct {
			Label    string `json:"label"`
			Projects int    `json:"projects"`
			Shared   bool   `json:"shared"`
		} `json:"missing"`
		More bool `json:"more"`
	}) {
		if len(x.Projects) == 0 {
			p.di("No hay proyectos sin archivar en los que tengas permiso de ajustes.")
			return
		}
		if len(x.Missing) > 0 {
			p.di("Lo que falta, por cuántos proyectos:")
			for _, m := range x.Missing {
				donde := ""
				if m.Shared {
					donde = p.tr(" (añadirlo al proyecto «perfil» lo arregla en todos)")
				}
				p.di("  %s: %d%s", linea(m.Label), m.Projects, donde)
			}
		}
		p.di("Por proyecto:")
		for _, pr := range x.Projects {
			var falta []string
			for _, m := range pr.Missing {
				falta = append(falta, m.Label)
			}
			resto := ""
			if len(falta) > 0 {
				resto = "; falta: " + linea(strings.Join(falta, ", "))
			}
			p.di("  %s: %d de %d%s", linea(pr.Project), pr.Met, pr.Total, resto)
		}
		if x.More {
			p.di("Hay más proyectos de los que se miran de una vez.")
		}
	})
}
