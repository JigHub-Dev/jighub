package terminal

import (
	"net/http"
	"strings"
)

// ---- la página de una organización ----

type paginaOrg struct {
	Slug          string   `json:"slug"`
	Name          string   `json:"name"`
	Description   string   `json:"description"`
	URL           string   `json:"url"`
	Website       string   `json:"website"`
	Location      string   `json:"location"`
	ContactEmail  string   `json:"contact_email"`
	Verified      string   `json:"verified_domain"`
	Readme        string   `json:"readme"`
	MemberReadme  string   `json:"member_readme"`
	ReadmeProject string   `json:"readme_project"`
	Followers     int      `json:"followers"`
	Projects      int      `json:"projects"`
	Languages     []string `json:"languages"`
	Links         []struct {
		Label string `json:"label"`
		URL   string `json:"url"`
	} `json:"links"`
	HelpWanted []struct {
		Project string `json:"project"`
		Tasks   int    `json:"tasks"`
	} `json:"help_wanted"`
	Pins     []string `json:"pins"`
	Releases []struct {
		Project string `json:"project"`
		Tag     string `json:"tag"`
		Title   string `json:"title"`
	} `json:"releases"`
	People []struct {
		Handle string `json:"handle"`
		Name   string `json:"display_name"`
		Kind   string `json:"kind"`
		Role   string `json:"role"`
	} `json:"people"`
}

func ordenesOrgPagina() []orden {
	return []orden{
		ordenOrgDiscusiones, // org_ajustes.go
		ordenOrgEditar,      // org_editar.go
		ordenOrgSalir,       // org_salir.go
		ordenProyectoDejar,  // proyecto_dejar.go
		ordenPedirAcceso,    // peticiones_acceso.go
		ordenPedirAccesoRetirar,
		ordenPeticionesDeAcceso,
		ordenPedirEntrar, // org_peticiones.go
		ordenPedirEntrarRetirar,
		ordenPeticionesDeEntrada,
		ordenOrgCrear,  // org_crear.go
		ordenOrgImagen, // org_imagen.go
		ordenOrgImagenQuitar,
		ordenOrgCargos, // org_cargos.go
		{ruta: "organizacion pagina", args: "<organización>", n: 1, hacer: (*peticion).organizacionPagina,
			ayuda: "Lo que enseña la página de una organización: qué hace, enlaces, presentación, fijados, gente y agentes. Se cambia con «organizacion editar» o en la web." +
				" La marca que da al final es la de su --visto."},
		{ruta: "organizacion mostrarme", args: "<organización>", n: 1, hacer: (*peticion).organizacionMostrarme,
			ayuda: "Sales tú en la página de una organización de la que eres miembro."},
		{ruta: "organizacion ocultarme", args: "<organización>", n: 1, hacer: (*peticion).organizacionOcultarme,
			ayuda: "Dejas de salir en la página de una organización de la que eres miembro; sigues siendo miembro."},
		{ruta: "organizacion en-mi-perfil", args: "<organización> <si|no>", n: 2, hacer: (*peticion).organizacionEnMiPerfil,
			ayuda: "Enseña o no en tu perfil una organización de la que eres miembro. Pide marcar «perfil»."},
		ordenOrgProyectosNuevos, // org_ajustes.go
		ordenOrgAviso,           // aviso_org.go
	}
}

func (p *peticion) organizacionPagina() error {
	ruta, err := p.rutaOrg("/profile")
	if err != nil {
		return err
	}
	return leerConMarca(p, ruta, p.pintaOrg)
}

func (p *peticion) organizacionMostrarme() error { return p.salirEnOrg(true) }

func (p *peticion) organizacionOcultarme() error { return p.salirEnOrg(false) }

func (p *peticion) organizacionEnMiPerfil() error {
	ruta, err := p.rutaOrg("/on-profile")
	if err != nil {
		return err
	}
	show := false
	switch strings.ToLower(p.args[1]) {
	case "si", "sí":
		show = true
	case "no":
	default:
		return uso("Di «si» o «no».")
	}
	return hecho(p, http.MethodPut, ruta, nil, map[string]any{"on_profile": show}, func(struct{}) {
		if show {
			p.di("%s sale ahora en tu perfil.", linea(p.args[0]))
			return
		}
		p.di("%s ya no sale en tu perfil.", linea(p.args[0]))
	})
}

func (p *peticion) salirEnOrg(sale bool) error {
	ruta, err := p.rutaOrg("/membership")
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPut, ruta, nil, map[string]any{"listed": sale}, func(v struct {
		Org    string `json:"org"`
		Listed bool   `json:"listed"`
	}) {
		if v.Listed {
			p.di("Sales en la página de %s.", linea(v.Org))
		} else {
			p.di("Ya no sales en la página de %s.", linea(v.Org))
		}
	})
}

func (p *peticion) pintaOrg(v paginaOrg) {
	p.di("%s (%s)", linea(v.Name), linea(v.Slug))
	if v.Description != "" {
		p.di("%s", linea(v.Description))
	}
	p.di("%d proyectos, %d seguidores", v.Projects, v.Followers)
	if len(v.Languages) > 0 {
		p.di("Lenguajes: %s", linea(strings.Join(v.Languages, ", ")))
	}
	if v.Website != "" {
		p.di("Sitio: %s", linea(v.Website))
	}
	if v.Verified != "" {
		p.di("Dominio verificado: %s", linea(v.Verified))
	}
	if v.Location != "" {
		p.di("Lugar: %s", linea(v.Location))
	}
	if v.ContactEmail != "" {
		p.di("Correo de contacto: %s", linea(v.ContactEmail))
	}
	for _, l := range v.Links {
		p.di("Enlace %s: %s", linea(l.Label), linea(l.URL))
	}
	for _, x := range v.Pins {
		p.di("Fijado: %s", linea(x))
	}
	for _, h := range v.HelpWanted {
		p.di("Busca ayuda: %s (tareas libres: %d)", linea(h.Project), h.Tasks)
	}
	for _, r := range v.Releases {
		p.di("Versión: %s %s  %s", linea(r.Project), linea(r.Tag), linea(r.Title))
	}
	for _, g := range v.People {
		p.di("@%s  %s  (%s %s)", linea(g.Handle), linea(g.Name), linea(g.Kind), p.enClaroRol(g.Role))
	}
	if v.ReadmeProject != "" {
		p.di("Presentación: README.md de %s", linea(v.ReadmeProject))
	}
	p.cuerpo(v.Readme)
	if v.MemberReadme != "" {
		p.di("Solo para miembros:")
		p.cuerpo(v.MemberReadme)
	}
	p.di("%s", linea(v.URL))
}
