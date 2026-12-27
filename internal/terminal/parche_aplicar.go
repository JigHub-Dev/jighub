package terminal

// `escribir --parche`: aplicar un diff unificado como un solo cambio (`patch` en POST …/commits). Se manda tal cual; el
// servidor lo resuelve, comprueba sus rutas y pide lo mismo que a cualquier escritura.

import "strings"

// parcheParaEnviar lee el parche («-»: la entrada estándar). No deja que viaje el token de la sesión.
func (p *peticion) parcheParaEnviar(ruta string, secretos []string) (string, error) {
	var texto string
	if ruta == "-" {
		t, err := p.leerArchivo(ruta, maxParche)
		if err != nil {
			return "", err
		}
		texto = t
	} else {
		datos, _, err := leerParaSubir(ruta, maxParche)
		if err != nil {
			return "", err
		}
		texto = string(datos)
	}
	if strings.TrimSpace(texto) == "" {
		return "", uso("El parche está vacío.")
	}
	for _, s := range secretos {
		if len(s) >= 8 && strings.Contains(texto, s) {
			return "", uso("El parche lleva el token de tu sesión: no se envía.")
		}
	}
	return texto, nil
}

// ensayoParche es lo que se contesta a un `dry_run`.
type ensayoParche struct {
	DryRun  bool   `json:"dry_run"`
	BaseTx  uint64 `json:"base_tx"`
	Via     string `json:"via"`
	Preview []struct {
		Path    string `json:"path"`
		OldPath string `json:"old_path"`
		Op      string `json:"op"`
		Added   int    `json:"added"`
		Removed int    `json:"removed"`
	} `json:"preview"`
	Conflicts []struct {
		Path string `json:"path"`
		Why  string `json:"why"`
	} `json:"conflicts"`
	Zones []string `json:"zones"`
}

func (p *peticion) ensayoDeParche(x escrito) {
	como := p.tr("entraría directo al tronco")
	if x.Via != "land" {
		como = p.tr("quedaría como propuesta")
	}
	p.di("No se escribió nada. Sobre @%d: %s.", x.BaseTx, como)
	for _, f := range x.Preview {
		ruta := linea(f.Path)
		if f.OldPath != "" && f.OldPath != f.Path {
			ruta = linea(f.OldPath) + " -> " + ruta
		}
		p.di("  %s %s (+%d -%d)", linea(f.Op), ruta, f.Added, f.Removed)
	}
	for _, c := range x.Conflicts {
		p.di("Choca: %s: %s", linea(c.Path), linea(c.Why))
	}
	if len(x.Zones) > 0 {
		p.di("Quedaría retenido por las zonas protegidas: %s", linea(strings.Join(x.Zones, ", ")))
	}
	p.di("Para aplicarlo, repite con --base %d, --motivo y sin --ver.", x.BaseTx)
}
