package terminal

// El estado de los respaldos y pedir uno: /api/v1/instance/backups. Solo para quien administra la instalación.

import "net/http"

const rutaRespaldos = "/api/v1/instance/backups"

var ordenRespaldos = orden{ruta: "instalacion respaldos", hacer: (*peticion).instalacionRespaldos,
	ayuda: "Cuándo fue el último respaldo, cuánto pesa y qué va mal.\nSolo para quien administra la instalación, con un token sin recortar."}

var ordenRespaldosPedir = orden{ruta: "instalacion respaldos pedir", hacer: (*peticion).instalacionRespaldosPedir,
	ayuda: "Pide un respaldo ahora; empieza en un minuto como mucho.\nSolo para quien administra la instalación, con un token sin recortar que lleve instance.manage."}

type estadoDeRespaldos struct {
	Known         bool     `json:"known"`
	LastSuccess   string   `json:"last_success_at"`
	Size          string   `json:"size"`
	Verified      bool     `json:"verified"`
	Late          bool     `json:"late"`
	Failed        bool     `json:"failed"`
	OffsiteFailed bool     `json:"offsite_failed"`
	RestoreFailed bool     `json:"restore_failed"`
	RestoreOK     string   `json:"last_restore_test_at"`
	VerifiedAt    string   `json:"last_verification_at"`
	VerifiedOK    bool     `json:"last_verification_ok"`
	VerifyError   string   `json:"last_verification_error"`
	Notes         []string `json:"notes"`
	CanRequest    bool     `json:"can_request"`
}

func (p *peticion) diRespaldos(x estadoDeRespaldos) {
	if !x.Known {
		p.di("Este despliegue no dice nada de sus respaldos (JIGHUB_BACKUP_STATUS_DIR).")
		return
	}
	switch {
	case x.LastSuccess == "":
		p.di("No consta ningún respaldo completo.")
	default:
		comprobado := p.tr("sin comprobar")
		if x.Verified {
			comprobado = "comprobado"
		}
		p.di("Último respaldo: %s %s (%s)", linea(x.LastSuccess), linea(x.Size), comprobado)
	}
	if x.RestoreOK != "" {
		p.di("Última restauración de prueba buena: %s", linea(x.RestoreOK))
	}
	switch {
	case x.VerifiedAt == "":
	case x.VerifiedOK:
		p.di("Última verificación del respaldo: %s, salió bien", linea(x.VerifiedAt))
	default:
		p.di("Última verificación del respaldo: %s, NO salió bien: %s", linea(x.VerifiedAt), linea(x.VerifyError))
	}
	for _, m := range []struct {
		mal   bool
		texto string
	}{{x.Late, "ATRASADO"}, {x.Failed, p.tr("el último intento FALLÓ")}, {x.OffsiteFailed, p.tr("la copia fuera de la máquina FALLÓ")}, {x.RestoreFailed, p.tr("la restauración de prueba FALLÓ")}} {
		if m.mal {
			p.di("%s", m.texto)
		}
	}
	for _, n := range x.Notes {
		p.di("%s", linea(n))
	}
}

func (p *peticion) instalacionRespaldos() error {
	return hecho(p, http.MethodGet, rutaRespaldos, nil, nil, p.diRespaldos)
}

func (p *peticion) instalacionRespaldosPedir() error {
	return hecho(p, http.MethodPost, rutaRespaldos, nil, nil, func(x estadoDeRespaldos) {
		p.di("Respaldo pedido.")
		p.diRespaldos(x)
	})
}
