package terminal

import "net/http"

func (p *peticion) propuestaSeguir() error {
	return p.propuestaAvisos("subscribed", p.tr("Sigues la propuesta."))
}

func (p *peticion) propuestaSilenciar() error {
	if p.marcas["todo"] {
		return p.propuestaAvisos("muted_all", p.tr("Propuesta silenciada del todo, también las menciones y los pedidos de revisión."))
	}
	return p.propuestaAvisos("muted", p.tr("Propuesta silenciada. Las menciones y los pedidos de revisión te siguen llegando."))
}

func (p *peticion) propuestaAvisos(estado, dicho string) error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPut, ruta+"/subscription", nil, map[string]string{"state": estado}, func(struct{}) { p.di("%s", dicho) })
}
