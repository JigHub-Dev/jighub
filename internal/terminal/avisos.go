package terminal

// Lo demás que se hace con un aviso propio (PUT /api/v1/user/notifications/{id}, …/bulk y …/done-all): lo mismo que «Avisos».

import (
	"maps"
	"net/http"
	"strings"
	"time"
)

// avisoCambia manda un cambio sobre un aviso y enseña cómo quedó.
func (p *peticion) avisoCambia(cambio map[string]any, dicho func(estado string, guardado bool, hasta *time.Time) string) error {
	if strings.Contains(p.args[0], ",") {
		return p.avisoLote(cambio)
	}
	id, err := p.idArg(0)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPut, "/api/v1/user/notifications/"+id, nil, cambio, func(r struct {
		State        string     `json:"state"`
		Saved        bool       `json:"saved"`
		SnoozedUntil *time.Time `json:"snoozed_until"`
	}) {
		p.di("Aviso %s: %s.", id, dicho(linea(r.State), r.Saved, r.SnoozedUntil))
	})
}

// avisoLote hace el mismo cambio en varios avisos («12,15,18»): POST /user/notifications/bulk.
func (p *peticion) avisoLote(cambio map[string]any) error {
	var ids []string
	for _, id := range strings.Split(p.args[0], ",") {
		if id = strings.TrimSpace(id); id == "" {
			continue
		}
		if !reID.MatchString(id) {
			return uso("Los avisos se escriben separados por comas: 12,15,18.")
		}
		ids = append(ids, id)
	}
	if len(ids) == 0 || len(ids) > 100 {
		return uso("Van de 1 a 100 avisos.")
	}
	cuerpo := map[string]any{"ids": ids}
	maps.Copy(cuerpo, cambio)
	return enBloque(p, http.MethodPost, "/api/v1/user/notifications/bulk", nil, cuerpo, func(r struct {
		Done []struct {
			ID string `json:"id"`
		} `json:"done"`
		Failed []struct {
			ID      string `json:"id"`
			Message string `json:"message"`
		} `json:"failed"`
	}) {
		p.di("Avisos cambiados: %d de %d.", len(r.Done), len(r.Done)+len(r.Failed))
		for _, f := range r.Failed {
			p.di("Falló %s: %s", linea(f.ID), linea(f.Message))
		}
	})
}

func (p *peticion) avisoNoLeido() error {
	return p.avisoCambia(map[string]any{"state": "nueva"}, func(estado string, _ bool, _ *time.Time) string { return estado })
}

func (p *peticion) avisoGuardar() error {
	return p.avisoCambia(map[string]any{"saved": true}, func(_ string, guardado bool, _ *time.Time) string {
		if !guardado {
			return p.tr("no se guardó; los hechos y los resúmenes no se guardan")
		}
		return "guardado"
	})
}

func (p *peticion) avisoSoltar() error {
	return p.avisoCambia(map[string]any{"saved": false}, func(string, bool, *time.Time) string { return p.tr("quitado de guardados") })
}

func (p *peticion) avisoPosponer() error {
	cuando := strings.TrimSpace(p.valores["hasta"])
	if cuando == "" {
		return uso("Falta --hasta: 1h, manana, semana o una fecha RFC 3339.")
	}
	return p.avisoCambia(map[string]any{"snooze": cuando}, func(_ string, _ bool, hasta *time.Time) string {
		if hasta == nil {
			return p.tr("no se pospuso; los hechos y los resúmenes no se posponen")
		}
		return "pospuesto hasta " + fecha(*hasta)
	})
}

func (p *peticion) avisoDespertar() error {
	return p.avisoCambia(map[string]any{"snooze": ""}, func(string, bool, *time.Time) string { return "despierto" })
}

// avisoSilenciar deja de avisar de la conversación del aviso (issue, propuesta o discusión); con --quitar, vuelve.
func (p *peticion) avisoSilenciar() error {
	silenciar := !p.marcas["quitar"]
	return p.avisoCambia(map[string]any{"mute": silenciar}, func(string, bool, *time.Time) string {
		if silenciar {
			return p.tr("silenciada su conversación; las menciones directas te siguen llegando")
		}
		return p.tr("su conversación ya no está silenciada")
	})
}

func (p *peticion) avisosTodoHecho() error {
	cuerpo := map[string]any{}
	if v := p.valores["tipo"]; v != "" {
		cuerpo["type"] = v
	}
	if v := p.valores["proyecto"]; v != "" {
		if !reProyecto.MatchString(v) {
			return uso("--proyecto se escribe organización/proyecto.")
		}
		cuerpo["project"] = v
	}
	if p.marcas["simular"] {
		cuerpo["dry_run"] = true
	}
	return hecho(p, http.MethodPost, "/api/v1/user/notifications/done-all", nil, cuerpo, func(r struct {
		Done   int  `json:"done"`
		DryRun bool `json:"dry_run"`
	}) {
		if r.DryRun {
			p.di("Simulacro: no se cerró ninguno. Se marcarían como hechos: %d.", r.Done)
			return
		}
		p.di("Avisos marcados como hechos: %d.", r.Done)
	})
}
