package terminal

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"jighub/internal/terminalid"
)

func ordenesEquipos() []orden {
	return []orden{
		{ruta: "equipo crear", args: "<organización> <equipo>", opts: "[--nombre N] [--descripcion D]", n: 2, valores: []string{"nombre", "descripcion"},
			hacer: (*peticion).equipoCrear, ayuda: "Crea un equipo, vacío. Con un agente pide el permiso de equipos, que marca una persona."},
		{ruta: "equipo editar", args: "<organización> <equipo>", opts: "[--nombre N] [--descripcion D]", n: 2, valores: []string{"nombre", "descripcion"},
			hacer: (*peticion).equipoEditar, ayuda: "Cambia el nombre visible o la descripción de un equipo. El nombre corto no cambia."},
		{ruta: "equipo borrar", args: "<organización> <equipo>", n: 2, hacer: (*peticion).equipoBorrar,
			ayuda: "Borra un equipo y los accesos que daba. No se deshace y lo hace una persona."},
		{ruta: "equipo padre", args: "<organización> <equipo> <padre|ninguno>", n: 3, hacer: (*peticion).equipoPadre,
			ayuda: "Cuelga un equipo de otro, o lo descuelga con «ninguno». Lo hace una persona."},
		{ruta: "equipo sumar", args: "<organización> <equipo> <cuenta>", n: 3, hacer: (*peticion).equipoSumar,
			ayuda: "Suma al equipo a alguien de la organización. Un agente no suma: queda pedido y lo acepta una persona."},
		{ruta: "equipo reparto", args: "<organización> <equipo> <turno|carga|no>", opts: "[--cuantos N]", n: 3, valores: []string{"cuantos"},
			hacer: (*peticion).equipoReparto, ayuda: "Reparte lo que se le pide revisar al equipo: llega solo a N de sus personas (una si no lo dices), por turno o a quien menos tiene pendiente. Con «no», a todo el equipo como antes. No cambia quién puede aprobar."},
		{ruta: "equipo quitar", args: "<organización> <equipo> <cuenta>", n: 3, hacer: (*peticion).equipoQuitar,
			ayuda: "Quita a alguien del equipo. Un agente solo quita a quien entró porque él lo pidió, o retira lo que pidió."},
		{ruta: "equipo salir", args: "<organización> <equipo>", n: 2, hacer: (*peticion).equipoSalir,
			ayuda: "Te saca de un equipo en el que estás. Para volver hay que pedirlo. Pide el permiso de salir de organizaciones, que marcas al aprobar jh. Un equipo que llena el proveedor de identidad no se deja."},
		{ruta: "equipo peticiones", args: "<organización> <equipo>", n: 2, hacer: (*peticion).equipoPeticiones,
			ayuda: "Quién pide entrar al equipo. Con un agente pide el permiso de equipos."},
		{ruta: "equipo aceptar", args: "<organización> <equipo> <cuenta>", n: 3, hacer: (*peticion).equipoAceptar,
			ayuda: "Acepta la petición de entrar. Lo hace una persona: un agente no."},
		{ruta: "equipo rechazar", args: "<organización> <equipo> <cuenta>", n: 3, hacer: (*peticion).equipoRechazar,
			ayuda: "Rechaza la petición de entrar. Un agente solo retira lo que pidió él."},
	}
}

// rutaEquipo es la del equipo de los dos primeros argumentos.
func (p *peticion) rutaEquipo() (string, error) {
	ruta, err := p.rutaEquipos()
	if err != nil {
		return "", err
	}
	if s := p.args[1]; s == "" || s == "." || s == ".." || strings.ContainsAny(s, "/?#%") {
		return "", uso("El equipo se escribe con su nombre corto.")
	}
	return ruta + "/" + url.PathEscape(p.args[1]), nil
}

// rutaEquipoCuenta es la de la cuenta del tercer argumento dentro de ese equipo.
func (p *peticion) rutaEquipoCuenta() (string, error) {
	ruta, err := p.rutaEquipo()
	if err != nil {
		return "", err
	}
	cuenta := strings.TrimPrefix(p.args[2], "@")
	if cuenta == "" || cuenta == "." || cuenta == ".." || strings.ContainsAny(cuenta, "/?#%") {
		return "", uso("La cuenta se escribe con su nombre de usuario.")
	}
	return ruta + "/members/" + url.PathEscape(cuenta), nil
}

func (p *peticion) equipoCrear() error {
	ruta, err := p.rutaEquipos()
	if err != nil {
		return err
	}
	cuerpo := map[string]any{"slug": p.args[1], "name": p.valores["nombre"], "description": p.valores["descripcion"]}
	return hecho(p, http.MethodPost, ruta, nil, cuerpo, func(x equipo) {
		p.di("Creado %s/%s.", linea(p.args[0]), linea(x.Slug))
		if x.URL != "" {
			p.di("%s", linea(x.URL))
			p.di("Para sumar gente: %s equipo sumar %s %s <cuenta>", terminalid.Nombre, linea(p.args[0]), linea(x.Slug))
		}
	})
}

func (p *peticion) equipoEditar() error {
	ruta, err := p.rutaEquipo()
	if err != nil {
		return err
	}
	cuerpo := map[string]any{}
	for opcion, campo := range map[string]string{"nombre": "name", "descripcion": "description"} {
		if v, puesto := p.valores[opcion]; puesto {
			cuerpo[campo] = v
		}
	}
	if len(cuerpo) == 0 {
		return uso("Pon --nombre o --descripcion.")
	}
	return hecho(p, http.MethodPatch, ruta, nil, cuerpo, func(struct{}) { p.di("Cambiado.") })
}

func (p *peticion) equipoBorrar() error {
	ruta, err := p.rutaEquipo()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta, nil, nil, func(struct{}) { p.di("Borrado.") })
}

func (p *peticion) equipoPadre() error {
	ruta, err := p.rutaEquipo()
	if err != nil {
		return err
	}
	padre := p.args[2]
	if padre == "ninguno" {
		padre = ""
	}
	return hecho(p, http.MethodPatch, ruta, nil, map[string]any{"parent": padre}, func(struct{}) { p.di("Hecho.") })
}

func (p *peticion) equipoSumar() error {
	ruta, err := p.rutaEquipoCuenta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPut, ruta, nil, nil, func(r struct {
		Status  string `json:"status"`
		Message string `json:"message"`
	}) {
		if r.Status == "pending" {
			p.di("%s", linea(r.Message))
			return
		}
		p.di("Sumado.")
	})
}

func (p *peticion) equipoQuitar() error {
	ruta, err := p.rutaEquipoCuenta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta, nil, nil, func(struct{}) { p.di("Quitado.") })
}

func (p *peticion) equipoSalir() error {
	ruta, err := p.rutaEquipo()
	if err != nil {
		return err
	}
	datos, err := p.api(http.MethodGet, "/api/v1/user", nil, nil)
	if err != nil {
		return err
	}
	var yo cuenta
	if err := json.Unmarshal(datos, &yo); err != nil || yo.Handle == "" {
		return errors.New("el servidor no dijo quién eres")
	}
	return hecho(p, http.MethodDelete, ruta+"/members/"+url.PathEscape(yo.Handle), nil, nil, func(struct{}) { p.di("Saliste del equipo.") })
}

func (p *peticion) equipoReparto() error {
	ruta, err := p.rutaEquipo()
	if err != nil {
		return err
	}
	metodo := p.args[2]
	switch metodo {
	case "no":
		metodo = "off"
	case "turno", "carga":
	default:
		return uso("El reparto es turno, carga o no.")
	}
	reparto := map[string]any{"method": metodo}
	if v, puesto := p.valores["cuantos"]; puesto {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 10 {
			return uso("--cuantos es un número de 1 a 10.")
		}
		reparto["count"] = n
	}
	return hecho(p, http.MethodPatch, ruta, nil, map[string]any{"review_assignment": reparto}, func(struct{}) { p.di("Guardado.") })
}

func (p *peticion) equipoPeticiones() error {
	ruta, err := p.rutaEquipo()
	if err != nil {
		return err
	}
	return leer(p, ruta+"/join-requests", nil, func(rs []struct {
		Account     string `json:"account"`
		RequestedBy string `json:"requested_by"`
	}) {
		if len(rs) == 0 {
			p.di("No hay peticiones pendientes.")
		}
		for _, r := range rs {
			if r.RequestedBy != "" {
				p.di("@%s (lo pidió @%s)", linea(r.Account), linea(r.RequestedBy))
				continue
			}
			p.di("@%s", linea(r.Account))
		}
	})
}

func (p *peticion) equipoAceptar() error {
	return p.equipoContestar(true, p.tr("Aceptada: ya está en el equipo."))
}
func (p *peticion) equipoRechazar() error { return p.equipoContestar(false, "Rechazada.") }

func (p *peticion) equipoContestar(accept bool, done string) error {
	ruta, err := p.rutaEquipo()
	if err != nil {
		return err
	}
	cuenta := strings.TrimPrefix(p.args[2], "@")
	if cuenta == "" || cuenta == "." || cuenta == ".." || strings.ContainsAny(cuenta, "/?#%") {
		return uso("La cuenta se escribe con su nombre de usuario.")
	}
	return hecho(p, http.MethodPost, ruta+"/join-requests/"+url.PathEscape(cuenta), nil, map[string]any{"accept": accept}, func(struct{}) { p.di("%s", done) })
}
