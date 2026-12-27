package terminal

// El sitio web de un proyecto: GET, PUT y DELETE …/site, lo mismo que Ajustes → Sitio de la web. Quién puede lo decide el
// servidor.

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

func ordenesSitio() []orden {
	return []orden{
		{ruta: "sitio ver", args: "<org/proyecto>", opts: "[--en @N]", n: 1, valores: []string{"en"}, hacer: (*peticion).sitioVer,
			ayuda: "El sitio web del proyecto: si está encendido, su dirección, la carpeta y cuándo publica, qué @N sirve y, si no se ve o va atrasado,\npor qué (con el tronco rojo, «jh verificacion»). No hay que volver a publicar: sirve solo lo que entra.\nCon --en @N, la dirección de la vista previa de ese cambio (de una propuesta sin entrar no hay). Pide project.settings."},
		{ruta: "sitio encender", args: "<org/proyecto>", opts: "[--carpeta C] [--publicar verde|tronco]", n: 1, valores: []string{"carpeta", "publicar"}, hacer: (*peticion).sitioEncender,
			ayuda: "Enciende el sitio web, o cambia el que ya está encendido; lo que no digas se queda como está. Publica tal cual los archivos de una\ncarpeta del tronco (--carpeta \"\" es la raíz). Lo ve quien ve el proyecto: en uno público, cualquiera. Pide project.visibility (publicar)."},
		{ruta: "sitio apagar", args: "<org/proyecto>", n: 1, hacer: (*peticion).sitioApagar,
			ayuda: "Apaga el sitio web: la dirección deja de responder y el código no se toca. Pide project.visibility (publicar)."},
	}
}

type sitio struct {
	Enabled       bool   `json:"enabled"`
	URL           string `json:"url"`
	Folder        string `json:"folder"`
	Publish       string `json:"publish"`
	Blocked       bool   `json:"blocked"`
	BlockedReason string `json:"blocked_reason"`
	Withdrawn     bool   `json:"withdrawn"`
	Published     uint64 `json:"published"`
	LoginRequired bool   `json:"login_required"`
	Detail        string `json:"detail"`
	PreviewURL    string `json:"preview_url"`
}

func (p *peticion) pintaSitio(s sitio) {
	estado := "apagado"
	if s.Enabled {
		estado = "encendido"
	}
	carpeta := linea(s.Folder)
	if carpeta == "" {
		carpeta = p.tr("la raíz")
	}
	publica := p.tr("solo en verde")
	if s.Publish == "tronco" {
		publica = p.tr("cada cambio al entrar")
	}
	p.di("Sitio %s: %s", estado, linea(s.URL))
	p.di("Carpeta: %s. Publica: %s.", carpeta, publica)
	if s.Blocked {
		p.di("Lo apagó la administración de la instalación: %s", linea(s.BlockedReason))
	}
	if s.Withdrawn {
		p.di("El proyecto está retirado: el sitio no se sirve.")
	}
	if s.Published > 0 {
		p.di("Sirve @%d.", s.Published)
	}
	if s.Detail != "" {
		p.di("%s", linea(s.Detail))
	}
	if s.LoginRequired {
		p.di("La dirección pide sesión de navegador: con un token no se abre.")
	}
	if s.PreviewURL != "" {
		p.di("Vista previa: %s", linea(s.PreviewURL))
	}
}

func (p *peticion) sitioVer() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	var q url.Values
	if v, ok := p.valores["en"]; ok {
		n, err := numero(strings.TrimPrefix(v, "@"), "--en")
		if err != nil {
			return err
		}
		q = url.Values{"at": {strconv.FormatUint(n, 10)}}
	}
	return leer(p, base+"/site", q, p.pintaSitio)
}

func (p *peticion) sitioEncender() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	cuerpo := map[string]string{}
	if v, ok := p.valores["carpeta"]; ok {
		cuerpo["folder"] = v
	}
	if v, ok := p.valores["publicar"]; ok {
		if v != "verde" && v != "tronco" {
			return uso("--publicar es verde o tronco.")
		}
		cuerpo["publish"] = v
	}
	return hecho(p, http.MethodPut, base+"/site", nil, cuerpo, p.pintaSitio)
}

func (p *peticion) sitioApagar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, base+"/site", nil, nil, func(struct{}) { p.di("El sitio quedó apagado.") })
}
