package terminal

// Entornos y despliegues: lo mismo que la pestaña Entornos y las herramientas de /mcp. El visto bueno y configurar entornos son
// de personas y no tienen orden. Lo decide todo /api/v1.

import (
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

func ordenesDespliegues() []orden {
	return []orden{
		{ruta: "entornos", args: "<org/proyecto>", opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).entornos,
			ayuda: "Los entornos: qué @N hay en cada uno, cuánto le falta y qué pedidos hay abiertos."},
		{ruta: "org entornos", args: "<organización>", opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).orgEntornos,
			ayuda: "Qué @N hay en cada entorno de los proyectos de la organización."},
		{ruta: "entorno comprobar", args: "<org/proyecto> <entorno> <@N|versión>", n: 3, hacer: (*peticion).entornoComprobar,
			ayuda: "Sin apuntar nada: si ese pedido se admitiría y qué le faltaría para empezar."},
		{ruta: "entorno pendiente", args: "<org/proyecto> <entorno>", opts: "[--desde @N] [--hasta @N] [--despliegue ID]", n: 2, valores: []string{"desde", "hasta", "despliegue"}, hacer: (*peticion).entornoPendiente,
			ayuda: "Qué sale al subir un entorno: de lo que tiene (o --desde) a la punta del tronco (o --hasta). Con --despliegue, lo que subió con él."},
		{ruta: "entorno metricas", args: "<org/proyecto> <entorno>", opts: "[--dias N]", n: 2, valores: []string{"dias"}, hacer: (*peticion).entornoMetricas,
			ayuda: "Despliegues por semana, cuánto tarda un cambio en llegar y cuántos salen mal (30 días si no se dice)."},
		{ruta: "entorno bloquear", args: "<org/proyecto> <entorno>", opts: "--motivo T", n: 2, valores: []string{"motivo"}, hacer: (*peticion).entornoBloquear,
			ayuda: "Que no empiece ningún despliegue en ese entorno, salvo la vuelta atrás."},
		{ruta: "entorno desbloquear", args: "<org/proyecto> <entorno>", n: 2, hacer: (*peticion).entornoDesbloquear,
			ayuda: "Quita el bloqueo (con token, solo el que pusiste tú)."},
		{ruta: "entorno volver", args: "<org/proyecto> <entorno>", n: 2, hacer: (*peticion).entornoVolver,
			ayuda: "Pide la vuelta atrás: apunta un pedido del @N correcto anterior. Lo aplica quien despliega."},
		{ruta: "despliegues", args: "<org/proyecto>", opts: "[--entorno E] " + optPagina, n: 1, valores: append([]string{"entorno"}, paginadas...), hacer: (*peticion).despliegues,
			ayuda: "El historial de despliegues, del más nuevo al más viejo."},
		{ruta: "despliegue aprobaciones", args: "<org/proyecto>", opts: "[--entorno E] [--csv] " + optPagina, n: 1, valores: append([]string{"entorno"}, paginadas...), marcas: []string{"csv"}, hacer: (*peticion).despliegueAprobaciones,
			ayuda: "Quién dio o negó el visto bueno a cada despliegue, quién saltó una espera y qué caducó. Con --csv sale la tabla entera."},
		{ruta: "despliegue ver", args: "<org/proyecto> <id>", n: 2, hacer: (*peticion).despliegueVer,
			ayuda: "Un despliegue con su estado y sus cambios de estado."},
		{ruta: "despliegue anotar", args: "<org/proyecto> <entorno> <@N|versión>", opts: "[--nota T] [--registro URL]", n: 3, valores: []string{"nota", "registro"}, hacer: (*peticion).despliegueAnotar,
			ayuda: "Apunta que se despliega @N, o una versión publicada por su etiqueta (o latest). Si el entorno pide visto bueno queda «pedido»: lo da una persona en la web."},
		{ruta: "despliegue estado", args: "<org/proyecto> <id> <en_curso|correcto|fallido|cancelado>", opts: "[--nota T] [--registro URL]", n: 3, valores: []string{"nota", "registro"}, hacer: (*peticion).despliegueEstado,
			ayuda: "Cuenta cómo va un despliegue o cómo terminó."},
	}
}

type despliegue struct {
	ID          string    `json:"id"`
	Environment string    `json:"environment"`
	Tx          uint64    `json:"tx"`
	State       string    `json:"state"`
	Rollback    bool      `json:"rollback"`
	LogURL      string    `json:"log_url"`
	Note        string    `json:"note"`
	OutcomeNote string    `json:"outcome_note"`
	RequestedBy string    `json:"requested_by"`
	Automatic   bool      `json:"automatic"`
	NoApprover  string    `json:"no_approver"`
	DecidedBy   string    `json:"decided_by"`
	CreatedAt   time.Time `json:"created_at"`
	URL         string    `json:"url"`
	Waiting     string    `json:"waiting"`
	SkippedBy   string    `json:"skipped_by"`
	Approvals   int       `json:"approvals"`
	Required    int       `json:"approvals_required"`
	Approvers   []string  `json:"approvers"`
	ExpiresAt   time.Time `json:"expires_at"`
	Retires     *struct {
		CurrentTx uint64   `json:"current_tx"`
		Total     int64    `json:"total"`
		Changes   []string `json:"changes"`
	} `json:"retires"`
	Events []struct {
		State string    `json:"state"`
		By    string    `json:"by"`
		Note  string    `json:"note"`
		At    time.Time `json:"at"`
	} `json:"events"`
}

func (d despliegue) String() string {
	vuelta := ""
	if d.Rollback {
		vuelta = "vuelta atrás"
	}
	return partes("@"+n10(d.Tx)+" en "+linea(d.Environment), enClaro(d.State), vuelta, arroba(d.RequestedBy), fecha(d.CreatedAt), linea(d.ID))
}

// retira dice qué quitaría del entorno un pedido anterior a lo puesto.
func (p *peticion) retira(d despliegue) {
	r := d.Retires
	if r == nil {
		return
	}
	p.di("Es anterior a lo puesto, @%d: lo decide una persona. Retiraría %d cambios.", r.CurrentTx, r.Total)
	for _, c := range r.Changes {
		p.di("  %s", linea(c))
	}
}

// decide dice quién puede decidir un pedido y cuándo caduca.
func (p *peticion) decide(d despliegue) {
	if d.State != "pedido" {
		return
	}
	if len(d.Approvers) > 0 {
		p.di("Dan el visto bueno: %s.", linea(strings.Join(d.Approvers, ", ")))
	}
	if !d.ExpiresAt.IsZero() {
		p.di("Si nadie decide, caduca: %s.", fecha(d.ExpiresAt))
	}
}

// entornoRuta es la ruta del entorno que nombra el argumento 1.
func (p *peticion) entornoRuta() (string, error) {
	base, err := p.proyecto(0)
	if err != nil {
		return "", err
	}
	nombre := strings.TrimSpace(p.args[1])
	if nombre == "" || nombre == "." || nombre == ".." {
		return "", uso("Falta el nombre del entorno.")
	}
	return base + "/environments/" + url.PathEscape(nombre), nil
}

func (p *peticion) entornos() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, base+"/environments", q, "No hay entornos.", func(e struct {
		Name          string            `json:"name"`
		URL           string            `json:"url"`
		NeedsApproval bool              `json:"needs_approval"`
		NoAuthors     bool              `json:"authors_cannot_approve"`
		PeopleOnly    bool              `json:"people_only"`
		Deployers     []string          `json:"deployers"`
		VerifiedOnly  bool              `json:"verified_only"`
		WaitMinutes   int               `json:"wait_minutes"`
		PreviousMin   int               `json:"previous_minutes"`
		AutoRollback  bool              `json:"auto_rollback"`
		Window        string            `json:"window"`
		RespectFreeze bool              `json:"respects_freeze"`
		Approvals     int               `json:"approvals_required"`
		ExpireHours   int               `json:"expire_hours"`
		OneAtATime    bool              `json:"one_at_a_time"`
		NeedsPrevious bool              `json:"requires_previous"`
		ReleasedOnly  bool              `json:"released_only"`
		Approvers     []string          `json:"approvers"`
		AutoRequest   string            `json:"auto_request"`
		Locked        bool              `json:"locked"`
		LockReason    string            `json:"lock_reason"`
		Variables     map[string]string `json:"variables"`
		RunTimeout    int               `json:"run_timeout_minutes"`
		Current       *despliegue       `json:"current"`
		BehindTip     int64             `json:"behind_tip"`
		Previous      string            `json:"previous"`
		BehindPrev    int64             `json:"behind_previous"`
		Open          []despliegue      `json:"open"`
		LastFailed    *despliegue       `json:"last_failed"`
		RollbackTx    uint64            `json:"rollback_tx"`
	}) {
		var reglas []string
		if e.Locked {
			reglas = append(reglas, "BLOQUEADO: "+linea(e.LockReason))
		}
		for _, nombre := range slices.Sorted(maps.Keys(e.Variables)) {
			reglas = append(reglas, linea(nombre)+"="+linea(e.Variables[nombre]))
		}
		if e.PeopleOnly {
			reglas = append(reglas, "solo despliegan "+linea(strings.Join(e.Deployers, ", ")))
		}
		if e.Approvals > 1 {
			reglas = append(reglas, "pide "+strconv.Itoa(e.Approvals)+" vistos buenos")
		} else if e.NeedsApproval {
			reglas = append(reglas, "pide visto bueno")
		}
		if e.NoAuthors {
			reglas = append(reglas, p.tr("no aprueba quien escribió lo que entra"))
		}
		if e.AutoRequest != "" {
			reglas = append(reglas, p.tr("pide solo («")+linea(e.AutoRequest)+"»)")
		}
		if len(e.Approvers) > 0 {
			reglas = append(reglas, p.tr("dan el visto bueno ")+linea(strings.Join(e.Approvers, ", ")))
		}
		if e.NeedsPrevious {
			reglas = append(reglas, p.tr("solo lo que ya está en el anterior"))
		}
		if e.ReleasedOnly {
			reglas = append(reglas, "solo versiones publicadas")
		}
		if e.OneAtATime {
			reglas = append(reglas, p.tr("uno a la vez"))
		}
		if e.RunTimeout > 0 {
			reglas = append(reglas, "falla solo tras "+strconv.Itoa(e.RunTimeout)+p.tr(" min en curso"))
		}
		if e.ExpireHours > 0 {
			reglas = append(reglas, p.tr("caduca sin decidir en ")+strconv.Itoa(e.ExpireHours)+" h")
		}
		if e.VerifiedOnly {
			reglas = append(reglas, "solo verificados")
		}
		if e.AutoRollback {
			reglas = append(reglas, p.tr("vuelve atrás solo si falla"))
		}
		if e.PreviousMin > 0 {
			reglas = append(reglas, "antes lleva "+strconv.Itoa(e.PreviousMin)+p.tr(" min en el entorno anterior"))
		}
		if e.WaitMinutes > 0 {
			reglas = append(reglas, "espera "+strconv.Itoa(e.WaitMinutes)+" min")
		}
		if e.Window != "" {
			reglas = append(reglas, "empieza solo "+linea(e.Window))
		}
		if e.RespectFreeze {
			reglas = append(reglas, p.tr("no empieza durante una congelación"))
		}
		p.di("%s", partes(linea(e.Name), linea(e.URL), strings.Join(reglas, ", ")))
		if e.Current == nil {
			p.di("  Nada desplegado. Cambios hasta la punta: %d.", e.BehindTip)
		} else {
			p.di("  %s", e.Current)
			p.di("  Faltan hasta la punta: %d.", e.BehindTip)
		}
		if e.Previous != "" {
			p.di("  Frente a %s le faltan: %d.", linea(e.Previous), e.BehindPrev)
		}
		if e.LastFailed != nil {
			p.di("  El último intento falló: %s", e.LastFailed)
		}
		if e.RollbackTx > 0 {
			p.di("  «jh entorno volver» pediría volver a @%d.", e.RollbackTx)
		}
		for _, d := range e.Open {
			p.di("  Abierto: %s", d)
			if d.Waiting != "" {
				p.di("    %s", linea(d.Waiting))
			}
		}
	})
}

func (p *peticion) entornoPendiente() error {
	ruta, err := p.entornoRuta()
	if err != nil {
		return err
	}
	q := url.Values{}
	if v := p.valores["desde"]; v != "" {
		q.Set("from", v)
	}
	if v := p.valores["hasta"]; v != "" {
		q.Set("to", v)
	}
	if v := p.valores["despliegue"]; v != "" {
		q.Set("deployment", v)
	}
	return leer(p, ruta+"/pending", q, func(x struct {
		Text string `json:"text"`
	}) {
		p.cuerpo(x.Text)
	})
}

// apuntado enseña un despliegue recién pedido o movido.
func (p *peticion) apuntado(d despliegue) {
	p.di("%s", d)
	if d.State == "pedido" {
		p.di("Espera el visto bueno de una persona, que se da en la web. No despliegues todavía.")
	}
	p.decide(d)
	p.retira(d)
	if d.Waiting != "" {
		p.di("%s No lo apliques todavía.", linea(d.Waiting))
	}
	p.di("%s", linea(d.URL))
}

func (p *peticion) entornoVolver() error {
	ruta, err := p.entornoRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta+"/rollback", nil, nil, p.apuntado)
}

func (p *peticion) despliegues() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	if v := p.valores["entorno"]; v != "" {
		q.Set("environment", v)
	}
	return lista(p, base+"/deployments", q, "No hay despliegues.", func(d despliegue) { p.di("%s", d) })
}

// despliegueRuta es la ruta del despliegue que nombra el argumento 1.
func (p *peticion) despliegueRuta() (string, error) {
	base, err := p.proyecto(0)
	if err != nil {
		return "", err
	}
	id, err := p.idArg(1)
	if err != nil {
		return "", err
	}
	return base + "/deployments/" + id, nil
}

func (p *peticion) despliegueVer() error {
	ruta, err := p.despliegueRuta()
	if err != nil {
		return err
	}
	return leer(p, ruta, nil, func(d despliegue) {
		p.di("%s", d)
		if d.State == "pedido" && d.Required > 1 {
			p.di("Vistos buenos: %d de %d.", d.Approvals, d.Required)
		}
		if d.DecidedBy != "" {
			p.di("Visto bueno o rechazo: %s", arroba(d.DecidedBy))
		}
		p.retira(d)
		p.decide(d)
		if d.Automatic && d.State == "pedido" {
			p.di("Lo pidió jighub solo: no puede aprobarlo quien escribió lo que entra ni quien responde del agente que lo escribió.")
		}
		if d.NoApprover != "" {
			p.di("%s", linea(d.NoApprover))
		}
		if d.Waiting != "" {
			p.di("%s", linea(d.Waiting))
		}
		if d.SkippedBy != "" {
			p.di("Saltó la espera: %s", arroba(d.SkippedBy))
		}
		if d.LogURL != "" {
			p.di("Registro: %s", linea(d.LogURL))
		}
		if d.Note != "" {
			p.di("Nota: %s", linea(d.Note))
		}
		if d.OutcomeNote != "" {
			p.di("Resultado: %s", linea(d.OutcomeNote))
		}
		for _, e := range d.Events {
			p.di("  %s", partes(fecha(e.At), p.enClaro(e.State), arroba(e.By), linea(e.Note)))
		}
		p.di("%s", linea(d.URL))
	})
}

func (p *peticion) despliegueAprobaciones() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	ruta := base + "/deployments/approvals"
	q := url.Values{}
	if !p.marcas["csv"] {
		if q, err = p.pagina(); err != nil {
			return err
		}
	}
	if v := p.valores["entorno"]; v != "" {
		q.Set("environment", v)
	}
	if p.marcas["csv"] {
		q.Set("format", "csv")
		return p.bajarCortable(ruta, q, p.tr("Son los más recientes: acota con --entorno, o recorre todo sin --csv con --cursor."))
	}
	return lista(p, ruta, q, "No hay ninguna decisión apuntada.", func(d struct {
		Deployment  string    `json:"deployment"`
		Environment string    `json:"environment"`
		Tx          uint64    `json:"tx"`
		Decision    string    `json:"decision"`
		By          string    `json:"by"`
		Note        string    `json:"note"`
		At          time.Time `json:"at"`
		RequestedBy string    `json:"requested_by"`
	}) {
		p.di("%s", partes(fecha(d.At), p.enClaro(d.Decision), arroba(d.By), "@"+n10(d.Tx)+p.tr(" en ")+linea(d.Environment), p.tr("pedido por ")+arroba(d.RequestedBy), linea(d.Note), linea(d.Deployment)))
	})
}

func (p *peticion) despliegueAnotar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	in := map[string]any{"environment": p.args[1], "note": p.valores["nota"], "log_url": p.valores["registro"]}
	if n, err := strconv.ParseUint(strings.TrimPrefix(p.args[2], "@"), 10, 64); err == nil {
		in["tx"] = n
	} else if v := strings.TrimSpace(p.args[2]); v != "" && !strings.HasPrefix(v, "@") {
		in["release"] = v
	} else {
		return uso("Di un @N o la etiqueta de una versión publicada.")
	}
	return hecho(p, http.MethodPost, base+"/deployments", nil, in, func(d despliegue) {
		p.apuntado(d)
		p.paraDeshacer("despliegue estado", p.args[0], d.ID, "cancelado")
	})
}

func (p *peticion) despliegueEstado() error {
	ruta, err := p.despliegueRuta()
	if err != nil {
		return err
	}
	in := map[string]any{"state": p.args[2], "note": p.valores["nota"], "log_url": p.valores["registro"]}
	return hecho(p, http.MethodPost, ruta+"/status", nil, in, func(d despliegue) {
		p.apuntado(d)
		if d.State == "fallido" && !d.Rollback {
			p.di("El entorno sigue contando con el último que acabó bien: si este intento lo dejó a medias, vuelve a anotar aquel @N («jh entorno volver» pide uno anterior a él). Si jighub pidió la vuelta solo, «jh entornos» la enseña como pedido abierto.")
		}
	})
}

func (p *peticion) entornoMetricas() error {
	base, err := p.proyecto(0)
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
	return leer(p, base+"/environments/"+url.PathEscape(p.args[1])+"/metrics", q, func(d struct {
		Days        int     `json:"days"`
		Deployments int     `json:"deployments"`
		PerWeek     float64 `json:"per_week"`
		Failed      int     `json:"failed"`
		Rollbacks   int     `json:"rollbacks"`
		FailureRate float64 `json:"failure_rate"`
		Changes     int     `json:"changes"`
		Lead        int64   `json:"lead_time_seconds"`
	}) {
		p.di("Últimos %d días: %d despliegues (%.1f por semana), %d fallidos, %d vueltas atrás (%.0f %% sale mal).", d.Days, d.Deployments, d.PerWeek, d.Failed, d.Rollbacks, d.FailureRate*100)
		if d.Changes > 0 {
			p.di("Del tronco al entorno: %.1f horas de mediana, con %d cambios.", float64(d.Lead)/3600, d.Changes)
		}
	})
}
