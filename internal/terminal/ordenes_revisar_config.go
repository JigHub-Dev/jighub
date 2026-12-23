package terminal

// «revisar-config»: qué de la configuración del proyecto no va a funcionar (GET …/config-check).

import "net/url"

func ordenesRevisarConfig() []orden {
	return []orden{
		{ruta: "revisar-config", args: "<org/proyecto>", opts: "[--cambio @N]", n: 1, valores: []string{"cambio"}, hacer: (*peticion).revisarConfig,
			ayuda: "Revisa .jighub/, .editorconfig, CODEOWNERS y las tareas y zonas de jig.toml: qué no va a funcionar, dónde y qué hacer."},
	}
}

func (p *peticion) revisarConfig() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{}
	if err := p.refCambio(q); err != nil {
		return err
	}
	return leer(p, base+"/config-check", q, func(x struct {
		Tx       uint64   `json:"tx"`
		Checked  []string `json:"checked"`
		Problems []struct {
			Path    string `json:"path"`
			Line    int    `json:"line"`
			Message string `json:"message"`
		} `json:"problems"`
		Truncated bool     `json:"truncated"`
		Skipped   []string `json:"skipped"`
	}) {
		switch {
		case len(x.Problems) > 0:
			p.di("En @%d hay %d cosas que arreglar:", x.Tx, len(x.Problems))
		case len(x.Checked) > 0:
			p.di("En @%d la configuración está bien (archivos mirados: %d).", x.Tx, len(x.Checked))
		default:
			p.di("En @%d el proyecto no tiene archivos de configuración que jighub lea.", x.Tx)
		}
		for _, f := range x.Problems {
			donde := linea(f.Path)
			if f.Line > 0 {
				donde += ":" + n10(uint64(f.Line))
			}
			p.di("  %s: %s", donde, linea(f.Message))
		}
		if x.Truncated {
			p.di("Hay más de las que se dan: arregla estas y vuelve a mirar.")
		}
		for _, w := range x.Skipped {
			p.di("Sin mirar: %s.", linea(w))
		}
	})
}
