package terminal

// Cambiar lo que una organización enseña de sí misma: PATCH /api/v1/orgs/{org}/profile.

import (
	"strings"
)

var ordenOrgEditar = orden{ruta: "organizacion editar", args: "<organización>",
	opts: "[--nombre N] [--descripcion D] [--sitio URL] [--lugar L] [--correo C] [--enlaces E=URL,E=URL|ninguno] [--presentacion T | --presentacion-de ARCHIVO] [--miembros T | --miembros-de ARCHIVO] [--fijados org/proyecto,…|ninguno] [--visto M]", n: 1,
	valores: []string{"nombre", "descripcion", "sitio", "lugar", "correo", "enlaces", "presentacion", "presentacion-de", "miembros", "miembros-de", "fijados", "visto"}, hacer: (*peticion).organizacionEditar,
	ayuda: "Cambia la página de una organización; solo lo que digas. El nombre es el visible: el de la dirección se cambia en la web.\n" +
		"--enlaces reemplaza la lista entera (hasta 5) y --fijados, la de proyectos públicos fijados (hasta 6). Pide marcar «página de organizaciones» al aprobar la terminal (jh entrar) o al crear\nel token, y que tú (o quien responde por el agente) seas dueño.\n" +
		"Con --visto (la marca que enseña «organizacion pagina») no pisa lo que otro cambió desde entonces; salta también si cambió\nalgo más de la página (gente, versiones, seguidores): léela otra vez y repite."}

func (p *peticion) organizacionEditar() error {
	ruta, err := p.rutaOrg("/profile")
	if err != nil {
		return err
	}
	cuerpo := map[string]any{}
	for opcion, campo := range map[string]string{"nombre": "name", "descripcion": "description", "sitio": "website", "lugar": "location", "correo": "contact_email"} {
		if v, hay := p.valores[opcion]; hay {
			cuerpo[campo] = v
		}
	}
	for opcion, campo := range map[string]string{"presentacion": "readme", "miembros": "member_readme"} {
		_, directo := p.valores[opcion]
		_, deArchivo := p.valores[opcion+"-de"]
		if directo || deArchivo {
			texto, err := p.texto(opcion, false)
			if err != nil {
				return err
			}
			cuerpo[campo] = texto
		}
	}
	if v, hay := p.valores["enlaces"]; hay {
		enlaces := []map[string]string{}
		if v != "ninguno" {
			for _, par := range strings.Split(v, ",") {
				etiqueta, url, ok := strings.Cut(par, "=")
				if !ok {
					return uso("Los enlaces van como Etiqueta=https://…, separados por comas; «ninguno» los quita.")
				}
				enlaces = append(enlaces, map[string]string{"label": strings.TrimSpace(etiqueta), "url": strings.TrimSpace(url)})
			}
		}
		cuerpo["links"] = enlaces
	}
	if v, hay := p.valores["fijados"]; hay {
		fijados := []string{}
		if v != "ninguno" {
			fijados = porComas(v)
		}
		cuerpo["pins"] = fijados
	}
	if len(cuerpo) == 0 {
		return uso("Di qué cambiar: --nombre, --descripcion, --sitio, --lugar, --correo, --enlaces, --presentacion, --miembros o --fijados.")
	}
	return cambiarSiVisto(p, ruta, cuerpo, "organizacion pagina", func(v struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Website     string `json:"website"`
	}) {
		p.di("Guardado: %s", partes(linea(v.Name), linea(v.Description), linea(v.Website)))
	})
}
