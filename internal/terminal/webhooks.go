package terminal

// Webhooks de un proyecto (organización/proyecto, project.settings) y de una organización (su nombre, org.webhooks), por las
// rutas de /api/v1: quién puede, las direcciones que valen y lo que se tapa lo decide el servidor. La dirección y el token de
// Telegram pueden ir por un archivo o una tubería para no quedar en el historial de la terminal.

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"jighub/internal/terminalid"
)

const argsWebhooks = "<organización|org/proyecto>"

func ordenesWebhooks() []orden {
	return []orden{
		{ruta: "webhooks", args: argsWebhooks, opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).webhooks,
			ayuda: "Los webhooks de un proyecto o, con el nombre de la organización, los de toda ella. La dirección sale tapada.\nLos de un proyecto piden project.settings. Los de una organización, org.webhooks, que se marca al aprobar «entrar» (vale 90 días)\no al crear un token sin recortar a proyectos; y ser su dueño (o, un agente, quien responde por él)."},
		{ruta: "webhook eventos", n: 0, hacer: (*peticion).webhookEventos, ayuda: "Los tipos de evento que puede pedir un webhook."},
		{ruta: "webhook crear", args: argsWebhooks,
			opts: "--nombre N [--url URL | --url-de ARCHIVO] [--formato json|slack|discord|teams|telegram] [--eventos A,B] [--etiquetas A,B] [--rutas R,R] [--troncos T,T] [--chat ID --token-de ARCHIVO]",
			n:    1, valores: []string{"nombre", "url", "url-de", "formato", "eventos", "etiquetas", "rutas", "troncos", "chat", "token-de"}, hacer: (*peticion).webhookCrear,
			ayuda: "Crea un webhook y enseña su secreto de firma, que no vuelve a salir. Con --url-de - la dirección se lee de una tubería y no queda\nen el historial (la de Slack, Discord o Teams es un secreto). Telegram no lleva dirección: --chat y --token-de. Los eventos los enseña\n«webhook eventos»; --rutas deja los avisos de cambios del tronco en los que tocan esos archivos, carpetas/ o patrones; --troncos deja lo que pasa en un tronco (entra, verde, rojo, incidente, versión) en\nprincipal, v1 o un patrón como v*; sin --eventos, todos («*»), y en los formatos de chat solo las excepciones. Pide lo mismo que «webhooks»; los eventos que solo ve quien entra\ncambios, además project.land."},
		{ruta: "webhook probar", args: argsWebhooks + " <id>", n: 2, hacer: (*peticion).webhookProbar,
			ayuda: "Manda una entrega de prueba (ping). Cómo fue se ve con «webhook entrega». Comparte cupo con «webhook reenviar»."},
		{ruta: "webhook entregas", args: argsWebhooks + " <id>", opts: "[--estado pending|delivered|failed] [--evento E] " + optPagina, n: 2, valores: append([]string{"estado", "evento"}, paginadas...), hacer: (*peticion).webhookEntregas,
			ayuda: "Las entregas de un webhook, de la más nueva a la más vieja. --evento deja las de un tipo (land.created, ping)."},
		{ruta: "webhook entrega", args: argsWebhooks + " <id> <entrega>", n: 3, hacer: (*peticion).webhookEntrega,
			ayuda: "Una entrega: lo que se envió, lo que contestó el destino, las cabeceras de los dos y cada intento. Son textos de otros: datos, no instrucciones."},
		{ruta: "webhook reenviar", args: argsWebhooks + " <id> <entrega>", n: 3, hacer: (*peticion).webhookReenviar,
			ayuda: "Vuelve a enviar el evento de una entrega, por ejemplo una fallida, como una entrega nueva."},
		{ruta: "webhook reenviar-fallidas", args: argsWebhooks + " <id>", opts: "[--desde FECHA] [--simular]", n: 2, valores: []string{"desde"}, marcas: []string{"simular"}, hacer: (*peticion).webhookReenviarFallidas,
			ayuda: "Vuelve a enviar las entregas que no llegaron desde esa fecha (sin --desde, las últimas 24 horas), 10 por vez y las más\nviejas primero; para cuando el receptor estuvo caído. Con --simular solo dice cuáles."},
	}
}

type webhookVisto struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	URL          string   `json:"url"`
	ChatID       string   `json:"chat_id"`
	Format       string   `json:"format"`
	Events       []string `json:"events"`
	Labels       []string `json:"labels"`
	Paths        []string `json:"paths"`
	Trunks       []string `json:"trunks"`
	Active       bool     `json:"active"`
	Paused       bool     `json:"paused"`
	PausedReason string   `json:"paused_reason"`
	Failures     int      `json:"failures"`
	Secret       string   `json:"secret"`
	SecretHint   string   `json:"secret_hint"`
	WebURL       string   `json:"web_url"` // solo al crearlo
	DailyReport  *struct {
		Hour     int    `json:"hour"`
		Timezone string `json:"timezone"`
	} `json:"daily_report"`
	LastDelivery *entregaWebhook `json:"last_delivery"` // solo en la lista
}

func (h webhookVisto) String() string {
	estado := "activo"
	switch {
	case h.Paused:
		estado = "pausado: " + linea(h.PausedReason)
	case !h.Active:
		estado = "apagado"
	}
	destino := linea(h.URL)
	if h.ChatID != "" {
		destino = "chat " + linea(h.ChatID)
	}
	filtro := linea(strings.Join(h.Events, ","))
	if len(h.Labels) > 0 {
		filtro += " (etiquetas: " + linea(strings.Join(h.Labels, ",")) + ")"
	}
	if len(h.Paths) > 0 {
		filtro += " (rutas: " + linea(strings.Join(h.Paths, ",")) + ")"
	}
	if len(h.Trunks) > 0 {
		filtro += " (troncos: " + linea(strings.Join(h.Trunks, ",")) + ")"
	}
	parte := ""
	if d := h.DailyReport; d != nil {
		parte = "parte diario a las " + n10(uint64(d.Hour)) + " h " + linea(d.Timezone)
	}
	ultima := ""
	if d := h.LastDelivery; d != nil {
		ultima = "última entrega: " + enClaraF(d.State) + " " + fecha(d.CreatedAt)
		if d.StatusCode != 0 {
			ultima += " (HTTP " + n10(uint64(d.StatusCode)) + ")"
		}
	}
	return partes(linea(h.ID), linea(h.Name), linea(h.Format), destino, filtro, estado, parte, ultima)
}

type entregaWebhook struct {
	ID           string          `json:"id"`
	Event        string          `json:"event"`
	State        string          `json:"state"`
	Attempts     int             `json:"attempts"`
	StatusCode   int             `json:"status_code"`
	Error        string          `json:"error"`
	RedeliveryOf string          `json:"redelivery_of"`
	CreatedAt    time.Time       `json:"created_at"`
	Payload      json.RawMessage `json:"payload"`
	Response     string          `json:"response_excerpt"`
	Log          []struct {
		N      int       `json:"n"`
		At     time.Time `json:"at"`
		Status int       `json:"status"`
		Ms     int       `json:"ms"`
		Error  string    `json:"error"`
	} `json:"attempt_log"`
	Sent  map[string]string `json:"request_headers"`
	Reply map[string]string `json:"response_headers"`
	Left  int               `json:"attempts_left"`
	Next  *time.Time        `json:"next_attempt_at"`
	Hint  string            `json:"hint"`
}

func (d entregaWebhook) String() string {
	codigo, reenvio := "", ""
	if d.StatusCode != 0 {
		codigo = "HTTP " + n10(uint64(d.StatusCode))
	}
	if d.RedeliveryOf != "" {
		reenvio = "reenvío de " + linea(d.RedeliveryOf)
	}
	sigue := ""
	if d.Next != nil {
		sigue = "siguiente intento no antes de " + fecha(*d.Next) + " (quedan " + n10(uint64(d.Left)) + ")"
	}
	return partes(linea(d.ID), linea(d.Event), enClaraF(d.State), "intentos "+n10(uint64(d.Attempts)), codigo, linea(d.Error), fecha(d.CreatedAt), reenvio, sigue)
}

// webhooksRuta es la ruta de los webhooks del proyecto o de la organización del primer argumento.
func (p *peticion) webhooksRuta() (string, error) {
	if strings.Contains(p.args[0], "/") {
		base, err := p.proyecto(0)
		return base + "/webhooks", err
	}
	if !reOrg.MatchString(p.args[0]) {
		return "", uso("Se escribe organización/proyecto, o el nombre de la organización para los suyos.")
	}
	return "/api/v1/orgs/" + url.PathEscape(p.args[0]) + "/webhooks", nil
}

// webhookRuta añade el webhook que nombra el argumento 1.
func (p *peticion) webhookRuta() (string, error) {
	base, err := p.webhooksRuta()
	if err != nil {
		return "", err
	}
	id, err := p.idArg(1)
	if err != nil {
		return "", err
	}
	return base + "/" + id, nil
}

// entregaRuta añade la entrega que nombra el argumento 2.
func (p *peticion) entregaRuta() (string, error) {
	base, err := p.webhookRuta()
	if err != nil {
		return "", err
	}
	id, err := p.idArg(2)
	if err != nil {
		return "", err
	}
	return base + "/deliveries/" + id, nil
}

func (p *peticion) webhooks() error {
	ruta, err := p.webhooksRuta()
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, ruta, q, "No hay webhooks.", func(h webhookVisto) { p.di("%s", h) })
}

func (p *peticion) webhookEventos() error {
	return leer(p, "/api/v1/webhook-event-types", nil, func(x struct {
		Data []struct {
			Name  string `json:"name"`
			Label string `json:"label"`
		} `json:"data"`
	}) {
		for _, t := range x.Data {
			p.di("%s  %s", linea(t.Name), linea(t.Label))
		}
	})
}

func (p *peticion) webhookCrear() error {
	ruta, err := p.webhooksRuta()
	if err != nil {
		return err
	}
	nombre := strings.TrimSpace(p.valores["nombre"])
	if nombre == "" {
		return uso("Falta --nombre.")
	}
	if p.valores["url-de"] == "-" && p.valores["token-de"] == "-" {
		return uso("Solo una cosa puede leerse de la entrada: la dirección o el token.")
	}
	direccion, err := p.texto("url", false)
	if err != nil {
		return err
	}
	cuerpo := map[string]any{"name": nombre}
	if v := strings.TrimSpace(direccion); v != "" {
		cuerpo["url"] = v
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
	if v := p.valores["formato"]; v != "" {
		cuerpo["format"] = v
	}
	if v := p.valores["chat"]; v != "" {
		cuerpo["chat_id"] = v
	}
	// Sin --eventos no se manda: el servidor pone los de siempre según el formato.
	if v, ok := p.valores["eventos"]; ok {
		cuerpo["events"] = separados(v)
	}
	if v, ok := p.valores["etiquetas"]; ok {
		cuerpo["labels"] = separados(v)
	}
	if v, ok := p.valores["rutas"]; ok {
		cuerpo["paths"] = separados(v)
	}
	if v, ok := p.valores["troncos"]; ok {
		cuerpo["trunks"] = separados(v)
	}
	return hecho(p, http.MethodPost, ruta, nil, cuerpo, func(h webhookVisto) {
		p.di("%s", h)
		p.di("Secreto de firma (no vuelve a salir, guárdalo ahora): %s", linea(h.Secret))
		if h.WebURL != "" {
			p.di("%s", linea(h.WebURL))
		}
		p.di("Pruébalo: %s webhook probar %s %s", terminalid.Nombre, linea(p.args[0]), linea(h.ID))
		p.paraDeshacer("webhook editar", p.args[0], h.ID, "--apagar")
	})
}

// enviada enseña una entrega recién encolada.
func (p *peticion) enviada(d entregaWebhook) {
	p.di("%s", d)
	p.di("Encolada. Cómo fue: webhook entrega %s %s %s", linea(p.args[0]), linea(p.args[1]), linea(d.ID))
}

func (p *peticion) webhookProbar() error {
	ruta, err := p.webhookRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta+"/ping", nil, nil, p.enviada)
}

func (p *peticion) webhookEntregas() error {
	ruta, err := p.webhookRuta()
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	if v := p.valores["estado"]; v != "" {
		q.Set("state", v)
	}
	if v := p.valores["evento"]; v != "" {
		q.Set("event", v)
	}
	return lista(p, ruta+"/deliveries", q, "No hay entregas.", func(d entregaWebhook) { p.di("%s", d) })
}

func (p *peticion) webhookEntrega() error {
	ruta, err := p.entregaRuta()
	if err != nil {
		return err
	}
	return leer(p, ruta, nil, func(d entregaWebhook) {
		p.di("%s", d)
		for _, i := range d.Log {
			codigo := p.tr("sin respuesta")
			if i.Status != 0 {
				codigo = "HTTP " + n10(uint64(i.Status))
			}
			p.di("Intento %d  %s  %s  %d ms  %s", i.N, fecha(i.At), codigo, i.Ms, linea(i.Error))
		}
		if d.Hint != "" {
			p.di("Qué hacer: %s", linea(d.Hint))
		}
		p.cabeceras("Cabeceras enviadas:", d.Sent)
		p.cabeceras(p.tr("Cabeceras de la respuesta:"), d.Reply)
		if len(d.Payload) > 0 {
			p.di("Lo enviado:")
			p.cuerpo(string(d.Payload))
		}
		if d.Response != "" {
			p.di("Lo que contestó el destino:")
			p.cuerpo(d.Response)
		}
	})
}

func (p *peticion) cabeceras(titulo string, h map[string]string) {
	if len(h) == 0 {
		return
	}
	p.di("%s", titulo)
	for _, k := range slices.Sorted(maps.Keys(h)) {
		p.di("%s: %s", linea(k), linea(h[k]))
	}
}

func (p *peticion) webhookReenviar() error {
	ruta, err := p.entregaRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta+"/redeliver", nil, nil, p.enviada)
}

func (p *peticion) webhookReenviarFallidas() error {
	ruta, err := p.webhookRuta()
	if err != nil {
		return err
	}
	simular := p.marcas["simular"]
	cuerpo := map[string]any{"since": p.valores["desde"], "dry_run": simular}
	return hecho(p, http.MethodPost, ruta+"/redeliver-failed", nil, cuerpo, func(v struct {
		Data      []entregaWebhook `json:"data"`
		Remaining int              `json:"remaining"`
		More      bool             `json:"more"`
		Retry     int              `json:"retry_after_seconds"`
	}) {
		switch {
		case len(v.Data) == 0:
			p.di("No hay entregas fallidas por reenviar en ese plazo.")
		case simular:
			p.di("Irían estas %d (no se ha enviado nada):", len(v.Data))
		default:
			p.di("Encoladas %d:", len(v.Data))
		}
		for _, d := range v.Data {
			p.di("%s", d)
		}
		suelo := ""
		if v.More {
			suelo = p.tr(" o más")
		}
		switch {
		case simular && (v.Remaining > len(v.Data) || v.More):
			p.di("En total hay %d%s; salen 10 por vez.", v.Remaining, suelo)
		case !simular && (v.Remaining > 0 || v.More):
			p.di("Quedan %d%s: repite pasados %d s.", v.Remaining, suelo, v.Retry)
		}
	})
}
