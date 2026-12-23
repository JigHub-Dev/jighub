package mcpsrv

// La salud de comunidad de los proyectos de una organización (GET /api/v1/orgs/{org}/community-health).

import "context"

type orgHealthInput struct {
	Org string `json:"org" jsonschema:"organización (nombre corto)"`
	textInput
}

func (s *session) orgCommunityHealth(ctx context.Context, in orgHealthInput) (string, error) {
	base, err := orgPath(in.Org)
	if err != nil {
		return "", err
	}
	var d struct {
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
	}
	if err := s.get(ctx, base+"/community-health", &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Projects) == 0 {
		t.line("No hay proyectos sin archivar en los que tengas permiso de ajustes.")
		return t.finish(), nil
	}
	if len(d.Missing) > 0 {
		t.line("Lo que falta, por cuántos proyectos:")
		t.open()
		for _, m := range d.Missing {
			where := ""
			if m.Shared {
				where = " (añadirlo al proyecto «perfil» lo arregla en todos)"
			}
			t.line("- %s: %d%s", t.inline(m.Label, 80), m.Projects, where)
		}
		t.close()
	}
	t.line("Por proyecto:")
	t.open()
	for _, p := range d.Projects {
		missing := ""
		for i, m := range p.Missing {
			if i > 0 {
				missing += ", "
			}
			missing += m.Label
		}
		if missing != "" {
			missing = "; falta: " + missing
		}
		t.line("- %s: %d de %d%s", t.inline(p.Project, 200), p.Met, p.Total, t.inline(missing, 600))
	}
	t.close()
	if d.More {
		t.line("Hay más proyectos de los que se miran de una vez.")
	}
	return t.finish(), nil
}
