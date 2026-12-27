package terminal

// «jh token usos»: último uso de los tokens de SCIM y los secretos de aplicación (internal/api/usos_credenciales.go).

import (
	"encoding/json"
	"net/http"
	"time"

	"jighub/internal/terminalid"
)

func ordenesUsosDeCredenciales() []orden {
	return []orden{
		{ruta: "token usos", hacer: (*peticion).tokenUsos,
			ayuda: "Cuándo y desde qué IP se usaron por última vez los tokens de SCIM de tus organizaciones y los secretos de tus aplicaciones.\nSesiones, tokens y aplicaciones autorizadas: «" + terminalid.Nombre + " sesiones»."},
	}
}

func (p *peticion) tokenUsos() error {
	datos, err := p.api(http.MethodGet, "/api/v1/user/credential-uses", nil, nil)
	if err != nil {
		return err
	}
	if p.json() {
		return escribeJSON(p.e.Salida, p.ocultos, datos)
	}
	var res struct {
		Credentials []struct {
			Kind         string     `json:"kind"`
			Name         string     `json:"name"`
			Organization string     `json:"organization"`
			LastUsedAt   *time.Time `json:"last_used_at"`
			LastIP       string     `json:"last_ip"`
		} `json:"credentials"`
	}
	if json.Unmarshal(datos, &res) != nil {
		return fallo(salidaServidor, "El servidor contestó algo que no se entiende.")
	}
	if len(res.Credentials) == 0 {
		p.di("No tienes tokens de SCIM ni aplicaciones con secreto.")
		return nil
	}
	for _, x := range res.Credentials {
		de, uso := "", p.tr("sin usar")
		if x.Organization != "" {
			de = " de " + x.Organization
		}
		if x.LastUsedAt != nil {
			uso = p.tr("último uso ") + x.LastUsedAt.UTC().Format("2006-01-02 15:04 UTC")
			if x.LastIP != "" {
				uso += " desde " + x.LastIP
			}
		}
		p.di("%s «%s»%s: %s", linea(x.Kind), linea(x.Name), linea(de), linea(uso))
	}
	return nil
}
