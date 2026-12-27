package terminal

// ---- perfil propio y sus listas ----

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

type perfilPropio struct {
	Handle      string `json:"handle"`
	DisplayName string `json:"display_name"`
	Bio         string `json:"bio"`
	Company     string `json:"company"`
	Location    string `json:"location"`
	Links       []struct {
		Label string `json:"label"`
		URL   string `json:"url"`
	} `json:"links"`
	Status struct {
		Message      string `json:"message"`
		Availability string `json:"availability"`
		ExpiresAt    string `json:"expires_at"`
	} `json:"status"`
	Pins   []string `json:"pins"`
	Readme string   `json:"readme"`
	URL    string   `json:"url"`
}

type listaPropia struct {
	Slug        string   `json:"slug"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Private     bool     `json:"private"`
	Projects    []string `json:"projects"`
	URL         string   `json:"url"`
}

// camposPerfil: opción de `jh` y campo de la API.
var camposPerfil = map[string]string{"nombre": "display_name", "bio": "bio", "empresa": "company", "lugar": "location"}

func ordenesPerfil() []orden {
	const nota = " Pide el permiso de cambiar el perfil."
	return []orden{
		{ruta: "perfil ver", hacer: (*peticion).perfilVer, ayuda: "Los campos públicos de tu perfil."},
		{ruta: "perfil editar", opts: "[--nombre T] [--bio T] [--empresa T] [--lugar T] [--fijados org/a,org/b] [--enlaces \"Blog=https://…;Web=https://…\"] [--estado T] [--disponibilidad disponible|ocupada|fuera] [--vence nunca|hora|hoy|semana|AAAA-MM-DD] [--readme T | --readme-de A] [--oculto si|no]",
			valores: []string{"nombre", "bio", "empresa", "lugar", "fijados", "enlaces", "estado", "disponibilidad", "vence", "readme", "readme-de", "oculto"}, hacer: (*peticion).perfilEditar,
			ayuda: "Cambia tu perfil público; lo que no das se queda. --fijados y --enlaces reemplazan, y vacíos los quitan." + nota},
		{ruta: "listas", hacer: (*peticion).listas, ayuda: "Las listas de proyectos de tu perfil."},
		{ruta: "lista ver", args: "<dirección>", n: 1, hacer: (*peticion).listaVer, ayuda: "Una lista de tu perfil."},
		{ruta: "lista crear", opts: "--nombre T [--descripcion T] [--privada] " + optLista,
			valores: append([]string{"nombre", "descripcion"}, enLista...), marcas: []string{"privada"}, hacer: (*peticion).listaCrear,
			ayuda: "Crea una lista en tu perfil. --poner admite proyectos que ya destacaste." + nota},
		{ruta: "lista editar", args: "<dirección>", opts: "[--nombre T] [--descripcion T] [--privada] [--publica] [--subir org/proyecto] [--bajar org/proyecto] " + optLista, n: 1,
			valores: append([]string{"nombre", "descripcion", "subir", "bajar"}, enLista...), marcas: []string{"privada", "publica"}, hacer: (*peticion).listaEditar,
			ayuda: "Cambia una lista de tu perfil. --subir y --bajar mueven un proyecto un puesto." + nota},
		{ruta: "lista borrar", args: "<dirección>", n: 1, hacer: (*peticion).listaBorrar, ayuda: "Borra la lista, no tus destacados." + nota},
	}
}

func (p *peticion) pintaPerfil(v perfilPropio) {
	p.di("%s (@%s)", linea(v.DisplayName), linea(v.Handle))
	for _, f := range [][2]string{{"Bio", v.Bio}, {"Empresa", v.Company}, {"Lugar", v.Location}, {"Estado", v.Status.Message}, {"Disponibilidad", v.Status.Availability}, {p.tr("El estado vence"), v.Status.ExpiresAt}} {
		if f[1] != "" {
			p.di("%s: %s", f[0], linea(f[1]))
		}
	}
	for _, l := range v.Links {
		p.di("Enlace %s: %s", linea(l.Label), linea(l.URL))
	}
	for _, x := range v.Pins {
		p.di("Fijado: %s", linea(x))
	}
	p.cuerpo(v.Readme)
	p.di("%s", linea(v.URL))
}

func (p *peticion) perfilVer() error {
	return hecho(p, http.MethodGet, "/api/v1/user/profile", nil, nil, p.pintaPerfil)
}

// estadoDePerfil es el estado entero que se manda: el servidor lo reemplaza de una vez, así que lo que no se da se lee
// del perfil. «hasta-<segundos Unix>» conserva el vencimiento que ya tenía.
func (p *peticion) estadoDePerfil() (map[string]string, error) {
	mensaje, hayMensaje := p.valores["estado"]
	disp, hayDisp := p.valores["disponibilidad"]
	vence, hayVence := p.valores["vence"]
	if !hayMensaje || !hayDisp || !hayVence {
		datos, err := p.api(http.MethodGet, "/api/v1/user/profile", nil, nil)
		if err != nil {
			return nil, err
		}
		var hoy perfilPropio
		if json.Unmarshal(datos, &hoy) != nil {
			return nil, fallo(salidaServidor, ilegibleRespuesta)
		}
		if !hayMensaje {
			mensaje = hoy.Status.Message
		}
		if !hayDisp {
			disp = hoy.Status.Availability
		}
		if t, err := time.Parse(time.RFC3339, hoy.Status.ExpiresAt); err == nil && !hayVence {
			vence = "hasta-" + strconv.FormatInt(t.Unix(), 10)
		}
	}
	return map[string]string{"message": mensaje, "availability": disp, "expires": vence}, nil
}

func (p *peticion) perfilEditar() error {
	in := map[string]any{}
	for opcion, campo := range camposPerfil {
		if v, ok := p.valores[opcion]; ok {
			in[campo] = v
		}
	}
	if v, ok := p.valores["fijados"]; ok {
		in["pins"] = append([]string{}, porComas(v)...)
	}
	if v, ok := p.valores["enlaces"]; ok {
		links := []map[string]string{}
		for _, par := range strings.Split(v, ";") {
			if strings.TrimSpace(par) == "" {
				continue
			}
			label, dir, hay := strings.Cut(par, "=")
			if !hay {
				return uso("Cada enlace es Etiqueta=https://…, separados por punto y coma.")
			}
			links = append(links, map[string]string{"label": strings.TrimSpace(label), "url": strings.TrimSpace(dir)})
		}
		in["links"] = links
	}
	if v, ok := p.valores["oculto"]; ok {
		if v != "si" && v != "no" {
			return uso("--oculto es si o no.")
		}
		in["hidden"] = v == "si"
	}
	_, hayEstado := p.valores["estado"]
	_, hayDisp := p.valores["disponibilidad"]
	switch {
	case hayEstado || hayDisp:
		status, err := p.estadoDePerfil()
		if err != nil {
			return err
		}
		in["status"] = status
	case p.valores["vence"] != "":
		return uso("--vence va con --estado o --disponibilidad.")
	}
	_, directo := p.valores["readme"]
	if _, deArchivo := p.valores["readme-de"]; directo || deArchivo {
		v, err := p.texto("readme", false)
		if err != nil {
			return err
		}
		in["readme"] = v
	}
	if len(in) == 0 {
		return uso("Di qué cambias del perfil.")
	}
	return hecho(p, http.MethodPatch, "/api/v1/user/profile", nil, in, p.pintaPerfil)
}

func (p *peticion) pintaLista(l listaPropia) {
	privada := ""
	if l.Private {
		privada = " (privada)"
	}
	p.di("%s: %s%s", linea(l.Slug), linea(l.Name), privada)
	if l.Description != "" {
		p.di("%s", linea(l.Description))
	}
	for _, x := range l.Projects {
		p.di("  %s", linea(x))
	}
	p.di("%s", linea(l.URL))
}

func (p *peticion) listaRuta() (string, error) {
	slug := p.args[0]
	if slices.Contains([]string{"", ".", ".."}, slug) {
		return "", uso("Esa dirección no vale.")
	}
	return "/api/v1/user/lists/" + url.PathEscape(slug), nil
}

func (p *peticion) listaVer() error {
	ruta, err := p.listaRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodGet, ruta, nil, nil, p.pintaLista)
}

func (p *peticion) listas() error {
	return hecho(p, http.MethodGet, "/api/v1/user/lists", nil, nil, func(l struct {
		Data []listaPropia `json:"data"`
	}) {
		for _, x := range l.Data {
			p.di("%s  %s (%d proyectos)", linea(x.Slug), linea(x.Name), len(x.Projects))
		}
	})
}

// camposLista son los que se dieron, con los nombres de la API.
func (p *peticion) camposLista() map[string]any {
	in := map[string]any{}
	for opcion, campo := range map[string]string{"nombre": "name", "descripcion": "description"} {
		if v, ok := p.valores[opcion]; ok {
			in[campo] = v
		}
	}
	for opcion, campo := range map[string]string{"poner": "add_projects", "quitar": "remove_projects"} {
		if v, ok := p.valores[opcion]; ok {
			in[campo] = porComas(v)
		}
	}
	return in
}

func (p *peticion) listaCrear() error {
	if strings.TrimSpace(p.valores["nombre"]) == "" {
		return uso("Falta --nombre.")
	}
	in := p.camposLista()
	in["private"] = p.marcas["privada"]
	return hecho(p, http.MethodPost, "/api/v1/user/lists", nil, in, func(l listaPropia) {
		p.pintaLista(l)
		p.paraDeshacer("lista borrar", l.Slug)
	})
}

func (p *peticion) listaEditar() error {
	ruta, err := p.listaRuta()
	if err != nil {
		return err
	}
	in := p.camposLista()
	for opcion, campo := range map[string]string{"subir": "move_up", "bajar": "move_down"} {
		if v, ok := p.valores[opcion]; ok {
			in[campo] = v
		}
	}
	switch {
	case p.marcas["privada"] && p.marcas["publica"]:
		return uso("Usa --privada o --publica, no las dos.")
	case p.marcas["privada"], p.marcas["publica"]:
		in["private"] = p.marcas["privada"]
	}
	if len(in) == 0 {
		return uso("Di qué cambias de la lista.")
	}
	return hecho(p, http.MethodPatch, ruta, nil, in, p.pintaLista)
}

func (p *peticion) listaBorrar() error {
	ruta, err := p.listaRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta, nil, nil, func(struct{}) { p.di("Lista borrada.") })
}
