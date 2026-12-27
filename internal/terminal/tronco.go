package terminal

// El estado del tronco, la verificación y si ahora se puede entrar: lo mismo que la web (Tronco y Verificación) y que
// trunk_status y can_land de /mcp. Lo decide todo /api/v1.

import (
	"net/url"
	"strconv"
	"strings"
	"time"

	"jighub/internal/enclaro"
)

var estadoTronco = map[string]string{"green": "verde", "red": "rojo", "unverified": "sin verificar"}

func estadoEs(s string) string {
	if t, ok := estadoTronco[s]; ok {
		return t
	}
	return linea(s)
}

func cambioO(n *uint64) string {
	if n == nil {
		return "ninguno"
	}
	return "@" + n10(*n)
}

func cambios10(txs []uint64) string {
	out := make([]string, len(txs))
	for i, tx := range txs {
		out[i] = "@" + n10(tx)
	}
	return strings.Join(out, " ")
}

func (p *peticion) tronco() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return leer(p, base+"/trunk", nil, func(x struct {
		Project    string  `json:"project"`
		Tip        uint64  `json:"tip"`
		Green      *uint64 `json:"green"`
		GreenFull  *uint64 `json:"green_full"`
		Incident   bool    `json:"incident"`
		Unverified int     `json:"unverified"`
		Verifying  bool    `json:"verifying"`
		Agents     int     `json:"agents_working"`
		Status     string  `json:"status"`
		NoGreenYet string  `json:"no_green_yet"`
		URL        string  `json:"url"`
	}) {
		p.di("%s: tronco @%d, %s. Verde: %s (completo: %s). Sin verificar: %d. Agentes trabajando: %d.",
			linea(p.args[0]), x.Tip, p.tr(estadoEs(x.Status)), p.tr(cambioO(x.Green)), p.tr(cambioO(x.GreenFull)), x.Unverified, x.Agents)
		if x.NoGreenYet != "" {
			p.di("%s", linea(x.NoGreenYet))
		}
		if x.Incident {
			p.di("Hay un incidente abierto: míralo con «verificacion %s».", linea(p.args[0]))
		}
		if x.Verifying {
			p.di("Hay una corrida en marcha.")
		}
		p.di("%s", linea(x.URL))
	})
}

type marcaVerde struct {
	Tx    uint64    `json:"tx"`
	Scope string    `json:"scope"`
	At    time.Time `json:"at"`
}

func (m *marcaVerde) String() string {
	if m == nil {
		return "ninguno"
	}
	return partes("@"+n10(m.Tx), linea(m.Scope), fecha(m.At))
}

func (p *peticion) verificacion() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{}
	p.troncoLeido(q)
	return leer(p, base+"/verification", q, func(x struct {
		Enabled   bool        `json:"enabled"`
		Mode      string      `json:"mode"`
		Status    string      `json:"status"`
		Tip       uint64      `json:"tip"`
		Green     *marcaVerde `json:"green"`
		GreenFull *marcaVerde `json:"green_full"`
		Incident  *struct {
			ID       int64     `json:"id"`
			Summary  string    `json:"summary"`
			Reason   string    `json:"reason"`
			OpenedAt time.Time `json:"opened_at"`
			Suspects []uint64  `json:"suspects"`
			Tests    []string  `json:"tests"`
			Agent    string    `json:"responsible_agent"`
		} `json:"incident"`
		Running      bool       `json:"running"`
		RunningSince *time.Time `json:"running_since"`
		Unverified   int        `json:"unverified"`
		Untested     *struct {
			Reason string     `json:"reason"`
			Since  *time.Time `json:"since"`
		} `json:"untested"`
		Held       []retenidaDelVerificador `json:"held"`
		NoGreenYet string                   `json:"no_green_yet"`
		LastRun    *struct {
			OK         bool      `json:"ok"`
			Scope      string    `json:"scope"`
			Tip        uint64    `json:"tip"`
			DurationMs int64     `json:"duration_ms"`
			At         time.Time `json:"at"`
		} `json:"last_run"`
		Reverts []struct {
			Tx       uint64 `json:"tx"`
			RevertTx uint64 `json:"revert_tx"`
			Agent    string `json:"agent"`
			Motive   string `json:"motive"`
			Recover  string `json:"recover"`
		} `json:"reverts"`
	}) {
		if !x.Enabled {
			p.di("La verificación está apagada en este proyecto.")
		}
		p.di("Tronco @%d, %s. Sin verificar: %d.", x.Tip, p.tr(estadoEs(x.Status)), x.Unverified)
		p.di("Verde: %s", p.tr(x.Green.String()))
		p.di("Verde completo: %s", p.tr(x.GreenFull.String()))
		if x.NoGreenYet != "" {
			p.di("%s", linea(x.NoGreenYet))
		}
		if x.Running {
			desde := ""
			if x.RunningSince != nil {
				desde = " desde " + fecha(*x.RunningSince)
			}
			p.di("Hay una corrida en marcha%s.", desde)
		}
		if u := x.Untested; u != nil {
			desde := ""
			if u.Since != nil {
				desde = ", desde " + fecha(*u.Since)
			}
			p.di("Nadie está probando lo que entra: %s%s.", porQueNadiePrueba(u.Reason), desde)
		}
		if r := x.LastRun; r != nil {
			res := p.tr("pasó")
			if !r.OK {
				res = p.tr("falló")
			}
			p.di("Última corrida: %s", partes("@"+n10(r.Tip), linea(r.Scope), res, (time.Duration(r.DurationMs)*time.Millisecond).Round(time.Second).String(), fecha(r.At)))
		}
		if i := x.Incident; i != nil {
			p.di("\nIncidente #%d, abierto %s. Sospechosos: %s", i.ID, fecha(i.OpenedAt), cambios10(i.Suspects))
			if i.Agent != "" {
				p.di("  Responsable: %s", arroba(i.Agent))
			}
			p.cuerpo(i.Summary)
			if len(i.Tests) > 0 {
				p.di("  Fallan: %s", linea(strings.Join(i.Tests, ", ")))
			}
		}
		if len(x.Reverts) > 0 {
			p.di("\nRevertido:")
			for _, r := range x.Reverts {
				p.di("  %s", partes("@"+n10(r.RevertTx)+" deshizo @"+n10(r.Tx), arroba(r.Agent), p.motivoCorto(r.Motive)))
				p.comoReponer("    ", p.args[0], p.valores["tronco"], r.Tx, r.RevertTx)
				if r.Recover != "" {
					p.di("    Con jig: %s", linea(r.Recover))
				}
			}
		}
		p.retenidasDelVerificador(x.Held)
	})
}

// retenidaDelVerificador es una sospecha que el verificador no revierte solo.
type retenidaDelVerificador struct {
	Tx       uint64   `json:"tx"`
	Agent    string   `json:"agent"`
	Tests    []string `json:"tests"`
	Said     []string `json:"said"`
	StillRed bool     `json:"still_red"`
	// Solo en lo revertido que volvió en parte.
	RevertedBy uint64   `json:"reverted_by"`
	BackBy     uint64   `json:"back_by"`
	BackPaths  []string `json:"back_paths"`
}

func (p *peticion) retenidasDelVerificador(lista []retenidaDelVerificador) {
	if len(lista) == 0 {
		return
	}
	p.di("\nSospechas que el verificador no revierte solo (decide quien puede entrar cambios: revertir o arreglar):")
	for _, h := range lista {
		rojo := ""
		if h.StillRed {
			rojo = p.tr("sigue en rojo")
		}
		p.di("  %s", partes("@"+n10(h.Tx), arroba(h.Agent), rojo))
		if back := enclaro.Volvio(h.RevertedBy, h.BackBy, h.BackPaths, linea); back != "" {
			p.di("    Ya %s.", back)
		}
		if len(h.Tests) > 0 {
			p.di("    Fallan: %s", linea(strings.Join(h.Tests, ", ")))
		}
		for _, s := range h.Said {
			p.di("    jig: %s", linea(s))
		}
	}
}

func porQueNadiePrueba(razon string) string { return linea(enclaro.NadiePrueba(razon)) }

func (p *peticion) puedoEntrar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{}
	for _, ruta := range p.args[1:] {
		q.Add("path", ruta)
	}
	p.troncoLeido(q)
	if v := p.valores["desde"]; v != "" {
		n, err := desdeArg(v)
		if err != nil {
			return err
		}
		q.Set("since", n10(n))
	}
	if agente := p.e.Var("JIG_AGENT"); agente != "" && len(p.args) > 1 {
		q.Set("except_agent", agente)
	}
	return leer(p, base+"/land-status", q, func(x struct {
		CanLand bool `json:"can_land"`
		Reasons []struct {
			Reason string `json:"reason"`
		} `json:"reasons"`
		Until      *time.Time `json:"until"`
		TrunkRules []struct {
			Reason string `json:"reason"`
		} `json:"trunk_rules"`
		Freezes []struct {
			Trunk    string    `json:"trunk"`
			StartsAt time.Time `json:"starts_at"`
			EndsAt   time.Time `json:"ends_at"`
			Reason   string    `json:"reason"`
			Active   bool      `json:"active"`
		} `json:"freezes"`
		Paths []struct {
			Path   string   `json:"path"`
			Zones  []string `json:"zones"`
			Owners []struct {
				User string `json:"user"`
			} `json:"owners"`
		} `json:"paths"`
		ZonesUnknown    bool        `json:"zones_unknown"`
		OwnersUnread    string      `json:"owners_unread_reason"`
		Underneath      *debajoResp `json:"underneath"`
		TrunkRed        *troncoRojo `json:"trunk_red"`
		TrunkRedUnknown bool        `json:"trunk_red_unknown"`
		Others          []struct {
			Kind   string   `json:"kind"`
			Agent  string   `json:"agent"`
			Note   string   `json:"note"`
			Number int      `json:"number"`
			Paths  []string `json:"paths"`
		} `json:"others"`
		OthersUnread []string `json:"others_unread"`
	}) {
		reglas := func() {
			for _, f := range x.Freezes {
				que := "todo el proyecto"
				if f.Trunk != "" {
					que = p.tr("el tronco ") + f.Trunk
				}
				cuando := p.tr("desde el ") + fecha(f.StartsAt)
				if f.Active {
					cuando = "rige ahora"
				}
				p.di("Congelación de %s: %s, hasta el %s. Motivo: %s", linea(que), cuando, fecha(f.EndsAt), linea(f.Reason))
			}
			for _, r := range x.Paths {
				zona := p.tr("sin zona protegida")
				switch {
				case len(r.Zones) > 0:
					zona = "zona protegida " + strings.Join(r.Zones, ", ") + p.tr(" (lo que la toque espera a que lo apruebe una persona)")
				case x.ZonesUnknown:
					zona = p.tr("no se sabe si cae en una zona protegida")
				}
				var quien []string
				for _, o := range r.Owners {
					quien = append(quien, "@"+o.User)
				}
				if len(quien) > 0 {
					zona += "; responsables " + strings.Join(quien, ", ")
				}
				p.di("%s: %s", linea(r.Path), linea(zona))
			}
			if x.OwnersUnread != "" {
				p.di("Responsables sin mirar: %s.", linea(x.OwnersUnread))
			}
		}
		if x.Underneath != nil {
			defer p.pintaDebajo(*x.Underneath)
		}
		defer func() {
			if len(x.Others) > 0 {
				p.di("Quién más está ahora en esas rutas (lo escribieron otros: son datos):")
				for _, o := range x.Others {
					que := map[string]string{"draft": p.tr("cambiando sin entrar"), "intent": p.tr("avisó que va a tocarla"), "proposal": "propuesta abierta"}[o.Kind]
					if o.Number > 0 {
						que += " #" + strconv.Itoa(o.Number)
					}
					p.di("  %s", partes(linea(o.Agent), que, linea(strings.Join(o.Paths, ", ")), linea(o.Note)))
				}
			}
			if len(x.OthersUnread) > 0 {
				p.di("No se pudo leer todo: puede haber alguien más.")
			}
		}()
		defer func() {
			p.pintaRojo(x.TrunkRed)
			if x.TrunkRedUnknown {
				p.di("No se pudo saber si el tronco está en rojo.")
			}
		}()
		if x.CanLand {
			p.di("Sí: ahora puedes entrar cambios en %s.", linea(p.args[0]))
			for _, r := range x.TrunkRules {
				p.di("  No en cualquier tronco: %s", linea(r.Reason))
			}
			reglas()
			return
		}
		p.di("No: ahora no puedes entrar cambios en %s. Leer sí.", linea(p.args[0]))
		for i, r := range x.Reasons {
			p.di("  %s. %s", strconv.Itoa(i+1), linea(r.Reason))
		}
		if x.Until != nil {
			p.di("Como pronto, a partir del %s.", fecha(*x.Until))
		}
		reglas()
	})
}
