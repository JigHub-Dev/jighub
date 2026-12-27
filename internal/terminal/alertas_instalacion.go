package terminal

// Qué comprobaciones de la instalación avisan y a quién: /api/v1/instance/alerts. Solo para la persona que la administra.

import (
	"net/http"
	"net/url"
	"strings"
)

const rutaAlertas = "/api/v1/instance/alerts"

var ordenAlertas = orden{ruta: "instalacion alertas", hacer: (*peticion).instalacionAlertas,
	ayuda: "Qué comprobaciones de la instalación avisan, por dónde (correo, webhook), a quién y cuáles están silenciadas. Solo para\nquien la administra, con un token sin recortar."}

var ordenAlertasPoner = orden{ruta: "instalacion alertas poner", args: "<comprobación>", n: 1, opts: "[--correo si|no] [--webhook si|no] [--para USUARIOS|todos] [--silenciar HORAS]",
	valores: []string{"correo", "webhook", "para", "silenciar"}, hacer: (*peticion).instalacionAlertaPoner,
	ayuda: "Cambia el aviso de una comprobación (su clave sale en «jh instalacion alertas»). --para elige quién recibe el correo, entre\nquienes administran; --silenciar la calla esas horas (0 lo quita) y al acabar, si sigue mal, vuelve a avisar.\nPide un token sin recortar que lleve instance.manage."}

var ordenAlertasQuitar = orden{ruta: "instalacion alertas quitar", args: "<comprobación>", n: 1, hacer: (*peticion).instalacionAlertaQuitar,
	ayuda: "Devuelve el aviso de una comprobación a lo de fábrica: correo a quien administra, webhook y sin silencio.\nPide un token sin recortar que lleve instance.manage."}

type alertasInstalacion struct {
	Channels []string `json:"channels"`
	Alerts   []struct {
		Key        string   `json:"key"`
		Name       string   `json:"name"`
		Email      bool     `json:"email"`
		Webhook    bool     `json:"webhook"`
		Recipients []string `json:"recipients"`
		Muted      string   `json:"muted_until"`
	} `json:"alerts"`
}

func (p *peticion) diAlertas(x alertasInstalacion) {
	for _, a := range x.Alerts {
		var by []string
		if a.Email {
			to := p.tr("todos los que administran")
			if len(a.Recipients) > 0 {
				to = strings.Join(a.Recipients, ", ")
			}
			by = append(by, "correo a "+to)
		}
		if a.Webhook {
			by = append(by, "webhook")
		}
		how := p.tr("no avisa")
		if len(by) > 0 {
			how = strings.Join(by, " y ")
		}
		if a.Muted != "" {
			how += " (silenciada hasta " + a.Muted + ")"
		}
		p.di("%s (%s): %s", linea(a.Key), linea(a.Name), linea(how))
	}
	if len(x.Channels) == 0 {
		p.di("Ahora nadie recibe los avisos: falta el correo saliente o JIGHUB_ALERT_WEBHOOK_URL.")
	}
}

func (p *peticion) instalacionAlertas() error {
	return leer(p, rutaAlertas, nil, p.diAlertas)
}

func (p *peticion) instalacionAlertaPoner() error {
	cuerpo := map[string]any{}
	for opcion, campo := range map[string]string{"correo": "email", "webhook": "webhook"} {
		switch p.valores[opcion] {
		case "":
		case "si", "sí":
			cuerpo[campo] = true
		case "no":
			cuerpo[campo] = false
		default:
			return uso("--" + opcion + " es si o no.")
		}
	}
	if v := p.valores["para"]; v != "" {
		to := []string{}
		if v != "todos" {
			for _, name := range strings.Split(v, ",") {
				if name = strings.TrimSpace(name); name != "" {
					to = append(to, name)
				}
			}
		}
		cuerpo["recipients"] = to
	}
	if v := p.valores["silenciar"]; v != "" {
		n, err := numero(v, "--silenciar")
		if err != nil {
			return err
		}
		cuerpo["mute_hours"] = n
	}
	if len(cuerpo) == 0 {
		return uso("Di qué cambiar: --correo, --webhook, --para o --silenciar.")
	}
	return hecho(p, http.MethodPut, rutaAlertas+"/"+url.PathEscape(p.args[0]), nil, cuerpo, p.diAlertas)
}

func (p *peticion) instalacionAlertaQuitar() error {
	return hecho(p, http.MethodDelete, rutaAlertas+"/"+url.PathEscape(p.args[0]), nil, nil, p.diAlertas)
}
