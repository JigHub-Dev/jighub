package terminal

// Las insignias que se publican a mano (internal/analysis/insignias.go).

import "net/http"

type insigniaPublicada struct {
	Badge     string `json:"badge"`
	Published bool   `json:"published"`
	Markdown  string `json:"markdown"`
}

type publicacionInsignias struct {
	Public       bool                `json:"public"`
	Badges       []insigniaPublicada `json:"badges"`
	KeyCreatedAt string              `json:"key_created_at"`
}

func (p *peticion) pintarPublicacion(x publicacionInsignias) {
	for _, b := range x.Badges {
		estado := p.tr("sin publicar")
		if b.Published {
			estado = "publicada"
		}
		p.di("%s", partes(linea(b.Badge), estado))
		if b.Published {
			p.di("  %s", linea(b.Markdown))
		}
	}
	if x.Public {
		return
	}
	p.di("El proyecto no es público: una publicada pide sesión con permiso o la clave de insignias.")
	if x.KeyCreatedAt != "" {
		p.di("Hay una clave, creada el %s.", linea(x.KeyCreatedAt))
	}
}

func (p *peticion) insigniaEstado() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return leer(p, base+"/badges/publication", nil, p.pintarPublicacion)
}

func (p *peticion) insigniaPublicar() error { return p.insigniaPoner(true) }

func (p *peticion) insigniaRetirar() error { return p.insigniaPoner(false) }

func (p *peticion) insigniaPoner(on bool) error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	cuerpo := map[string]any{"badge": p.args[1], "published": on}
	return hecho(p, http.MethodPut, base+"/badges/publication", nil, cuerpo, p.pintarPublicacion)
}

func (p *peticion) insigniaClave() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	if p.marcas["anular"] {
		return hecho(p, http.MethodDelete, base+"/badges/key", nil, nil, func(struct{}) { p.di("Clave anulada.") })
	}
	return hecho(p, http.MethodPost, base+"/badges/key", nil, nil, func(x struct {
		Key    string              `json:"key"`
		Badges []insigniaPublicada `json:"badges"`
	}) {
		p.di("Clave de insignias (no se vuelve a enseñar): %s", linea(x.Key))
		for _, b := range x.Badges {
			if b.Published {
				p.di("  %s", linea(b.Markdown))
			}
		}
	})
}
