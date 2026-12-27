package terminal

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// `version subir` y `version quitar-archivo`: los adjuntos de una versión desde un guion. El archivo va tal cual, sin cargarlo en
// memoria, y al terminar la suma que guardó el servidor se compara con la de lo que salió de esta máquina.

// adjuntoRuta es la ruta de la API del adjunto con ese nombre.
func (p *peticion) adjuntoRuta(nombre string) (string, error) {
	ruta, err := p.etiquetaRuta()
	if err != nil {
		return "", err
	}
	if nombre == "" || nombre == "." || nombre == ".." || strings.ContainsAny(nombre, `/\`) {
		return "", uso("El nombre del archivo va suelto, sin carpetas.")
	}
	return ruta + "/assets/" + url.PathEscape(nombre), nil
}

// versionSubir admite varios archivos, como «gh release upload».
func (p *peticion) versionSubir() error {
	origenes := p.args[2:]
	if len(origenes) > 1 {
		if p.valores["nombre"] != "" || p.json() {
			return uso("--nombre, --json y --campos van con un solo archivo.")
		}
		// Se miran todos antes de subir ninguno: quedarse a medias por una errata es peor que no empezar.
		nombres := map[string]bool{}
		for _, origen := range origenes {
			if st, err := os.Stat(origen); err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
				return uso("No se pudo leer «" + linea(origen) + "» o está vacío: no se subió nada.")
			}
			if n := filepath.Base(origen); nombres[n] {
				return uso("Dos archivos se llaman «" + linea(n) + "»: no se subió nada.")
			} else {
				nombres[n] = true
			}
		}
	}
	for _, origen := range origenes {
		if err := p.subirAdjunto(origen); err != nil {
			return err
		}
	}
	return nil
}

func (p *peticion) subirAdjunto(origen string) error {
	nombre := p.valores["nombre"]
	if nombre == "" {
		nombre = filepath.Base(origen)
	}
	ruta, err := p.adjuntoRuta(nombre)
	if err != nil {
		return err
	}
	st, err := os.Stat(origen)
	if err != nil || !st.Mode().IsRegular() {
		return uso("No se pudo leer «" + linea(origen) + "»: tiene que ser un archivo.")
	}
	if st.Size() == 0 {
		return uso("«" + linea(origen) + "» está vacío.")
	}
	f, err := abrir(origen)
	if err != nil {
		return err
	}
	defer f.Close()

	s, err := p.sesionVigente("")
	if err != nil {
		return err
	}
	destino := s.Servidor + ruta
	if p.marcas["reemplazar"] {
		destino += "?replace=true"
	}
	ctx, cancel := context.WithTimeout(p.ctx, plazoBajada)
	defer cancel()
	h := sha256.New()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, destino, io.TeeReader(io.LimitReader(f, st.Size()), h))
	if err != nil || req.URL.User != nil || req.URL.Scheme+"://"+strings.ToLower(req.URL.Host) != s.Servidor {
		return fallo(salidaOtro, "No se pudo armar la petición a ese servidor.")
	}
	req.ContentLength = st.Size()
	req.Header.Set("Authorization", "Bearer "+s.Token)
	req.Header.Set("User-Agent", agenteHTTP())
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Expect", "100-continue") // lo que se va a rechazar se sabe antes de mandar el archivo
	cliente := clienteHTTP(s.Servidor, p.e.Transporte)
	cliente.Timeout = 0 // manda el plazo del contexto, como al bajar
	r, err := mandar(ctx, cliente, claseSubida, req, p.tr("La subida de ")+linea(nombre)+p.tr(" se cortó. Mira «version ver» antes de repetirla."))
	if err != nil {
		return err
	}
	res := r.abierta
	defer res.Body.Close()
	if res.StatusCode >= http.StatusMultipleChoices {
		return errorAPI(r)
	}
	datos, err := io.ReadAll(io.LimitReader(res.Body, maxRespuesta))
	if err != nil {
		return fallo(salidaServidor, "La respuesta del servidor se cortó. Mira «version ver» antes de repetirla.")
	}
	if res.StatusCode != http.StatusCreated {
		return errorAPI(&respuesta{estado: res.StatusCode, datos: datos, cab: res.Header})
	}
	var a archivoVersion
	if json.Unmarshal(datos, &a) != nil {
		return fallo(salidaServidor, "No entendimos la respuesta del servidor.")
	}
	if !strings.EqualFold(a.SHA256, hex.EncodeToString(h.Sum(nil))) {
		return fallo(salidaServidor, "Lo que guardó el servidor no coincide con "+linea(origen)+": bórralo («version quitar-archivo») y vuelve a subirlo.")
	}
	if p.json() {
		if err := escribeJSON(p.e.Salida, p.ocultos, datos); err != nil {
			return fallo(salidaServidor, err.Error())
		}
		return nil
	}
	p.di("%s  %s", strings.ToLower(a.SHA256), linea(a.Name))
	return nil
}

func (p *peticion) versionQuitarArchivo() error {
	ruta, err := p.adjuntoRuta(p.args[2])
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta, nil, nil, func(struct{}) { p.di("Borrado %s.", linea(p.args[2])) })
}
