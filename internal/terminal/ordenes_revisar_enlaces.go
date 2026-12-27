package terminal

// «revisar-enlaces»: los enlaces rotos de la documentación del repositorio (GET …/link-check).

import "net/url"

func ordenesRevisarEnlaces() []orden {
	return []orden{
		{ruta: "revisar-enlaces", args: "<org/proyecto>", opts: "[--cambio @N]", n: 1, valores: []string{"cambio"}, hacer: (*peticion).revisarEnlaces,
			ayuda: "Los enlaces relativos de los archivos .md que no llevan a ningún archivo o sección, con la ruta y la línea."},
		{ruta: "docs-atrasadas", args: "<org/proyecto>", opts: "[--desde @N]", n: 1, valores: []string{"desde"}, hacer: (*peticion).docsAtrasadas,
			ayuda: "Las páginas de la wiki y los .md que nombran archivos cambiados o borrados después de escribirlos. Con --desde @N, solo\nlos cambios posteriores. Es una pista: compruébalo leyendo (pagina ver, archivo ver)."},
	}
}

func (p *peticion) revisarEnlaces() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{}
	if err := p.refCambio(q); err != nil {
		return err
	}
	return leer(p, base+"/link-check", q, func(x struct {
		Tx      uint64 `json:"tx"`
		Checked int    `json:"checked"`
		Total   int    `json:"total"`
		Broken  []struct {
			Path       string `json:"path"`
			Line       int    `json:"line"`
			Target     string `json:"target"`
			Suggestion string `json:"suggestion"`
			Section    bool   `json:"section"`
		} `json:"broken"`
		Truncated bool `json:"truncated"`
		Unread    bool `json:"unread"`
	}) {
		if len(x.Broken) == 0 {
			p.di("En @%d no hay enlaces rotos (documentos mirados: %d de %d).", x.Tx, x.Checked, x.Total)
		} else {
			p.di("En @%d hay %d enlaces rotos (documentos mirados: %d de %d):", x.Tx, len(x.Broken), x.Checked, x.Total)
		}
		for _, b := range x.Broken {
			pista := ""
			if b.Suggestion != "" {
				pista = " (¿" + linea(b.Suggestion) + "?)"
			}
			if b.Section {
				pista = p.tr(" (el archivo está; no tiene esa sección)")
			}
			p.di("  %s:%d: %s%s", linea(b.Path), b.Line, linea(b.Target), pista)
		}
		if x.Truncated {
			p.di("Quedó sin mirar una parte: arregla estos y vuelve a mirar.")
		}
		if x.Unread {
			p.di("Algún documento no se pudo leer ahora: vuelve a intentarlo.")
		}
	})
}
