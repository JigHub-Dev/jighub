package terminal

// Copiar los ajustes de un proyecto a otros: POST /api/v1/orgs/{org}/settings-copy (docs/diseno/copiar-ajustes.md). Sin
// --aplicar solo es un ensayo. Los permisos son los del servidor; las reglas no se copian por aquí.

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

func ordenesCopiarAjustes() []orden {
	return []orden{{ruta: "ajustes copiar", args: "<org> <origen> <destino,destino>", opts: "--que etiquetas,secciones,referencias,propiedades,participacion,categorias,hitos,revision,automatizaciones [--encender destino:seccion,…] [--aplicar]",
		n: 3, valores: []string{"que", "encender"}, marcas: []string{"aplicar"}, hacer: (*peticion).ajustesCopiar,
		ayuda: "Copia ajustes de un proyecto a otros de la organización. Sin --aplicar solo dice qué cambiaría. Un agente necesita el permiso de ajustes (project.settings) en el origen y en todos los destinos, él y quien responde por él; las secciones piden además marcar\nproject.sections, y encender una con contenido guardado la pide una persona. participacion (topes de abiertos y apartar tareas) la copia solo una persona. categorias e hitos (los abiertos, sin fechas pasadas) añaden lo que falta; revision solo endurece; automatizaciones deja fuera las que asignan personas. Una sección apagada se enciende solo si va en --encender (el ensayo lo escribe). Las reglas no se copian: se ponen en la web, por una persona."}}
}

var ajustesCopiables = map[string]string{"etiquetas": "labels", "secciones": "sections", "referencias": "autolinks", "propiedades": "properties", "participacion": "participation",
	"categorias": "categories", "hitos": "milestones", "revision": "reviews", "automatizaciones": "automations"}

// cuentaPorParte dice en una línea cuánto se copia, se deja y falla de cada ajuste, con los nombres de --que.
func cuentaPorParte(partes []parteCopiadaJSON, aplicado bool) string {
	hecho := "por copiar"
	if aplicado {
		hecho = "copiados"
	}
	var todo []string
	for _, x := range partes {
		nombre := x.Setting
		for es, clave := range ajustesCopiables {
			if clave == x.Setting {
				nombre = es
			}
		}
		todo = append(todo, fmt.Sprintf("%s: %s %d, dejados %d, fallidos %d", nombre, hecho, x.Copied, x.Skipped, x.Failed))
	}
	return strings.Join(todo, "; ")
}

type parteCopiadaJSON struct {
	Setting string `json:"setting"`
	Copied  int    `json:"copied"`
	Skipped int    `json:"skipped"`
	Failed  int    `json:"failed"`
}

type ajustesCopiadosJSON struct {
	Applied bool     `json:"applied"`
	Notes   []string `json:"notes"`
	Results []struct {
		Project  string             `json:"project"`
		Changes  []string           `json:"changes"`
		Skipped  []string           `json:"skipped"`
		Failed   []string           `json:"failed"`
		Warning  string             `json:"warning"`
		TurnedOn []string           `json:"sections_turned_on"`
		Error    string             `json:"error"`
		Parts    []parteCopiadaJSON `json:"parts"`
	} `json:"results"`
}

func (p *peticion) ajustesCopiar() error {
	if !reOrg.MatchString(p.args[0]) || !reOrg.MatchString(p.args[1]) {
		return uso("Se escriben por separado la organización, el proyecto de origen y los de destino, por su nombre corto.")
	}
	destinos := separados(p.args[2])
	if len(destinos) == 0 {
		return uso("Falta al menos un proyecto de destino.")
	}
	var que []string
	for _, x := range separados(p.valores["que"]) {
		clave, ok := ajustesCopiables[x]
		if !ok {
			return uso("--que admite etiquetas, secciones, referencias, propiedades, participacion, categorias, hitos, revision y automatizaciones.")
		}
		que = append(que, clave)
	}
	if len(que) == 0 {
		return uso("Falta --que: etiquetas, secciones, referencias, propiedades, participacion, categorias, hitos, revision o automatizaciones.")
	}
	aplicar := p.marcas["aplicar"]
	cuerpo := map[string]any{"source": p.args[1], "projects": destinos, "settings": que, "dry_run": !aplicar}
	if v, ok := p.valores["encender"]; ok {
		encender := map[string][]string{}
		for _, x := range separados(v) {
			proyecto, seccion, hay := strings.Cut(x, ":")
			if !hay || proyecto == "" || seccion == "" {
				return uso("--encender se escribe destino:seccion, por ejemplo web:wiki.")
			}
			encender[proyecto] = append(encender[proyecto], seccion)
		}
		cuerpo["sections_to_turn_on"] = encender
	}
	return enBloque(p, http.MethodPost, "/api/v1/orgs/"+url.PathEscape(p.args[0])+"/settings-copy", nil, cuerpo, p.pintaAjustesCopiados)
}

func (p *peticion) pintaAjustesCopiados(x ajustesCopiadosJSON) {
	if x.Applied {
		p.di("Aplicado.")
	} else {
		p.di("Ensayo: no se ha cambiado nada.")
	}
	for _, n := range x.Notes {
		p.di("%s", linea(n))
	}
	cambios := false
	var encender []string
	for _, r := range x.Results {
		p.di("%s", linea(r.Project))
		if r.Error != "" {
			p.di("  no se toca: %s", linea(r.Error))
			continue
		}
		if r.Warning != "" {
			p.di("  aviso: %s", linea(r.Warning))
		}
		for _, c := range r.Changes {
			p.di("  cambia: %s", linea(c))
		}
		for _, c := range r.Skipped {
			p.di("  se deja: %s", linea(c))
		}
		for _, c := range r.Failed {
			p.di("  falló: %s", linea(c))
		}
		if len(r.Changes) == 0 && len(r.Skipped) == 0 && len(r.Failed) == 0 {
			p.di("  sin cambios")
		}
		if len(r.Parts) > 0 {
			p.di("  por parte: %s", linea(cuentaPorParte(r.Parts, x.Applied)))
		}
		cambios = cambios || len(r.Changes) > 0
		for _, s := range r.TurnedOn {
			encender = append(encender, linea(r.Project)+":"+linea(s))
		}
	}
	p.di("Las reglas de proyecto y de organización no se copian por aquí: solo en la web, por una persona.")
	if x.Applied || !cambios {
		return
	}
	extra := ""
	if len(encender) > 0 {
		extra = " --encender " + strings.Join(encender, ",")
	}
	p.di("Para aplicarlo: jh ajustes copiar %s %s %s --que %s%s --aplicar", p.args[0], p.args[1], strings.Join(separados(p.args[2]), ","),
		strings.Join(separados(p.valores["que"]), ","), extra)
}
