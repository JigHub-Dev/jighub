package terminal

// La situación de la cuenta en un proyecto: sus sanciones y el bloqueo de la organización. Solo se lee. Todo lo decide /api/v1.

import "time"

type situacionJSON struct {
	Steps []struct {
		Label string `json:"label"`
	} `json:"conduct_steps"`
	Conduct   string `json:"conduct_note"`
	Sanctions []struct {
		Step      string     `json:"step"`
		Note      string     `json:"note"`
		By        string     `json:"by"`
		At        time.Time  `json:"at"`
		ExpiresAt *time.Time `json:"expires_at"`
		State     string     `json:"state"`
		Lifted    string     `json:"lift_reason"`
		CanAppeal bool       `json:"can_appeal"`
		Appeal    *struct {
			State    string `json:"state"`
			Response string `json:"response"`
		} `json:"appeal"`
	} `json:"sanctions"`
	OrgBlock *struct {
		Reason string    `json:"reason"`
		By     string    `json:"by"`
		At     time.Time `json:"at"`
	} `json:"org_block"`
	URL string `json:"url"`
}

func (p *peticion) moderarSituacion() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return leer(p, base+"/my-standing", nil, func(v situacionJSON) {
		if len(v.Sanctions) == 0 && v.OrgBlock == nil {
			p.di("No tienes sanciones ni bloqueos aquí.")
		}
		if b := v.OrgBlock; b != nil {
			p.di("La organización te bloqueó el %s: %s", b.At.UTC().Format("2006-01-02"), linea(b.Reason))
		}
		pasos := map[string]string{"warning": "aviso", "limit": p.tr("límite"), "block": "bloqueo"}
		estados := map[string]string{"active": "vigente", "warning": p.tr("no corta nada"), "expired": "vencida", "lifted": "levantada"}
		apelaciones := map[string]string{"open": "pendiente", "accepted": "aceptada", "rejected": "rechazada"}
		apelable := false
		for _, x := range v.Sanctions {
			hasta := ""
			if x.ExpiresAt != nil {
				hasta = "hasta " + x.ExpiresAt.UTC().Format("2006-01-02 15:04")
			}
			p.di("%s", partes(x.At.UTC().Format("2006-01-02"), pasos[x.Step], estados[x.State], hasta, linea(x.By)))
			if x.Note != "" {
				p.di("  nota: %s", linea(x.Note))
			}
			if x.Lifted != "" {
				p.di("  se levantó: %s", linea(x.Lifted))
			}
			if a := x.Appeal; a != nil {
				p.di("  apelación %s %s", apelaciones[a.State], linea(a.Response))
			}
			apelable = apelable || x.CanAppeal
		}
		if v.Conduct != "" {
			p.di("Cómo aplica su código de conducta: %s", linea(v.Conduct))
		}
		if apelable || len(v.Sanctions) > 0 {
			p.di("Apelar lo hace una persona: %s", linea(v.URL))
		}
	})
}
