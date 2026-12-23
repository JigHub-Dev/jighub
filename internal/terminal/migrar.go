package terminal

// Migrar desde otro sitio (internal/api/migraciones.go). No hay opción para el token del origen: es una credencial de otro
// sitio y se usa en la web.

import (
	"net/http"
	"strings"

	"jighub/internal/terminalid"
)

func ordenesMigrar() []orden {
	return []orden{
		{ruta: "migracion cancelar", args: "<org/proyecto> <id|ultima>", n: 2, hacer: (*peticion).migracionCancelar,
			ayuda: "Para una migración en marcha; lo ya traído se queda."},
		{ruta: "migracion reanudar", args: "<org/proyecto> <id|ultima>", n: 2, hacer: (*peticion).migracionReanudar,
			ayuda: "Sigue una migración que falló, donde se quedó. Si llevaba token, se reanuda desde la web."},
		{ruta: "migracion ver", args: "<org/proyecto> <id|ultima>", n: 2, hacer: (*peticion).migracionVer,
			ayuda: "Cómo va una migración; «ultima» es la más reciente del proyecto."},
		{ruta: "migrar", args: "<org/proyecto> <github|gitlab|gitea|bitbucket> <repo>", opts: "[--instancia URL] [--piezas A,B] [--solo-abiertos]", n: 3,
			valores: []string{"instancia", "piezas"}, marcas: []string{"solo-abiertos"}, hacer: (*peticion).migrar,
			ayuda: "Trae a un proyecto que ya existe las etiquetas, hitos, issues, versiones, pull requests y wiki de un repositorio público (el código se sube con «jh subir»).\n--piezas: labels,milestones,issues,releases,pulls,wiki (wiki solo de GitLab, Gitea y Forgejo; sin ella, todas las del origen). --instancia: un GitLab, Gitea o Forgejo propio.\nCorre en segundo plano: míralo con «migracion ver». No admite token: un repositorio privado se migra en la web. La pide una persona que ajuste el proyecto\n(un agente trae los issues con «issue importar»).\nNo viajan: la wiki de GitHub y Bitbucket (clónala y «pagina importar»), los pull requests abiertos ni las etiquetas de git sin versión («marcador crear»)."},
	}
}

type migracionJSON struct {
	ID     string `json:"id"`
	Origin string `json:"origin"`
	Source string `json:"source"`
	State  string `json:"state"`
	Detail string `json:"detail"`
	Error  string `json:"error"`
	URL    string `json:"url"`
	Pieces []struct {
		Piece    string `json:"piece"`
		State    string `json:"state"`
		Created  int    `json:"created"`
		Existing int    `json:"existing"`
		Unlinked int    `json:"unlinked"`
		Failed   int    `json:"failed"`
		Detail   string `json:"detail"`
		Error    string `json:"error"`
		Notes    int    `json:"notes"`
	} `json:"pieces"`
	Notes []struct {
		Piece   string `json:"piece"`
		Ref     string `json:"ref"`
		Message string `json:"message"`
	} `json:"notes"`
	StillAtOrigin *struct {
		Total   int  `json:"total"`
		Partial bool `json:"partial"`
		Links   []struct {
			Where  string `json:"where"`
			URL    string `json:"url"`
			Reason string `json:"reason"`
		} `json:"links"`
	} `json:"still_at_origin"`
}

func (p *peticion) pintarMigracion(v migracionJSON) {
	p.di("%s  %s  %s", linea(v.ID), linea(v.Source), enClaraF(v.State))
	for _, x := range v.Pieces {
		p.di("  %-10s %-8s %d nuevos, %d ya estaban, %d sin enlazar, %d con error", linea(x.Piece), enClaraF(x.State), x.Created, x.Existing, x.Unlinked, x.Failed)
		for _, m := range []string{x.Detail, x.Error} {
			if m != "" {
				p.di("    %s", linea(m))
			}
		}
	}
	for _, m := range []string{v.Detail, v.Error} {
		if m != "" {
			p.di("%s", linea(m))
		}
	}
	for _, n := range v.Notes {
		p.di("  fuera: %s %s: %s", linea(n.Piece), linea(n.Ref), linea(n.Message))
	}
	// La respuesta trae solo los primeros avisos: cada pieza cuenta todos los suyos.
	avisos := 0
	for _, x := range v.Pieces {
		avisos += x.Notes
	}
	if more := avisos - len(v.Notes); more > 0 {
		p.di("  … y %d avisos más: están todos en la página de abajo.", more)
	}
	if v.State == "done" && (v.Origin == "github" || v.Origin == "bitbucket") {
		p.di("La wiki no viaja (ahí solo existe como git): clónala (la dirección del repositorio con «.wiki.git») y tráela con «%s pagina importar %s <carpeta>».",
			terminalid.Nombre, p.args[0])
	}
	if s := v.StillAtOrigin; s != nil {
		if s.Total == 0 {
			p.di("Ningún texto importado apunta ya al origen (el código y sus archivos no se miran).")
		} else {
			p.di("Siguen apuntando al origen: %d. Dejan de abrir si borras el repositorio viejo.", s.Total)
		}
		for _, l := range s.Links {
			p.di("  %s  %s: %s", linea(l.Where), linea(l.URL), linea(l.Reason))
		}
		if more := s.Total - len(s.Links); more > 0 {
			p.di("  … y %d más.", more)
		}
		if s.Partial {
			p.di("  Hay más textos de los que se miran: puede haber otros.")
		}
		// El informe no lo sabe todo: lo que falta por mirar antes de borrar se dice aquí.
		p.di("Antes de borrar el repositorio viejo: los pull requests abiertos no se traen, y el código se mira aparte con «%s buscar %q --proyecto %s». La lista entera está en la ayuda, «De GitHub a jighub».", terminalid.Nombre, linea(v.Source), p.args[0])
	}
	if v.State == "queued" || v.State == "running" || v.State == "waiting" {
		p.di("Sigue en marcha: «%s migracion ver %s ultima».", terminalid.Nombre, p.args[0])
	}
	if v.State == "failed" {
		p.di("Si es por el token o por un repositorio privado: abre la dirección de abajo, pega un token ahí y pulsa Reanudar («%s» no lleva tokens).", terminalid.Nombre)
	}
	p.di("%s", linea(v.URL))
}

func (p *peticion) migrar() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	// Nada que parezca llevar una credencial sale de esta máquina.
	if donde := p.args[2] + p.valores["instancia"]; strings.Contains(donde, "@") || strings.Contains(donde, "token=") {
		return uso("La dirección del origen va sin usuario ni token. Si pegaste un token en la orden, revócalo: queda en el historial de tu consola.\nUn repositorio privado lo migra una persona en la web, en /migrar/{github|gitlab|gitea|bitbucket} de tu jighub.")
	}
	in := map[string]any{"origin": p.args[1], "repo": p.args[2], "server": p.valores["instancia"], "open_only": p.marcas["solo-abiertos"]}
	if v := comas(p.valores["piezas"]); len(v) > 0 {
		in["pieces"] = v
	}
	return hecho(p, http.MethodPost, ruta+"/migrations", nil, in, p.pintarMigracion)
}

// migracionRuta es la de la migración que nombran los dos argumentos.
func (p *peticion) migracionRuta() (string, error) {
	ruta, err := p.proyecto(0)
	if err != nil {
		return "", err
	}
	id := p.args[1]
	if id == "ultima" {
		id = "latest"
	} else if id, err = p.idArg(1); err != nil {
		return "", err
	}
	return ruta + "/migrations/" + id, nil
}

func (p *peticion) migracionVer() error {
	ruta, err := p.migracionRuta()
	if err != nil {
		return err
	}
	return leer(p, ruta, nil, p.pintarMigracion)
}

func (p *peticion) migracionCancelar() error {
	ruta, err := p.migracionRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta, nil, nil, p.pintarMigracion)
}

func (p *peticion) migracionReanudar() error {
	ruta, err := p.migracionRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta+"/resume", nil, nil, p.pintarMigracion)
}
