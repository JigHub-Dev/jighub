package terminal

// Las insignias para el README y los feeds de un proyecto.

func ordenesDifusion() []orden {
	return []orden{
		{ruta: "proyecto insignias", args: "<org/proyecto>", n: 1, hacer: (*peticion).proyectoInsignias,
			ayuda: "Las insignias para el README de un proyecto público (verde, última versión, tareas para empezar), con el markdown para\npegar, y las direcciones de sus feeds Atom."},
		{ruta: "proyecto insignia clave", args: "<org/proyecto>", opts: "[--anular]", n: 1, marcas: []string{"anular"}, hacer: (*peticion).insigniaClave,
			ayuda: "Crea la clave con la que se ven las insignias publicadas de un proyecto que no es público (sale una vez; la anterior deja\nde valer), o la anula con --anular. Crearla es de una persona."},
		{ruta: "proyecto insignia estado", args: "<org/proyecto>", n: 1, hacer: (*peticion).insigniaEstado,
			ayuda: "Qué insignias de cobertura, propuestas y verde están publicadas, con el markdown de cada una."},
		{ruta: "proyecto insignia publicar", args: "<org/proyecto> <cobertura|propuestas|verde>", n: 2, hacer: (*peticion).insigniaPublicar,
			ayuda: "Publica una insignia: enseña fuera algo que hoy solo ve quien tiene permiso. Solo una persona que mantenga el proyecto."},
		{ruta: "proyecto insignia retirar", args: "<org/proyecto> <cobertura|propuestas|verde>", n: 2, hacer: (*peticion).insigniaRetirar,
			ayuda: "Retira una insignia publicada: deja de servirse."},
	}
}

func (p *peticion) proyectoInsignias() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return leer(p, ruta+"/badges", nil, func(x struct {
		Public bool `json:"public"`
		Badges []struct {
			Title    string `json:"title"`
			Markdown string `json:"markdown"`
		} `json:"badges"`
		Feeds []struct {
			Title string `json:"title"`
			URL   string `json:"url"`
		} `json:"feeds"`
	}) {
		if !x.Public {
			p.di("El proyecto no es público: no tiene insignias ni feeds sin cuenta.")
			return
		}
		p.di("Insignias (pega el markdown en el README):")
		for _, b := range x.Badges {
			p.di("  %s", linea(b.Title))
			p.di("  %s", linea(b.Markdown))
		}
		p.di("Feeds Atom:")
		for _, f := range x.Feeds {
			p.di("  %s: %s", linea(f.Title), linea(f.URL))
		}
	})
}
