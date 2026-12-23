package terminal

// Ajustes de avisos: qué te llega por correo y qué agentes tienes silenciados.

import (
	"net/http"
	"slices"
	"strings"
)

const rutaAjustesAvisos = "/api/v1/user/notification-settings"

func ordenesAjustesAvisos() []orden {
	return []orden{
		{ruta: "avisos ajustes", hacer: (*peticion).avisosAjustes,
			ayuda: "Qué avisos te llegan por correo y qué agentes tienes silenciados. No enseña tu dirección."},
		{ruta: "avisos ajustar", opts: "[--enseguida si|no] [--resumen nunca|hora|dia] [--activar a,b] [--apagar a,b] [--silenciar AGENTE] [--oir AGENTE] [--trabajo-nuevo si|no] [--afectados si|no]",
			valores: []string{"enseguida", "resumen", "activar", "apagar", "silenciar", "oir", "trabajo-nuevo", "afectados"}, hacer: (*peticion).avisosAjustar,
			ayuda: "Cambia tus ajustes de avisos. Los tipos de --activar y --apagar son los de «avisos ajustes». --trabajo-nuevo avisa de lo que entra en las colas de tus agentes; --afectados, de propuestas de otros proyectos que cambian algo que usa uno tuyo. Lo que no digas se queda. Solo una persona: marca «ajustes de avisos» al aprobar la terminal (jh entrar)."},
	}
}

type ajustesAvisos struct {
	Immediate   bool            `json:"immediate"`
	Digest      string          `json:"digest"`
	Emails      map[string]bool `json:"emails"`
	MutedAgents []string        `json:"muted_agents"`
	QueueNew    bool            `json:"queue_new"`
	Affects     bool            `json:"affects_outside"`
}

func (p *peticion) pintaAjustesAvisos(a ajustesAvisos) {
	enseguida := "no"
	if a.Immediate {
		enseguida = "si"
	}
	p.di("Correo de actividad enseguida: %s", enseguida)
	p.di("Resumen: %s", linea(a.Digest))
	nuevo := "no"
	if a.QueueNew {
		nuevo = "si"
	}
	p.di("Trabajo nuevo en la cola de agentes: %s", nuevo)
	afectados := "no"
	if a.Affects {
		afectados = "si"
	}
	p.di("Propuestas de otros que afectan a lo tuyo: %s", afectados)
	on, off := []string{}, []string{}
	for k, v := range a.Emails {
		if v {
			on = append(on, linea(k))
		} else {
			off = append(off, linea(k))
		}
	}
	slices.Sort(on)
	slices.Sort(off)
	p.di("Por correo: %s", strings.Join(on, ", "))
	if len(off) > 0 {
		p.di("Apagados: %s", strings.Join(off, ", "))
	}
	for _, x := range a.MutedAgents {
		p.di("Agente silenciado: %s", linea(x))
	}
}

func (p *peticion) avisosAjustes() error {
	return leer(p, rutaAjustesAvisos, nil, p.pintaAjustesAvisos)
}

func (p *peticion) avisosAjustar() error {
	in := map[string]any{}
	if v, ok := p.valores["enseguida"]; ok {
		if v != "si" && v != "no" {
			return uso("--enseguida es si o no.")
		}
		in["immediate"] = v == "si"
	}
	if v, ok := p.valores["resumen"]; ok {
		in["digest"] = v
	}
	if v, ok := p.valores["trabajo-nuevo"]; ok {
		if v != "si" && v != "no" {
			return uso("--trabajo-nuevo es si o no.")
		}
		in["queue_new"] = v == "si"
	}
	if v, ok := p.valores["afectados"]; ok {
		if v != "si" && v != "no" {
			return uso("--afectados es si o no.")
		}
		in["affects_outside"] = v == "si"
	}
	emails := map[string]bool{}
	for _, k := range porComas(p.valores["activar"]) {
		emails[k] = true
	}
	for _, k := range porComas(p.valores["apagar"]) {
		emails[k] = false
	}
	if len(emails) > 0 {
		in["emails"] = emails
	}
	if v := p.valores["silenciar"]; v != "" {
		in["mute_agents"] = porComas(v)
	}
	if v := p.valores["oir"]; v != "" {
		in["unmute_agents"] = porComas(v)
	}
	if len(in) == 0 {
		return uso("Di qué cambias de los avisos.")
	}
	return hecho(p, http.MethodPatch, rutaAjustesAvisos, nil, in, p.pintaAjustesAvisos)
}
