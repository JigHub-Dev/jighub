package jigd

import (
	"fmt"
	"maps"
)

// Un nombre de jig en duda (internal/accounts/identidad.go: se borró y se volvió a crear por fuera de jighub) puede ser el
// proyecto de otra organización: jighub no lee ni escribe en él hasta que alguien decida. Es la última puerta, así que vale para
// la web, la API, los trabajos en segundo plano y las copias. Solo pasan preguntar qué hay (`project_info`) y leer o quitar el
// acceso anónimo.

// SetHeld fija los nombres en duda de este cliente y dice si cambiaron.
func (c *Client) SetHeld(names []string) (changed bool) {
	held := make(map[string]bool, len(names))
	for _, n := range names {
		held[n] = true
	}
	var old map[string]bool
	if p := c.held.Swap(&held); p != nil {
		old = *p
	}
	if changed = !maps.Equal(old, held); changed {
		c.Forget()
	}
	return changed
}

// Forget olvida las lecturas guardadas por ETag: van por nombre, y un nombre puede pasar a ser otro proyecto.
func (c *Client) Forget() {
	if t := c.net; t != nil {
		t.mu.Lock()
		defer t.mu.Unlock()
		t.etags, t.size = map[string]cachedRead{}, 0
	}
}

// holds rechaza lo que toque un proyecto en duda. Es ErrUnavailable y no Forbidden: hay trabajos que dan este por definitivo.
func (c *Client) holds(op, project string, args map[string]any) error {
	held := c.held.Load()
	if held == nil || !(*held)[project] || op == "project_info" || op == "token_revoke" {
		return nil
	}
	if public, _ := args["public"].(bool); op == "project_access" && !public {
		return nil
	}
	return fmt.Errorf("%w: el proyecto «%s» está en espera de que alguien diga si es el mismo", ErrUnavailable, project) // idioma: no (va con ErrUnavailable a registros)
}
