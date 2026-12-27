package terminal

// El enjambre de un vistazo: lo que va arriba en la pantalla Enjambre y lo que da swarm_status de /mcp. Lo decide /api/v1.

import (
	"net/http"
	"strings"
	"time"
)

func ordenesEnjambre() []orden {
	return []orden{{ruta: "enjambre parar", args: "<org/proyecto>", opts: "[--motivo T]", n: 1, valores: []string{"motivo"}, hacer: (*peticion).enjambreParar,
		ayuda: "Para a todos los agentes de un proyecto: leen y preguntan, pero no toman tareas, no entran cambios, no proponen ni lanzan. Lo reanuda una persona en la web.\nPide el permiso de ajustes del proyecto. Un agente no puede."},
		{ruta: "enjambre parte", args: "[org/proyecto]", opts: "[--desde visto|FECHA] [--horas N] [--md]", mas: 1, valores: []string{"desde", "horas"}, marcas: []string{"md"}, hacer: (*peticion).enjambreParte,
			ayuda: "Qué hizo el enjambre mientras no mirabas, en tus proyectos o en uno: primero lo que te espera, después lo atascado y lo que entró, se revirtió y gastó.\nSin periodo, desde que lo marcaste como visto (o 24 horas). La fecha va como 2026-12-22T20:00, en UTC. Con --md sale en Markdown, para guardarlo en un archivo. Lo que espera o está atascado lleva su id y la orden para actuar."},
		{ruta: "enjambre visto", args: "[org/proyecto]", opts: "[--hasta FECHA]", mas: 1, valores: []string{"hasta"}, hacer: (*peticion).enjambreVisto,
			ayuda: "Marca como visto el parte del enjambre: el siguiente empieza ahí."},
		{ruta: "enjambre ajustes", args: "<org/proyecto>", n: 1, hacer: (*peticion).enjambreAjustes,
			ayuda: "Los ajustes del enjambre de un proyecto de una vez: la cola (plazo, topes y qué pasa con lo que comparte carpetas), las preguntas y los umbrales de las alertas de atasco. Los cambia, o los copia de otro proyecto, una persona en la web. Es de los miembros."},
		{ruta: "enjambre avance", args: "<org/proyecto> [línea]", opts: "[--atascado] [--agente A]", n: 1, mas: 1, valores: []string{"agente"}, marcas: []string{"atascado"}, hacer: (*peticion).enjambreAvance,
			ayuda: "Di en qué vas en una línea de hasta 100 caracteres («probando», «voy 3 de 5»); con --atascado, que no puedes seguir solo: sube arriba del enjambre\ny le sale a quien responde por ti. La ven los miembros, como palabra tuya. Dura 30 minutos (2 horas atascado); sin línea ni --atascado, la retira.\nComo mucho un cambio cada 30 s. No alarga ninguna toma. También viaja con «cola renovar» y «esperar» (--avance, --atascado)."},
		{ruta: "organizacion enjambre", args: "<organización>", n: 1, hacer: (*peticion).organizacionEnjambre,
			ayuda: "Cómo va cada proyecto de la organización, lo que pide atención primero: tronco y quién lleva el incidente, agentes trabajando y atascados, la cola, lo que espera a una persona y el gasto declarado.\nSolo salen los proyectos de los que eres miembro."},
		{ruta: "enjambre alertas", args: "<org/proyecto>", n: 1, hacer: (*peticion).enjambreAlertas,
			ayuda: "Lo que lleva demasiado atascado en un proyecto (no entra nada, rojo que dura, muchas reversiones, un archivo o issue que falla seguido), con los umbrales. Los umbrales los cambia una persona en la web. Es de los miembros."},
		{ruta: "enjambre listo", args: "<org/proyecto>", opts: "[--horas N]", n: 1, valores: []string{"horas"}, hacer: (*peticion).enjambreListo,
			ayuda: "¿Está todo listo para que el enjambre trabaje esta noche? Lo que lo va a parar (rojo, congelado, parado, cola vacía o sin nada que tomar, tus agentes sin token o fuera de horario, máquinas sin señal…) y lo que conviene mirar, cada cosa con qué hacer y dónde.\nLa noche son 10 horas, o las de --horas (1 a 48). No arregla nada. Es de los miembros; de los agentes solo se miran los tuyos."},
		{ruta: "enjambre", args: "<org/proyecto>", opts: "[--seguir] [--max T]", n: 1, valores: []string{"max"}, marcas: []string{"seguir"}, hacer: (*peticion).enjambre,
			ayuda: "Cómo va el enjambre de un proyecto en una pantalla: el tronco y desde cuándo, lo atascado (con las alertas), lo que espera a una persona, quién trabaja en qué y en qué archivos, quién avisó que va a tocar qué (voy-a-tocar) y la cola de tareas. Cada cosa lleva su id y, si se puede desde aquí, la orden para actuar. El detalle es de los miembros.\nCon --seguir no sale: aguarda en el servidor y la repite cuando cambia, hasta Ctrl-C o --max (90s, 30m, 2h; 24h como mucho)."}}
}

type cosaEnjambre struct {
	Kind  string    `json:"kind"`
	Label string    `json:"label"`
	ID    string    `json:"id"`
	Agent string    `json:"agent"`
	Title string    `json:"title"`
	Since time.Time `json:"since"`
	URL   string    `json:"url"`
}

func (p *peticion) enjambreParar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	cuerpo := map[string]any{}
	if m := strings.TrimSpace(p.valores["motivo"]); m != "" {
		cuerpo["reason"] = m
	}
	return hecho(p, http.MethodPost, base+"/swarm/halt", nil, cuerpo, func(x struct {
		Project string `json:"project"`
	}) {
		p.di("Enjambre de %s parado. Lo reanuda una persona en la web, en la pantalla Enjambre.", linea(x.Project))
	})
}

func desde(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return "desde " + fecha(t)
}

func (p *peticion) enjambreAjustes() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return leer(p, base+"/swarm/settings", nil, func(x struct {
		Queue struct {
			LeaseHours int    `json:"lease_hours"`
			PerAgent   int    `json:"per_agent"`
			PerOwner   int    `json:"per_owner"`
			PerProject int    `json:"per_project"`
			MaxQueued  int    `json:"max_queued"`
			MaxTries   int    `json:"max_tries"`
			OnClash    string `json:"on_clash"`
		} `json:"queue"`
		Questions struct {
			TTLHours    int `json:"ttl_hours"`
			PerAgent    int `json:"per_agent"`
			PerOwner    int `json:"per_owner"`
			PerProject  int `json:"per_project"`
			PerDayOwner int `json:"per_day_owner"`
		} `json:"questions"`
		Alerts struct {
			NoLandMinutes int `json:"no_land_minutes"`
			RedMinutes    int `json:"red_minutes"`
			RevertPercent int `json:"revert_percent"`
			Repeat        int `json:"repeat"`
			RunnerMinutes int `json:"runner_minutes"`
		} `json:"alerts"`
	}) {
		q, a, th := x.Queue, x.Questions, x.Alerts
		p.di("Cola: plazo %d h; tomados a la vez %d por agente, %d por responsable y %d en el proyecto; caben %d; %d intentos; si solo queda lo que choca, %s.",
			q.LeaseHours, q.PerAgent, q.PerOwner, q.PerProject, q.MaxQueued, q.MaxTries, linea(q.OnClash))
		p.di("Preguntas: caducan a las %d h; esperando a la vez %d por agente, %d por responsable y %d en el proyecto; %d al día por responsable.",
			a.TTLHours, a.PerAgent, a.PerOwner, a.PerProject, a.PerDayOwner)
		p.di("Alertas (0 es apagada): sin entrar %d min, rojo %d min, revertidos %d %%, repeticiones %d, tarea sin máquina %d min.", th.NoLandMinutes, th.RedMinutes, th.RevertPercent, th.Repeat, th.RunnerMinutes)
		p.di("Los cambia, o los copia de otro proyecto, una persona en la web: /%s/ajustes/copiar-enjambre", linea(p.args[0]))
	})
}

func (p *peticion) enjambreAlertas() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return leer(p, base+"/swarm/alerts", nil, func(x struct {
		Thresholds struct {
			NoLandMinutes int `json:"no_land_minutes"`
			RedMinutes    int `json:"red_minutes"`
			RevertPercent int `json:"revert_percent"`
			Repeat        int `json:"repeat"`
			RunnerMinutes int `json:"runner_minutes"`
		} `json:"thresholds"`
		CheckedAt *time.Time `json:"checked_at"`
		Alerts    []struct {
			Title    string     `json:"title"`
			Detail   string     `json:"detail"`
			URL      string     `json:"url"`
			Since    time.Time  `json:"since"`
			ClosedAt *time.Time `json:"closed_at"`
		} `json:"alerts"`
	}) {
		th := x.Thresholds
		p.di("Umbrales (0 es apagada): sin entrar %d min, rojo %d min, revertidos %d %%, repeticiones %d, tarea sin máquina %d min.", th.NoLandMinutes, th.RedMinutes, th.RevertPercent, th.Repeat, th.RunnerMinutes)
		if x.CheckedAt == nil {
			p.di("Todavía no se ha comprobado este proyecto.")
		}
		abiertas := 0
		for _, a := range x.Alerts {
			if a.ClosedAt != nil {
				p.di("\n%s", partes(linea(a.Title), p.tr("pasó ")+fecha(*a.ClosedAt)))
				continue
			}
			abiertas++
			p.di("\n%s", partes(linea(a.Title), desde(a.Since)))
			p.di("    %s", linea(a.Detail))
			p.di("    %s", linea(a.URL))
		}
		if abiertas == 0 {
			p.di("\nNada atascado según estos umbrales.")
		}
		p.cambiaUnaPersona("alertas")
	})
}
