package mcpsrv

// Las fichas (hito, tablero, perfil, organización, plantillas, resumen) cortan algún texto largo: con «text_from» llega solo
// ese texto desde ahí, igual que en resto.go.

import "errors"

// restOf escribe el texto que pide textFrom de entre los cortados de la ficha (texts va por «cuál») y cierra la respuesta.
// Con code va tal cual, sin leerlo como markdown.
func (t *text) restOf(textFrom string, code bool, texts map[string]string) (string, error) {
	id, from, err := splitTextFrom(textFrom)
	if err != nil {
		return "", err
	}
	body := texts[id]
	if body == "" {
		return "", errors.New("aquí no hay ese texto: usa el valor de «text_from» tal como lo dio el aviso")
	}
	t.line("Desde el carácter %d:", from)
	t.open()
	if code {
		t.longCode(body, from, restChunk, id)
	} else {
		t.longMarkdown(body, from, restChunk, id)
	}
	t.close()
	return t.finish(), nil
}
