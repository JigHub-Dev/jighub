package terminal

// ---- discusión de anuncio de una versión ----

import "net/http"

func ordenesVersionDiscusion() []orden {
	return []orden{
		{ruta: "version discusion", args: "<org/proyecto> <etiqueta>", n: 2, hacer: (*peticion).versionDiscusion,
			ayuda: "Abre la discusión de anuncio de una versión publicada, una por versión. La abre quien mantiene el proyecto; un agente, si él y quien responde por él pueden publicar versiones. Si ya la tiene, «version ver» dice cuál es."},
	}
}

func (p *peticion) versionDiscusion() error {
	ruta, err := p.etiquetaRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta+"/discussion", nil, nil, func(d struct {
		Number int    `json:"number"`
		URL    string `json:"url"`
	}) {
		p.di("Abierta la discusión %d: %s", d.Number, linea(d.URL))
	})
}
