package mcpsrv

// Cambios de varios a la vez: si no salió ninguno, la herramienta es un fallo (isError); si se quedó a medias, el texto dice
// qué quedó hecho, para que quien llama no lo repita.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// maxListEntries son los nombres que admite una llamada entre todas sus listas: cada uno es una escritura en la API y toda la
// llamada gasta una sola petición del cupo.
const maxListEntries = 100

// listEntries comprueba todos los nombres antes de tocar nada: uno que no vale no deja el cambio a medias. prefix es lo que
// se admite delante, como la «@» de una cuenta.
func listEntries(prefix string, lists ...[]string) error {
	total := 0
	for _, l := range lists {
		total += len(l)
	}
	if total > maxListEntries {
		return fmt.Errorf("«add» y «remove» admiten hasta %s nombres entre los dos en una llamada y van %s: parte el cambio en varias",
			strconv.Itoa(maxListEntries), strconv.Itoa(total))
	}
	for _, l := range lists {
		for _, v := range l {
			if _, err := listEntry(strings.TrimPrefix(v, prefix)); err != nil {
				return err
			}
		}
	}
	return nil
}

// aMedias es el fallo a mitad de una lista que la API cambia de uno en uno.
func aMedias(err error, done []string) error {
	if len(done) == 0 {
		return err
	}
	return fmt.Errorf("%w\nYa quedó hecho: %s. No lo repitas: llama otra vez solo con lo que falta.", err, strings.Join(done, ", "))
}

// applyLabels quita y después pone etiquetas de una en una, como las cambia la API; at es la ruta que acaba en «/labels/».
// Comprueba antes todos los nombres. Si una falla para ahí, y el error dice cuál y qué quedó hecho.
func (s *session) applyLabels(ctx context.Context, at string, add, remove []string) (done []string, err error) {
	if err := listEntries("", remove, add); err != nil {
		return nil, err
	}
	for _, step := range []struct {
		method, verb string
		names        []string
	}{{http.MethodDelete, "quitada", remove}, {http.MethodPut, "puesta", add}} {
		for _, label := range step.names {
			label, err := listEntry(label)
			if err != nil {
				return done, err
			}
			if err := s.call(ctx, step.method, at+url.PathEscape(label), nil, nil); err != nil {
				return done, aMedias(fmt.Errorf("con la etiqueta «%s»: %w", oneLine(label, 80), err), done)
			}
			done = append(done, step.verb+" «"+oneLine(label, 80)+"»")
		}
	}
	return done, nil
}

// sinReleer contesta cuando falla la lectura de cómo quedó: si antes hubo cambios, salieron, y dar un fallo haría repetirlos.
func sinReleer(done []string, err error) (string, error) {
	if len(done) == 0 {
		return "", err
	}
	why := err.Error()
	var ae *apiError
	if errors.As(err, &ae) { // lo que dice del 5xx habla de la lectura, no del cambio: aquí confundiría
		why = ae.Message
	}
	return "Hecho: " + strings.Join(done, ", ") + ". Lo que falló es leer cómo quedó (" + why + "): no repitas el cambio.", nil
}
