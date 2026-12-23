package terminal

// jh organizacion privilegios: lo que pueden los miembros que no son dueños.

type privilegiosJSON struct {
	ProjectCreation     string `json:"project_creation"`
	TeamCreation        string `json:"team_creation"`
	MemberMaxVisibility string `json:"member_max_visibility"`
	MemberBaseRole      string `json:"member_base_role"`
	OutsideInvitations  string `json:"outside_invitations"`
}

func quienCrea(v string) string {
	if v == "owners" {
		return "solo los dueños"
	}
	return "mantenedores y dueños"
}

func (p *peticion) organizacionPrivilegios() error {
	ruta, err := p.rutaOrg("/member-privileges")
	if err != nil {
		return err
	}
	return leer(p, ruta, nil, func(x privilegiosJSON) {
		p.di("Crean proyectos: %s", quienCrea(x.ProjectCreation))
		p.di("Crean equipos: %s", quienCrea(x.TeamCreation))
		p.di("Visibilidad máxima que pone quien no es dueño: %s", linea(x.MemberMaxVisibility))
		p.di("Permiso base en proyectos internos y públicos: %s", enClaroRol(x.MemberBaseRole))
		fuera := "el dueño de cada proyecto"
		if x.OutsideInvitations == "owners" {
			fuera = "solo los dueños de la organización"
		}
		p.di("Dan acceso a gente de fuera: %s", fuera)
	})
}
