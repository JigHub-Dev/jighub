package terminal

// `jh proyecto descargar`: el código de un proyecto en un solo archivo, sin clonar. Se escribe a un temporal en la carpeta de
// destino y toma su nombre al acabar; una descarga cortada no deja nada.

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// maxArchivoCodigo es lo más que se guarda de un archivo del código: sobra sobre el tope de la instalación (512 MiB de contenido).
const maxArchivoCodigo = 2 << 30

var (
	// rePedidoCodigo es lo que se puede pedir: un @N o el nombre de un marcador (también punta).
	rePedidoCodigo = regexp.MustCompile(`^(?:@[1-9][0-9]{0,18}|[a-z][a-z0-9._-]{0,63})$`)
	reTxArchivo    = regexp.MustCompile(`-(@[1-9][0-9]{0,18})\.(?:tar\.gz|zip)$`)
)

func (p *peticion) proyectoDescargar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	pedido := "punta"
	if len(p.args) > 1 {
		pedido = p.args[1]
		if sin, con := strings.CutPrefix(pedido, "@"); con && !rePedidoCodigo.MatchString(pedido) {
			pedido = sin // @verde es el marcador verde
		} else if _, err := numero(pedido, ""); err == nil {
			pedido = "@" + pedido
		}
		if !rePedidoCodigo.MatchString(pedido) {
			return uso("Se pide un @N o el nombre de un marcador.")
		}
	}
	carpeta, soloCarpeta := p.valores["carpeta"]
	if soloCarpeta {
		carpeta = strings.Trim(carpeta, "/")
		for _, parte := range strings.Split(carpeta, "/") {
			if parte == "" || parte == "." || parte == ".." || strings.ContainsFunc(parte, func(r rune) bool { return r < 0x20 || r == 0x7f || r == '\\' }) {
				return uso("En --carpeta va una carpeta del proyecto, como src/web.")
			}
		}
	}
	formato := "tar.gz"
	if p.marcas["zip"] {
		formato = "zip"
	}
	destino, elegido := p.valores["o"]
	sobrescribir := p.marcas["sobrescribir"]
	// libre dice si se puede escribir en ruta; lo que hay solo se pisa si es un archivo y se pidió.
	libre := func(ruta string) error {
		st, err := os.Lstat(ruta)
		switch {
		case os.IsNotExist(err):
			return nil
		case err != nil:
			return fallo(salidaOtro, "No se puede mirar "+linea(ruta)+".")
		case st.IsDir():
			return uso(linea(ruta) + " es una carpeta: di el nombre del archivo.")
		case !sobrescribir:
			return uso("Ya existe " + linea(ruta) + ": no se pisa sin --sobrescribir.")
		}
		return nil
	}
	if elegido {
		if destino == "" {
			return uso("Falta el nombre del archivo en -o.")
		}
		if err := libre(destino); err != nil {
			return err
		}
	}

	ctx, cancel := context.WithTimeout(p.ctx, plazoBajada)
	defer cancel()
	q := url.Values{}
	if soloCarpeta {
		q.Set("path", carpeta)
	}
	tronco := p.valores["tronco"]
	if tronco != "" {
		q.Set("trunk", tronco)
	}
	// rutaDe es la del archivo (o, con «.sha256», la de su suma) con la carpeta y el tronco pedidos.
	rutaDe := func(nombre string) string {
		ruta := base + "/archive/" + url.PathEscape(nombre)
		if len(q) > 0 {
			ruta += "?" + q.Encode()
		}
		return ruta
	}
	res, err := p.pedirArchivo(ctx, rutaDe(pedido+"."+formato))
	if err != nil {
		return err
	}
	defer res.Body.Close()
	// Del nombre que manda el servidor solo se toma el @N, que son cifras.
	leido, delServidor := "", ""
	if _, params, err := mime.ParseMediaType(res.Header.Get("Content-Disposition")); err == nil {
		delServidor = params["filename"]
		if m := reTxArchivo.FindStringSubmatch(delServidor); m != nil {
			leido = m[1]
		}
	}
	if !elegido {
		// El nombre lo arma jh.
		_, slug, _ := strings.Cut(p.args[0], "/")
		destino = slug
		if tronco != "" && tronco != "principal" {
			destino += "-" + strings.NewReplacer("/", "-", "\\", "-").Replace(tronco)
		}
		if soloCarpeta {
			destino += "-" + strings.ReplaceAll(carpeta, "/", "-")
		}
		if !strings.HasPrefix(pedido, "@") && pedido != "punta" {
			destino += "-" + pedido
		}
		tx := cmp.Or(leido, pedido)
		if strings.HasPrefix(tx, "@") {
			destino += "-" + tx
		}
		destino += "." + formato
		if err := libre(destino); err != nil {
			return err
		}
	}

	tmp, err := os.CreateTemp(filepath.Dir(destino), ".jh-bajando-*")
	if err != nil {
		return fallo(salidaOtro, "No se pudo escribir en esa carpeta.")
	}
	defer func() { _ = tmp.Close(); _ = os.Remove(tmp.Name()) }()
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, sum), io.LimitReader(res.Body, maxArchivoCodigo+1))
	if err != nil {
		return fallo(salidaServidor, "La descarga se cortó: no se guardó nada.")
	}
	if n > maxArchivoCodigo {
		return fallo(salidaServidor, "El archivo pasa de 2 GiB: no se guardó.")
	}
	if err := tmp.Chmod(0o644); err != nil {
		return fallo(salidaOtro, "No se pudo guardar "+linea(destino)+".")
	}
	if err := tmp.Close(); err != nil {
		return fallo(salidaOtro, "No se pudo guardar "+linea(destino)+".")
	}
	huella := hex.EncodeToString(sum.Sum(nil))
	if p.marcas["comprobar"] {
		nombre := pedido
		if pedido == "punta" && leido != "" {
			nombre = leido // la punta pudo avanzar desde que empezó la descarga
		}
		if err := p.comprobarSuma(ctx, rutaDe(nombre+"."+formato+".sha256"), delServidor, huella); err != nil {
			return err
		}
	}
	// Link, a diferencia de Rename, falla si el nombre apareció mientras tanto.
	guardar := os.Link
	if sobrescribir {
		guardar = os.Rename
	}
	if err := guardar(tmp.Name(), destino); err != nil {
		return fallo(salidaOtro, "No se pudo guardar "+linea(destino)+" (¿ya existe?).")
	}
	p.di("%s", linea(destino))
	fmt.Fprintf(p.err, "SHA-256: %s\n", huella)
	if leido != "" {
		fmt.Fprintf(p.err, "Es el código en %s: es el --base de «escribir».\n", leido)
	}
	return nil
}

// comprobarSuma pide al servidor la suma del archivo y la compara con la de lo que llegó. `nombre` es el que mandó con él: si la
// suma es de otro (un marcador que se movió entre las dos peticiones), se dice.
func (p *peticion) comprobarSuma(ctx context.Context, ruta, nombre, huella string) error {
	res, err := p.pedirArchivo(ctx, ruta)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	datos, err := io.ReadAll(io.LimitReader(res.Body, 4<<10))
	if err != nil {
		return fallo(salidaServidor, "No llegó la suma: no se guardó nada.")
	}
	dicha, de, _ := strings.Cut(strings.TrimSpace(string(datos)), "  ")
	switch {
	case nombre == "" || de != nombre:
		return fallo(salidaServidor, "La suma que dio el servidor es de otro archivo (¿se movió el marcador?): no se guardó. Repítelo.")
	case !strings.EqualFold(dicha, huella):
		return fallo(salidaServidor, "Lo que llegó no coincide con su SHA-256: no se guardó.")
	}
	return nil
}

// pedirArchivo hace el GET de un archivo que no cabe en memoria: al servidor de la sesión y sin seguir redirecciones con el
// token. Devuelve la respuesta 200 con el cuerpo por leer.
func (p *peticion) pedirArchivo(ctx context.Context, ruta string) (*http.Response, error) {
	gastado := ""
	for intento := 0; ; intento++ {
		s, err := p.sesionVigente(gastado)
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.Servidor+ruta, nil)
		if err != nil || req.URL.User != nil || req.URL.Scheme+"://"+strings.ToLower(req.URL.Host) != s.Servidor {
			return nil, fallo(salidaOtro, "No se pudo armar la petición a ese servidor.")
		}
		req.Header.Set("Authorization", "Bearer "+s.Token)
		req.Header.Set("User-Agent", agenteHTTP())
		cliente := clienteHTTP(s.Servidor, p.e.Transporte)
		cliente.Timeout = 0 // manda el plazo del contexto: un archivo grande tarda más que una petición
		res, err := cliente.Do(req)
		if err != nil {
			return nil, fallo(salidaServidor, "No se pudo hablar con "+s.Servidor+"."+pistaRed(err))
		}
		if res.StatusCode == http.StatusOK {
			return res, nil
		}
		datos, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
		_ = res.Body.Close()
		switch {
		case res.StatusCode >= 300 && res.StatusCode < 400:
			return nil, fallo(salidaServidor, "El servidor quiso mandarte a otra dirección y no se sigue. Comprueba el nombre del proyecto.")
		case res.StatusCode == http.StatusUnauthorized && intento == 0 && s.Clase == claseDispositivo:
			gastado = s.Token
			continue
		}
		return nil, errorAPI(&respuesta{estado: res.StatusCode, datos: datos, cab: res.Header})
	}
}
