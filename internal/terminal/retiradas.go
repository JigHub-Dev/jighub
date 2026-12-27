package terminal

// Lo oculto o retirado de la cuenta y en qué quedó lo que reportó. Solo se lee: apelar es de personas y va por la web. Todo lo
// decide /api/v1.

import "time"

type retiradaJSON struct {
	Kind      string    `json:"kind"`
	Target    string    `json:"target"`
	Project   string    `json:"project"`
	Subject   string    `json:"subject"`
	Reason    string    `json:"reason"`
	State     string    `json:"state"`
	CreatedAt time.Time `json:"created_at"`
	Response  string    `json:"response"`
	URL       string    `json:"url"`
}

type reportePropioJSON struct {
	Kind      string    `json:"kind"`
	URL       string    `json:"url"`
	Reason    string    `json:"reason"`
	State     string    `json:"state"`
	CreatedAt time.Time `json:"created_at"`
}

func (p *peticion) moderarRetiradas() error {
	return leer(p, "/api/v1/user/takedowns", nil, func(list []retiradaJSON) {
		if len(list) == 0 {
			p.di("No hay nada tuyo oculto ni retirado.")
			return
		}
		estados := map[string]string{"hidden": "oculto", "appealed": p.tr("apelación pendiente"), "upheld": "se mantiene", "restored": "restaurado"}
		for _, x := range list {
			p.di("%s %s  %s %s  %s, %s", linea(x.Kind), linea(x.Target), linea(x.Project), linea(x.Subject), estados[x.State], x.CreatedAt.UTC().Format("2006-01-02"))
			if x.Reason != "" {
				p.di("  motivo: %s", linea(x.Reason))
			}
			if x.Response != "" {
				p.di("  respuesta: %s", linea(x.Response))
			}
		}
		p.di("Apelar lo hace una persona: %s", linea(list[0].URL))
	})
}

func (p *peticion) moderarReportes() error {
	return leer(p, "/api/v1/user/reports", nil, func(list []reportePropioJSON) {
		if len(list) == 0 {
			p.di("No has reportado nada.")
		}
		estados := map[string]string{"open": "sin revisar", "actioned": p.tr("se actuó"), "dismissed": p.tr("no se actuó")}
		for _, x := range list {
			p.di("%s %s  %s: %s, %s", linea(x.Kind), linea(x.URL), linea(x.Reason), estados[x.State], x.CreatedAt.UTC().Format("2006-01-02"))
		}
	})
}
