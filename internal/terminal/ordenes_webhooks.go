package terminal

// Lo que le faltaba a los webhooks: ver uno, cambiarlo, quitarlo, rotar su secreto y probar una plantilla del cuerpo.
// Los mismos permisos que «webhooks» (webhooks.go).

import (
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/terminalid"
)

const argsWebhook = argsWebhooks + " <id>"

func ordenesWebhooksAjustes() []orden {
	return []orden{
		{ruta: "webhook ver", args: argsWebhook, n: 2, hacer: (*peticion).webhookVer,
			ayuda: "Un webhook con sus eventos, si está pausado y por qué, y su plantilla del cuerpo si la tiene."},
		{ruta: "webhook editar", args: argsWebhook,
			opts: "[--nombre N] [--url URL | --url-de ARCHIVO] [--formato F] [--eventos A,B] [--etiquetas A,B] [--rutas R,R] [--troncos T,T] [--chat ID] [--token-de ARCHIVO] [--plantilla-de ARCHIVO | --sin-plantilla] [--encender | --apagar] [--parte HORA [--zona Z] | --sin-parte]",
			n:    2, valores: []string{"nombre", "url", "url-de", "formato", "eventos", "etiquetas", "rutas", "troncos", "chat", "token-de", "plantilla-de", "parte", "zona"},
			marcas: []string{"sin-plantilla", "encender", "apagar", "sin-parte"}, hacer: (*peticion).webhookEditar,
			ayuda: "Cambia lo que nombres y deja lo demás. --encender también quita una pausa por fallos. La plantilla del cuerpo es solo del\nformato json; pruébala antes con «webhook plantilla».\n--rutas y --troncos, como en «webhook crear»; con \"\" quitan su filtro.\n--parte 9 --zona America/Bogota manda al chat un parte diario con cifras y enlaces, si pasó algo (proyecto y formato de chat). Lo enciende una persona, no un agente."},
		{ruta: "webhook borrar", args: argsWebhook, n: 2, hacer: (*peticion).webhookBorrar,
			ayuda: "Quita un webhook: deja de entregar y sus entregas dejan de verse. Para pararlo sin perderlo, «webhook editar --apagar»."},
		{ruta: "webhook rotar-secreto", args: argsWebhook, n: 2, hacer: (*peticion).webhookRotar,
			ayuda: "Cambia el secreto de firma y enseña el nuevo, que no vuelve a salir. Tienes 24 horas para cambiarlo en quien comprueba la firma: mientras, cada entrega va firmada también con el anterior."},
		{ruta: "webhook plantilla", args: argsWebhooks, opts: "--de ARCHIVO [--evento E]", n: 1, valores: []string{"de", "evento"}, hacer: (*peticion).webhookPlantilla,
			ayuda: "Enseña el cuerpo que saldría con esa plantilla y un evento inventado («-» la lee de la entrada). No envía ni guarda nada.\nLos marcadores son {{campo}}, como {{type}}, {{actor}}, {{project.name}} o {{data.title}}; {{campo|N}} lo recorta."},
	}
}

type webhookEntero struct {
	webhookVisto
	Plantilla string `json:"body_template"`
}

func (p *peticion) webhookVer() error {
	ruta, err := p.webhookRuta()
	if err != nil {
		return err
	}
	return leer(p, ruta, nil, func(h webhookEntero) {
		p.di("%s", h.webhookVisto)
		if h.SecretHint != "" {
			p.di("El secreto de firma termina en %s", linea(h.SecretHint))
		}
		if h.Failures > 0 {
			p.di("Fallos seguidos: %d", h.Failures)
		}
		if h.Paused || !h.Active {
			p.di("Para encenderlo, con el destino ya arreglado: %s webhook editar %s %s --encender", terminalid.Nombre, linea(p.args[0]), linea(h.ID))
			p.di("Lo que pasa mientras no está encendido no se guarda para reenviarlo. Las fallidas: webhook reenviar-fallidas.")
		}
		if h.Plantilla != "" {
			p.di("Plantilla del cuerpo:")
			p.cuerpo(h.Plantilla)
		}
	})
}

func (p *peticion) webhookEditar() error {
	ruta, err := p.webhookRuta()
	if err != nil {
		return err
	}
	if p.marcas["encender"] && p.marcas["apagar"] {
		return uso("Usa --encender o --apagar, no los dos.")
	}
	_, conPlantilla := p.valores["plantilla-de"]
	if conPlantilla && p.marcas["sin-plantilla"] {
		return uso("Usa --plantilla-de o --sin-plantilla, no los dos.")
	}
	deEntrada := 0
	for _, o := range []string{"url-de", "token-de", "plantilla-de"} {
		if p.valores[o] == "-" {
			deEntrada++
		}
	}
	if deEntrada > 1 {
		return uso("Solo una cosa puede leerse de la entrada.")
	}
	cuerpo := map[string]any{}
	for opcion, campo := range map[string]string{"nombre": "name", "formato": "format", "chat": "chat_id"} {
		if v, ok := p.valores[opcion]; ok {
			cuerpo[campo] = v
		}
	}
	for opcion, campo := range map[string]string{"eventos": "events", "etiquetas": "labels", "rutas": "paths", "troncos": "trunks"} {
		if v, ok := p.valores[opcion]; ok {
			cuerpo[campo] = separados(v)
		}
	}
	_, directa := p.valores["url"]
	_, deArchivo := p.valores["url-de"]
	if directa || deArchivo {
		direccion, err := p.texto("url", true)
		if err != nil {
			return err
		}
		cuerpo["url"] = strings.TrimSpace(direccion)
	}
	if archivo, ok := p.valores["token-de"]; ok {
		token, err := p.leerArchivo(archivo, maxTexto)
		if err != nil {
			return err
		}
		token = strings.TrimSpace(token)
		p.ocultos.anota(token)
		cuerpo["token"] = token
	}
	if conPlantilla {
		t, err := p.texto("plantilla", true)
		if err != nil {
			return err
		}
		cuerpo["body_template"] = t
	}
	if p.marcas["sin-plantilla"] {
		cuerpo["body_template"] = ""
	}
	if p.marcas["encender"] || p.marcas["apagar"] {
		cuerpo["active"] = p.marcas["encender"]
	}
	hora, conParte := p.valores["parte"]
	zona, conZona := p.valores["zona"]
	switch {
	case conParte && p.marcas["sin-parte"]:
		return uso("Usa --parte o --sin-parte, no los dos.")
	case conZona && !conParte:
		return uso("--zona va con --parte.")
	case conParte:
		h, err := strconv.Atoi(strings.TrimSpace(hora))
		if err != nil || h < 0 || h > 23 {
			return uso("--parte es la hora, de 0 a 23.")
		}
		cuerpo["daily_report"] = map[string]any{"hour": h, "timezone": zona}
	case p.marcas["sin-parte"]:
		cuerpo["daily_report"] = map[string]any{"off": true}
	}
	if len(cuerpo) == 0 {
		return uso("No hay nada que cambiar: nombra al menos una opción.")
	}
	return hecho(p, http.MethodPatch, ruta, nil, cuerpo, func(h webhookVisto) { p.di("%s", h) })
}

func (p *peticion) webhookBorrar() error {
	ruta, err := p.webhookRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta, nil, nil, func(struct{}) { p.di("Webhook quitado.") })
}

func (p *peticion) webhookRotar() error {
	ruta, err := p.webhookRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta+"/rotate-secret", nil, nil, func(h webhookVisto) {
		p.di("%s", h)
		p.di("Secreto de firma nuevo (no vuelve a salir, guárdalo ahora): %s", linea(h.Secret))
	})
}

func (p *peticion) webhookPlantilla() error {
	ruta, err := p.webhooksRuta()
	if err != nil {
		return err
	}
	if _, ok := p.valores["de"]; !ok {
		return uso("Falta --de ARCHIVO (con - para la entrada).")
	}
	plantilla, err := p.leerArchivo(p.valores["de"], maxTexto)
	if err != nil {
		return err
	}
	cuerpo := map[string]any{"body_template": plantilla}
	if v := p.valores["evento"]; v != "" {
		cuerpo["event"] = v
	}
	return hecho(p, http.MethodPost, ruta+"/template-preview", nil, cuerpo, func(x struct {
		Event string `json:"event"`
		Body  string `json:"body"`
		Bytes int    `json:"bytes"`
	}) {
		p.di("Evento de muestra %s, %d bytes:", linea(x.Event), x.Bytes)
		p.cuerpo(x.Body)
	})
}
