package terminal

// `jh cambio parche`: el parche de un @N o de un rango, para aplicarlo en otra parte.

import (
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
)

func ordenesParche() []orden {
	return []orden{
		{ruta: "cambio parche", args: "<org/proyecto> <@N>", opts: "[--desde @M] [--ruta R] [--tronco T] [--correo] [--a ARCHIVO]", n: 2, valores: []string{"desde", "ruta", "tronco", "a"}, marcas: []string{"correo"}, hacer: (*peticion).cambioParche,
			ayuda: "El parche del cambio @N, o de todo lo de @M a @N con --desde. Con --correo, con la cabecera para «git am»; con --a, a un archivo nuevo.\n--ruta lo deja en un archivo o carpeta.\nEntre troncos distintos, di el tronco en cada punto: cambio parche o/p v2@5 --desde v1@12."},
	}
}

func (p *peticion) cambioParche() error {
	if p.json() {
		return uso("Un parche es texto: no va con --json.")
	}
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	// Entre troncos (dos versiones) cada punto lleva el suyo: `v2@5 --desde v1@3`.
	punto := p.args[1]
	troncoHasta, _, cruzado := strings.Cut(punto, "@")
	cruzado = cruzado && troncoHasta != ""
	if cruzado {
		p.args[1] = punto[len(troncoHasta):]
	}
	tx, err := p.cambioArg(1)
	if err != nil {
		return err
	}
	q := url.Values{}
	if p.marcas["correo"] {
		q.Set("format", "patch")
	}
	if v := p.valores["tronco"]; v != "" {
		q.Set("trunk", v)
	}
	if v := strings.Trim(p.valores["ruta"], "/"); v != "" {
		q.Set("path", v)
	}
	ruta := base + "/changes/" + tx + "/patch"
	if cruzado && p.valores["desde"] == "" {
		return uso("Con un tronco en el cambio, di también de dónde parte: --desde tronco@M.")
	}
	if v := p.valores["desde"]; v != "" {
		if t, n, con := strings.Cut(v, "@"); con && t != "" {
			q.Set("from_trunk", t)
			v = n
		}
		if cruzado {
			q.Set("to_trunk", troncoHasta)
		}
		from, err := numero(strings.TrimPrefix(v, "@"), "--desde")
		if err != nil {
			return err
		}
		ruta = base + "/compare/patch"
		q.Set("from", strconv.FormatUint(from, 10))
		q.Set("to", tx)
	}
	datos, err := p.api(http.MethodGet, ruta, q, nil)
	if err != nil {
		return err
	}
	destino, ok := p.valores["a"]
	if !ok {
		// El contenido es de otra persona: el filtro de salida le quita los caracteres de control.
		p.di("%s", strings.TrimSuffix(string(datos), "\n"))
		return nil
	}
	f, err := os.OpenFile(destino, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return fallo(salidaOtro, "No se guardó en "+linea(destino)+": ya existe o no se puede escribir ahí.")
	}
	_, err = f.Write(datos)
	if cierre := f.Close(); err != nil || cierre != nil {
		_ = os.Remove(destino) // lo creó esta orden: a medias estorbaría al repetirla
		return fallo(salidaOtro, "No se pudo escribir "+linea(destino)+".")
	}
	p.di("Guardado en %s (%d B).", linea(destino), len(datos))
	return nil
}
