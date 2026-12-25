package terminal

// Editar lo que ya está escrito: título y texto, etiquetas y responsables. El título y el texto van con la marca de lo que
// viste (--visto, la enseña «ver»): si otra persona los cambió, el servidor no escribe nada encima. Las etiquetas y los
// responsables se ponen y se quitan uno a uno, sin mandar la lista entera.

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// cambioDeTexto es el cuerpo del PATCH de «editar».
func (p *peticion) cambioDeTexto() (map[string]any, error) {
	// La marca la dices tú: rellenarla con la de ahora taparía lo que cambió otra persona.
	if p.valores["visto"] == "" {
		return nil, uso("Falta --visto: la marca del título y el texto que leíste (la enseña «ver»).")
	}
	in := map[string]any{"text_version": p.valores["visto"]}
	if t, hay := p.valores["titulo"]; hay {
		if strings.TrimSpace(t) == "" {
			return nil, uso("El título no puede quedar vacío.")
		}
		in["title"] = t
	}
	_, directo := p.valores["texto"]
	_, deArchivo := p.valores["texto-de"]
	if directo || deArchivo {
		texto, err := p.texto("texto", false)
		if err != nil {
			return nil, err
		}
		in["body"] = texto
	}
	if len(in) == 1 {
		return nil, uso("Di qué cambiar: --titulo, --texto o --texto-de.")
	}
	return in, nil
}

func (p *peticion) issueEditar() error {
	ruta, err := p.issueRuta()
	if err != nil {
		return err
	}
	in, err := p.cambioDeTexto()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPatch, ruta, nil, in, func(i issue) { p.di("Guardado el issue #%d: %s", i.Number, linea(i.Title)) })
}

func (p *peticion) propuestaEditar() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	in, err := p.cambioDeTexto()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPatch, ruta, nil, in, func(x propuesta) { p.di("Guardada la propuesta #%d: %s", x.Number, linea(x.Title)) })
}

// ponerQuitar lee --poner y --quitar, separados por comas.
func (p *peticion) ponerQuitar() (poner, quitar []string, err error) {
	partir := func(s string) []string {
		var out []string
		for _, x := range strings.Split(s, ",") {
			if x = strings.TrimSpace(x); x != "" {
				out = append(out, x)
			}
		}
		return out
	}
	poner, quitar = partir(p.valores["poner"]), partir(p.valores["quitar"])
	if len(poner)+len(quitar) == 0 {
		return nil, nil, uso("Di qué con --poner o --quitar (varios, separados por comas).")
	}
	return poner, quitar, nil
}

// issueLista pone y quita en una lista del issue («labels» o «assignees») y enseña cómo quedó.
func (p *peticion) issueLista(lista string, pintar func(issue)) error {
	ruta, err := p.issueRuta()
	if err != nil {
		return err
	}
	poner, quitar, err := p.ponerQuitar()
	if err != nil {
		return err
	}
	in := map[string]any{}
	if len(poner) > 0 {
		in["add_"+lista] = poner
	}
	if len(quitar) > 0 {
		in["remove_"+lista] = quitar
	}
	return hecho(p, http.MethodPatch, ruta, nil, in, pintar)
}

func (p *peticion) issueEtiquetas() error {
	return p.issueLista("labels", func(i issue) {
		var nombres []string
		for _, l := range i.Labels {
			nombres = append(nombres, l.Name)
		}
		p.di("Issue #%d, etiquetas: %s", i.Number, enumera(nombres, ""))
	})
}

func (p *peticion) issueResponsables() error {
	return p.issueLista("assignees", func(i issue) {
		var nombres []string
		for _, a := range i.Assignees {
			nombres = append(nombres, a.Handle)
		}
		p.di("Issue #%d, responsables: %s", i.Number, enumera(nombres, "@"))
	})
}

// enumera escribe en una línea nombres que vienen del servidor.
func enumera(nombres []string, antes string) string {
	if len(nombres) == 0 {
		return "ninguno"
	}
	out := make([]string, len(nombres))
	for i, n := range nombres {
		out[i] = antes + linea(n)
	}
	return strings.Join(out, ", ")
}

// cambiarEtiquetas quita y pone etiquetas en lo que haya en ruta. La API las cambia de una en una: si una falla, se dice
// cuál y cuántos cambios quedaron hechos.
func (p *peticion) cambiarEtiquetas(ruta string, poner, quitar []string) error {
	hechas := 0
	for _, paso := range []struct {
		metodo  string
		nombres []string
	}{{http.MethodDelete, quitar}, {http.MethodPut, poner}} {
		for _, n := range paso.nombres {
			if _, err := p.api(paso.metodo, ruta+"/labels/"+url.PathEscape(n), nil, nil); err != nil {
				var f *falla
				if errors.As(err, &f) {
					f.msg += fmt.Sprintf("\nFalló con la etiqueta «%s»; antes de ella quedaron hechos %d cambios.", linea(n), hechas)
				}
				return err
			}
			hechas++
		}
	}
	return nil
}

func (p *peticion) propuestaEtiquetas() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	poner, quitar, err := p.ponerQuitar()
	if err != nil {
		return err
	}
	if err := p.cambiarEtiquetas(ruta, poner, quitar); err != nil {
		return err
	}
	return leer(p, ruta, nil, func(x propuesta) {
		var nombres []string
		for _, l := range x.Labels {
			nombres = append(nombres, l.Name)
		}
		p.di("Propuesta #%d, etiquetas: %s", x.Number, enumera(nombres, ""))
	})
}

func (p *peticion) propuestaBorrador() error {
	return p.propuestaPaso("draft", "vuelve a ser un borrador")
}
func (p *peticion) propuestaListo() error {
	return p.propuestaPaso("ready", "quedó lista para revisión")
}

// propuestaResponsables asigna y quita responsables, y enseña quién la tiene.
func (p *peticion) propuestaResponsables() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	ruta += "/assignees"
	var poner, quitar []string
	if len(p.valores["poner"])+len(p.valores["quitar"]) > 0 {
		if poner, quitar, err = p.ponerQuitar(); err != nil {
			return err
		}
	}
	for _, quien := range poner {
		if _, err := p.api(http.MethodPost, ruta, nil, map[string]any{"user": quien}); err != nil {
			return err
		}
	}
	for _, quien := range quitar {
		if _, err := p.api(http.MethodDelete, ruta+"/"+url.PathEscape(strings.TrimPrefix(quien, "@")), nil, nil); err != nil {
			return err
		}
	}
	type responsable struct {
		Handle string `json:"handle"`
	}
	return hecho(p, http.MethodGet, ruta, nil, nil, func(x struct {
		Assignees []responsable `json:"assignees"`
	}) {
		if len(x.Assignees) == 0 {
			p.di("Asignada a: nadie")
			return
		}
		for _, r := range x.Assignees {
			p.di("%s", arroba(r.Handle))
		}
	})
}

// propuestaRevisores pide y retira revisiones, y enseña a quién está pedida.
func (p *peticion) propuestaRevisores() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	ruta += "/reviewers"
	var poner, quitar []string
	if len(p.valores["poner"])+len(p.valores["quitar"]) > 0 {
		if poner, quitar, err = p.ponerQuitar(); err != nil {
			return err
		}
	}
	for _, quien := range poner {
		in := map[string]any{"user": quien}
		if p.marcas["uno"] {
			in["one"] = true
		}
		if _, err := p.api(http.MethodPost, ruta, nil, in); err != nil {
			return err
		}
	}
	for _, quien := range quitar {
		if _, err := p.api(http.MethodDelete, ruta+"/"+url.PathEscape(strings.TrimPrefix(quien, "@")), nil, nil); err != nil {
			return err
		}
	}
	type pedido struct {
		User     string `json:"user"`
		Answered bool   `json:"answered"`
	}
	// Con --otra-vez la última petición es esa, y su respuesta trae la lista y a quién se avisó.
	metodo, otraVez := http.MethodGet, p.marcas["otra-vez"]
	var cuerpo any
	if otraVez {
		metodo, cuerpo = http.MethodPost, map[string]any{"again": true}
	}
	return hecho(p, metodo, ruta, nil, cuerpo, func(x struct {
		Reviewers  []pedido `json:"reviewers"`
		AskedAgain []string `json:"asked_again"`
	}) {
		switch {
		case otraVez && len(x.AskedAgain) == 0:
			p.di("A nadie que volver a pedírsela: nadie quedó atrás de esta versión, o ya la tiene pendiente.")
		case otraVez:
			p.di("Pedida otra vez a: %s", linea(strings.Join(x.AskedAgain, ", ")))
		}
		if len(x.Reviewers) == 0 {
			p.di("Revisión pedida a: nadie")
			return
		}
		for _, r := range x.Reviewers {
			estado := "pendiente"
			if r.Answered {
				estado = "comentó"
			}
			p.di("@%s: %s", linea(r.User), estado)
		}
	})
}
