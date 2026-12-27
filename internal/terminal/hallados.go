package terminal

// «jh token hallados» y «jh token anular-hallado»: tus secretos que jighub vio escritos (internal/api/
// credenciales_filtradas.go).

import (
	"encoding/json"
	"net/http"
	"net/url"

	"jighub/internal/terminalid"
)

func ordenesHallados() []orden {
	return []orden{
		{ruta: "token hallados", hacer: (*peticion).tokensHallados,
			ayuda: "Tus credenciales que todavía valen y cuyo secreto jighub vio escrito: código, issues o comentarios. También las de tus agentes y\nlas de las organizaciones que posees."},
		{ruta: "token anular-hallado", args: "<id>", n: 1, hacer: (*peticion).tokenAnularHallado,
			ayuda: "Anula la credencial de un hallazgo (el id lo da «" + terminalid.Nombre + " token hallados»). Deja de valer al instante y no se deshace."},
	}
}

func (p *peticion) tokensHallados() error {
	datos, err := p.api(http.MethodGet, "/api/v1/user/leaked-tokens", nil, nil)
	if err != nil {
		return err
	}
	if p.json() {
		return escribeJSON(p.e.Salida, p.ocultos, datos)
	}
	var res struct {
		Exposed []struct {
			ID, Kind, Name, Account, Where string
		} `json:"exposed"`
		Truncated bool `json:"truncated"`
	}
	if json.Unmarshal(datos, &res) != nil {
		return fallo(salidaServidor, "El servidor contestó algo que no se entiende.")
	}
	if len(res.Exposed) == 0 {
		p.di("No hay ningún secreto tuyo a la vista.")
		return nil
	}
	for _, x := range res.Exposed {
		quien := ""
		if x.Account != "" {
			quien = p.tr(" de @") + x.Account
		}
		p.di("%s  %s «%s»%s, en %s", linea(x.ID), linea(x.Kind), linea(x.Name), linea(quien), linea(x.Where))
	}
	if res.Truncated {
		p.di("Hay más: al anular estos salen los demás.")
	}
	p.di("Anula cada uno con «" + terminalid.Nombre + " token anular-hallado <id>».")
	return nil
}

func (p *peticion) tokenAnularHallado() error {
	id := p.args[0]
	if _, err := p.api(http.MethodPost, "/api/v1/user/leaked-tokens/"+url.PathEscape(id)+"/revoke", nil, nil); err != nil {
		return err
	}
	p.di("Anulada: ese secreto ya no vale.")
	return nil
}
