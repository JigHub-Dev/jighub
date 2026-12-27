package terminal

import (
	"fmt"
	"net/http"
	"path"
	"strings"
)

// conComentario publica --texto como comentario y después cambia el estado (el --comment de «gh issue close» y «gh pr close»).
// ruta es la del issue o la propuesta. Si el cambio falla, el comentario ya está y se dice, para no repetirlo.
func (p *peticion) conComentario(ruta string, cambiar func() error) error {
	texto, err := p.texto("texto", false)
	if err != nil {
		return err
	}
	if strings.TrimSpace(texto) == "" {
		return cambiar()
	}
	if _, err := p.api(http.MethodPost, ruta+"/comments", nil, map[string]string{"body": texto}); err != nil {
		return err
	}
	if err := cambiar(); err != nil {
		if !p.json() { // con --json los errores son un JSON y nada más
			fmt.Fprintln(p.err, p.tr("El comentario ya quedó publicado: al repetir, quita --texto."))
		}
		return err
	}
	return nil
}

// casaNombre dice si un adjunto es el pedido: su nombre, o un patrón como «*.deb» (el --pattern de «gh release download»).
func casaNombre(pedido, nombre string) bool {
	casa, err := path.Match(pedido, nombre)
	return pedido == nombre || (err == nil && casa)
}
