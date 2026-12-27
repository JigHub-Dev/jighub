package terminal

// Integraciones, por lo que la API deja: el directorio de aplicaciones y las autorizadas (autorizar y quitar es de una
// persona en la web), el envío de un proyecto a un repositorio git y el estado del envío de la auditoría.

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func ordenesIntegraciones() []orden {
	return []orden{
		{ruta: "aplicaciones", opts: "[--buscar Q] [--categoria C] " + optPagina, valores: append([]string{"buscar", "categoria"}, paginadas...), hacer: (*peticion).aplicaciones,
			ayuda: "El directorio de aplicaciones que se pueden conectar."},
		{ruta: "aplicacion ver", args: "<aplicación>", n: 1, hacer: (*peticion).aplicacionVer,
			ayuda: "Una aplicación del directorio y qué permisos pide, con el motivo que da quien la hizo."},
		{ruta: "aplicacion uso", args: "<aplicación>", opts: "[--dias N]", n: 1, valores: []string{"dias"}, hacer: (*peticion).aplicacionUso,
			ayuda: "Cuánto usan la API los usuarios de una aplicación tuya, sin decir quiénes son."},
		{ruta: "aplicaciones-mias", opts: optPagina, valores: paginadas, hacer: (*peticion).aplicacionesMias,
			ayuda: "Las aplicaciones que has autorizado en tu cuenta, con sus permisos. Quitarlas es en la web."},
		{ruta: "aplicaciones-de", args: "<organización>", opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).aplicacionesDe,
			ayuda: "Las aplicaciones de una organización. Solo para una persona dueña."},
		{ruta: "envio-git ver", args: argsProyecto, n: 1, hacer: (*peticion).envioGitVer,
			ayuda: "El envío del proyecto a un repositorio git externo: estado, último cambio enviado, último error, próximo reintento y las\netiquetas de versión sin poner con su porqué. Pide los ajustes del proyecto; se configura en la web."},
		{ruta: "envio-git reintentar", args: argsProyecto, n: 1, hacer: (*peticion).envioGitReintentar,
			ayuda: "Envía ya al repositorio externo. Uno parado se reanuda en la web."},
		{ruta: "envio-git apagar", args: argsProyecto, n: 1, hacer: (*peticion).envioGitApagar,
			ayuda: "Apaga el envío y borra su credencial (volver a ponerlo se hace en la web). Lo ya enviado sigue en el destino."},
		{ruta: "organizacion envios-auditoria", args: "<organización>", opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).enviosAuditoria,
			ayuda: "Cómo va el envío de la auditoría de la organización a sus destinos: pendientes, retraso y descartados."},
	}
}

type aplicacionJSON struct {
	ClientID    string `json:"client_id"`
	Name        string `json:"name"`
	Summary     string `json:"summary"`
	Description string `json:"description"`
	Category    string `json:"category"`
	Homepage    string `json:"homepage_url"`
	Privacy     string `json:"privacy_url"`
	Scopes      []struct {
		Scope  string `json:"scope"`
		Label  string `json:"label"`
		Reason string `json:"reason"`
	} `json:"scopes"`
}

func (p *peticion) aplicaciones() error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	for opcion, campo := range map[string]string{"buscar": "q", "categoria": "category"} {
		if v := p.valores[opcion]; v != "" {
			q.Set(campo, v)
		}
	}
	return lista(p, "/api/v1/apps", q, "No hay aplicaciones.", func(a aplicacionJSON) {
		p.di("%s", partes(linea(a.ClientID), linea(a.Name), linea(a.Category), linea(a.Summary)))
	})
}

func (p *peticion) rutaAplicacion(resto string) (string, error) {
	if !reOrg.MatchString(p.args[0]) {
		return "", uso("La aplicación se escribe con el identificador que enseña «aplicaciones».")
	}
	return "/api/v1/apps/" + url.PathEscape(p.args[0]) + resto, nil
}

func (p *peticion) aplicacionVer() error {
	ruta, err := p.rutaAplicacion("")
	if err != nil {
		return err
	}
	return leer(p, ruta, nil, func(a aplicacionJSON) {
		p.di("%s", partes(linea(a.ClientID), linea(a.Name), linea(a.Category)))
		if a.Summary != "" {
			p.di("%s", linea(a.Summary))
		}
		p.cuerpo(a.Description)
		if a.Homepage != "" {
			p.di("Sitio: %s", linea(a.Homepage))
		}
		if a.Privacy != "" {
			p.di("Privacidad: %s", linea(a.Privacy))
		}
		for _, s := range a.Scopes {
			p.di("  %s", partes(linea(s.Scope), linea(s.Label), linea(s.Reason)))
		}
	})
}

func (p *peticion) aplicacionUso() error {
	ruta, err := p.rutaAplicacion("/usage")
	if err != nil {
		return err
	}
	q := url.Values{}
	if v, ok := p.valores["dias"]; ok {
		n, err := numero(v, "--dias")
		if err != nil {
			return err
		}
		q.Set("days", strconv.FormatUint(n, 10))
	}
	return hecho(p, http.MethodGet, ruta, q, nil, func(x struct {
		Days        int    `json:"days"`
		Since       string `json:"since"`
		Users       int64  `json:"users"`
		Requests    int64  `json:"requests"`
		Errors      int64  `json:"errors"`
		RateLimited int64  `json:"rate_limited"`
	}) {
		p.di("En %d días (desde %s): %d personas, %d peticiones, %d errores, %d rechazadas por límite.", x.Days, linea(x.Since), x.Users, x.Requests, x.Errors, x.RateLimited)
	})
}

type aplicacionPuesta struct {
	ClientID    string     `json:"client_id"`
	Name        string     `json:"name"`
	Scopes      []string   `json:"scopes"`
	Installed   bool       `json:"installed"`
	Removed     bool       `json:"removed"`
	Withdrawn   bool       `json:"withdrawn"`
	AllProjects bool       `json:"all_projects"`
	Projects    int        `json:"projects"`
	LastUsedAt  *time.Time `json:"last_used_at"`
}

func (p *peticion) puestas(ruta, vacio string) error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, ruta, q, vacio, func(a aplicacionPuesta) {
		estado, donde, ultimo := "activa", n10(uint64(max(a.Projects, 0)))+" proyectos", ""
		switch {
		case a.Withdrawn:
			estado = p.tr("retirada del directorio")
		case a.Removed:
			estado = "quitada"
		case !a.Installed:
			estado = p.tr("sin instalar")
		}
		if a.AllProjects {
			donde = p.tr("todos los proyectos")
		}
		if a.LastUsedAt != nil {
			ultimo = "usada " + fecha(*a.LastUsedAt)
		}
		p.di("%s", partes(linea(a.ClientID), linea(a.Name), estado, donde, ultimo, linea(strings.Join(a.Scopes, ","))))
	})
}

func (p *peticion) aplicacionesMias() error {
	return p.puestas("/api/v1/user/apps", p.tr("No has autorizado ninguna aplicación."))
}

func (p *peticion) aplicacionesDe() error {
	ruta, err := p.rutaOrg("/apps")
	if err != nil {
		return err
	}
	return p.puestas(ruta, p.tr("La organización no tiene aplicaciones."))
}

func (p *peticion) rutaEnvioGit(resto string) (string, error) {
	base, err := p.proyecto(0)
	return base + "/push-mirror" + resto, err
}

func (p *peticion) envioGitVer() error {
	ruta, err := p.rutaEnvioGit("")
	if err != nil {
		return err
	}
	return leer(p, ruta, nil, func(x struct {
		Configured        bool       `json:"configured"`
		Available         bool       `json:"available"`
		URL               string     `json:"url"`
		Branch            string     `json:"branch"`
		Status            string     `json:"status"`
		Reason            string     `json:"reason"`
		LastChange        int64      `json:"last_change"`
		LastSentAt        *time.Time `json:"last_sent_at"`
		LastError         string     `json:"last_error"`
		UnavailableReason string     `json:"unavailable_reason"`
		Sending           bool       `json:"sending"`
		Notice            string     `json:"notice"`
		NextRetryAt       *time.Time `json:"next_retry_at"`
		LastCommit        string     `json:"last_commit"`
		SkippedTags       []struct {
			Tag     string `json:"tag"`
			Message string `json:"message"`
		} `json:"skipped_tags"`
		SkippedTagsMore int `json:"skipped_tags_more"`
	}) {
		if !x.Configured {
			if x.Available {
				p.di("No hay envío a git. Se configura en la web, en los ajustes del proyecto.")
			} else {
				p.di("No hay envío a git, y aquí no se puede configurar.")
				if x.UnavailableReason != "" {
					p.di("%s", linea(x.UnavailableReason))
				}
			}
			return
		}
		estado := p.tr("activo")
		switch {
		case x.Status == "paused":
			estado = p.tr("parado: ") + linea(x.Reason)
		case x.Sending:
			estado = p.tr("enviando")
		}
		p.di("%s", partes(linea(x.URL), p.tr("rama ")+linea(x.Branch), estado))
		if x.LastSentAt != nil {
			p.di("Último envío: @%d, %s.", x.LastChange, fecha(*x.LastSentAt))
		} else {
			p.di("Todavía no se ha enviado nada.")
		}
		for _, l := range []string{x.UnavailableReason, x.Notice} {
			if l != "" {
				p.di("%s", linea(l))
			}
		}
		if x.LastError != "" {
			p.di("Último error: %s", linea(x.LastError))
		}
		if x.NextRetryAt != nil {
			p.di("Próximo intento automático: %s.", fecha(*x.NextRetryAt))
		}
		if x.LastCommit != "" {
			p.di("Último commit enviado: %s", linea(x.LastCommit))
		}
		if len(x.SkippedTags) > 0 {
			p.di("Etiquetas de versión sin poner en el destino:")
			for _, t := range x.SkippedTags {
				p.di("  %s: %s", linea(t.Tag), linea(t.Message))
			}
			if x.SkippedTagsMore > 0 {
				p.di("Y %d más.", x.SkippedTagsMore)
			}
		}
	})
}

func (p *peticion) envioGitReintentar() error {
	ruta, err := p.rutaEnvioGit("/retry")
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta, nil, nil, func(struct{}) { p.di("Pedido el envío.") })
}

func (p *peticion) envioGitApagar() error {
	ruta, err := p.rutaEnvioGit("")
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta, nil, nil, func(struct{}) { p.di("Envío apagado.") })
}

func (p *peticion) enviosAuditoria() error {
	ruta, err := p.rutaOrg("/audit-streams")
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, ruta, q, "La organización no envía su auditoría a ningún destino.", func(x struct {
		Name    string `json:"name"`
		Kind    string `json:"kind"`
		Host    string `json:"host"`
		State   string `json:"state"`
		Pending int64  `json:"pending"`
		Lag     int64  `json:"lag_seconds"`
		Dropped int64  `json:"dropped"`
	}) {
		p.di("%s  %s  %s  %s  pendientes %d, retraso %d s, descartados %d", linea(x.Name), linea(x.Kind), linea(x.Host), p.enClaro(x.State), x.Pending, x.Lag, x.Dropped)
	})
}
