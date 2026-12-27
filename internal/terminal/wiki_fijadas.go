package terminal

// «pagina fijar» y «pagina soltar»: las páginas fijadas al principio del índice de la wiki.

import (
	"net/http"
	"net/url"
)

func (p *peticion) paginaFijar() error {
	return p.paginaPin(http.MethodPut, p.tr("Fijada al principio del índice."))
}

func (p *peticion) paginaSoltar() error {
	return p.paginaPin(http.MethodDelete, p.tr("Suelta: vuelve a su sitio en el índice."))
}

func (p *peticion) paginaPin(metodo, aviso string) error {
	base, err := p.wikiRuta()
	if err != nil {
		return err
	}
	return hecho(p, metodo, base+"/pages/"+url.PathEscape(p.args[1])+"/pin", nil, nil, func(struct{}) { p.di("%s", aviso) })
}
