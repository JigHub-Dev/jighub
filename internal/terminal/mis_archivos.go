package terminal

// `jh propuesta mios` y `jh cambio mios`: los archivos de los que respondes según CODEOWNERS.

func ordenesMisArchivos() []orden {
	return []orden{
		{ruta: "cambio mios", args: "<org/proyecto> <@N>", n: 2, hacer: (*peticion).cambioMios,
			ayuda: "Los archivos del cambio de los que respondes según CODEOWNERS."},
		{ruta: "propuesta mios", args: "<org/proyecto> <número>", n: 2, hacer: (*peticion).propuestaMios,
			ayuda: "Los archivos de la propuesta de los que respondes según CODEOWNERS."},
	}
}

type misArchivosAPI struct {
	Codeowners bool     `json:"has_codeowners"`
	Unread     string   `json:"unread_reason"`
	Files      []string `json:"files"`
	Total      int      `json:"total"`
}

func (p *peticion) cambioMios() error {
	ruta, err := p.cambioRuta()
	if err != nil {
		return err
	}
	return leer(p, ruta+"/my-files", nil, p.misArchivos)
}

func (p *peticion) propuestaMios() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	return leer(p, ruta+"/my-files", nil, p.misArchivos)
}

func (p *peticion) misArchivos(x misArchivosAPI) {
	switch {
	case !x.Codeowners:
		p.di("El proyecto no tiene CODEOWNERS.")
	case x.Unread != "":
		p.di("CODEOWNERS no se pudo leer entero: %s.", linea(x.Unread))
	case len(x.Files) == 0:
		p.di("Ninguno de sus %d archivos es tuyo.", x.Total)
	default:
		p.di("Tuyos %d de %d archivos:", len(x.Files), x.Total)
		for _, f := range x.Files {
			p.di("%s", linea(f))
		}
	}
}
