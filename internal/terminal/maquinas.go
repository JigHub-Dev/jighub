package terminal

import (
	"strings"
	"time"
)

// Las máquinas de un proyecto y su estado (GET …/machines). Por qué no arranca una ejecución lo dice «tarea ver».

func ordenesMaquinas() []orden {
	return []orden{
		{ruta: "maquinas", args: "<org/proyecto>", n: 1, hacer: (*peticion).maquinas,
			ayuda: "Las máquinas de un proyecto del que eres miembro: conectadas o no, última señal, etiquetas y si están ocupadas.\nPor qué no arranca una ejecución: tarea ver <org/proyecto> <id>. Registrar y autorizar máquinas es de personas, en la web."},
	}
}

type maquinasResp struct {
	Machines []struct {
		Name           string    `json:"name"`
		OS             string    `json:"os"`
		Owner          string    `json:"owner"`
		Online         bool      `json:"online"`
		LastSeenAt     time.Time `json:"last_seen_at"`
		Busy           bool      `json:"busy"`
		CanRun         bool      `json:"can_run"`
		SecretsAllowed bool      `json:"secrets_allowed"`
		Labels         []string  `json:"labels"`
		Revoked        bool      `json:"revoked"`
	} `json:"machines"`
	Live        bool `json:"live"`
	OtherOnline int  `json:"other_online"`
}

func (p *peticion) maquinas() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return leer(p, base+"/machines", nil, func(x maquinasResp) {
		if len(x.Machines) == 0 {
			p.di("El proyecto no tiene ninguna máquina registrada.")
		}
		for _, m := range x.Machines {
			estado := p.tr("sin conexión")
			switch {
			case m.Online && m.Busy:
				estado = "conectada, ocupada"
			case m.Online:
				estado = "conectada"
			}
			if m.Revoked {
				estado = "Revocado"
			}
			senal := p.tr("nunca dio señales")
			if !m.LastSeenAt.IsZero() {
				senal = p.tr("última señal ") + m.LastSeenAt.UTC().Format("2006-01-02 15:04 UTC")
			}
			poder := ""
			if !m.CanRun && !m.Revoked {
				poder = p.tr("ya no puede correr este proyecto")
			}
			p.di("%s", partes(linea(m.Name), linea(m.OS), arroba(m.Owner), estado, senal, poder))
			if len(m.Labels) > 0 {
				p.di("  Etiquetas: %s", linea(strings.Join(m.Labels, ", ")))
			}
		}
		if x.OtherOnline > 0 {
			p.di("Hay además %d conectadas a jig sin registrar en jighub.", x.OtherOnline)
		}
		if !x.Live {
			p.di("jig no dijo quién está conectada: «conectada» es solo que dio señales hace poco.")
		}
	})
}
