package terminal

// Cambiar sin pisar a otro lo que no tiene marca propia (text_version): al leer se enseña la marca de lo leído, que es el ETag de
// esa ruta, y --visto la manda como If-Match (internal/api/condicional.go): si ya es otra, el servidor no escribe (412). Sin
// --visto se escribe como siempre, salvo que la orden haya leído antes para armar lo que escribe: entonces va la marca de eso.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// leerConMarca es leer y además dice la marca de lo leído. Con --json va por la salida de errores, para no ensuciar el JSON.
func leerConMarca[T any](p *peticion, ruta string, pintar func(T)) error {
	r, err := p.enviarEntero(http.MethodGet, ruta, nil, nil, nil)
	if err != nil {
		return err
	}
	if err := pintarRespuesta(p, r.datos, pintar); err != nil {
		return err
	}
	p.decirMarca(sinComillas(r.cab.Get("Etag")))
	return nil
}

// decirMarca enseña la marca de lo leído, si la hay.
func (p *peticion) decirMarca(m string) {
	if m == "" {
		return
	}
	salida := p.out
	if p.json() {
		salida = p.err
	}
	fmt.Fprintf(salida, p.tr("Marca de lo que ves (para cambiarlo sin pisar a otro): --visto %s\n"), linea(m))
}

// leerParaCambiar lee ruta en out y devuelve la marca de lo leído, para quien va a escribir encima (escribirSiSigue).
func (p *peticion) leerParaCambiar(ruta string, out any) (string, error) {
	r, err := p.enviarEntero(http.MethodGet, ruta, nil, nil, nil)
	if err != nil {
		return "", err
	}
	if json.Unmarshal(r.datos, out) != nil {
		return "", fallo(salidaServidor, "El servidor contestó algo que no se entiende.")
	}
	return sinComillas(r.cab.Get("Etag")), nil
}

// sinComillas deja un ETag como se enseña y se escribe en --visto. Una respuesta comprimida lo trae débil (W/"…").
func sinComillas(etag string) string { return strings.Trim(strings.TrimPrefix(etag, "W/"), `"`) }

// cambiarSiVisto es el PATCH de ruta, con la condición de --visto si se dijo. releer es la orden que vuelve a leerlo.
func cambiarSiVisto[T any](p *peticion, ruta string, cuerpo any, releer string, pintar func(T)) error {
	return escribirSiSigue(p, http.MethodPatch, ruta, cuerpo, "", releer, pintar)
}

// escribirSiSigue escribe solo si lo de ruta sigue siendo lo leído: lo de la marca de --visto o, si quien llama no la dio, lo de
// leida (lo que la orden acaba de leer para armar el cuerpo). Sin ninguna de las dos, escribe como siempre.
func escribirSiSigue[T any](p *peticion, metodo, ruta string, cuerpo any, leida, releer string, pintar func(T)) error {
	raw, err := json.Marshal(cuerpo)
	if err != nil {
		return err
	}
	cab := map[string]string{"Content-Type": "application/json"}
	marca, dada := p.valores["visto"]
	if dada {
		marca = sinComillas(marca)
		if marca == "" || strings.ContainsFunc(marca, func(r rune) bool { return r <= 0x20 || r >= 0x7f }) {
			return uso("--visto es la marca que enseña «" + releer + "».")
		}
	} else {
		marca = leida
	}
	if marca != "" {
		cab["If-Match"] = `"` + marca + `"`
	}
	datos, err := p.enviar(metodo, ruta, nil, raw, cab)
	if err != nil {
		var f *falla
		if errors.As(err, &f) && f.estado == http.StatusPreconditionFailed {
			f.msg += p.tr("\nVuelve a leerlo («") + releer + p.tr("») y repite el cambio sobre lo de ahora")
			if dada {
				f.msg += p.tr(", con su --visto")
			}
			f.msg += "."
		}
		return err
	}
	return pintarRespuesta(p, datos, pintar)
}
