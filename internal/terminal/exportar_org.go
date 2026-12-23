package terminal

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ---- descargar los datos de una organización ----

// topeExportacionOrg es lo más que jh guarda en disco de ese archivo.
const topeExportacionOrg = 1 << 30

func (p *peticion) orgExportar() error {
	org := p.args[0]
	if org == "" || strings.ContainsAny(org, "/?#%.") {
		return uso("Ese no es el nombre de una organización.")
	}
	dir := p.valores["en"]
	if dir == "" {
		dir = "."
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return uso("--en tiene que ser una carpeta que ya exista.")
	}
	// El nombre lo arma jh: el del servidor no decide dónde se escribe.
	destino := filepath.Join(dir, "organizacion-"+org+"-"+time.Now().UTC().Format("20060102-1504")+".json")
	if _, err := os.Lstat(destino); err == nil {
		return uso("Ya existe " + linea(destino) + ": no se pisa.")
	}
	q := url.Values{}
	if v := p.valores["secciones"]; v != "" {
		q.Set("section", v)
	}
	s, err := p.sesionVigente("")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(p.ctx, plazoBajada)
	defer cancel()
	direccion := s.Servidor + "/api/v1/orgs/" + url.PathEscape(org) + "/export"
	if len(q) > 0 {
		direccion += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, direccion, nil)
	if err != nil || req.URL.User != nil || req.URL.Scheme+"://"+strings.ToLower(req.URL.Host) != s.Servidor {
		return fallo(salidaOtro, "No se pudo armar la petición a ese servidor.")
	}
	req.Header.Set("Authorization", "Bearer "+s.Token)
	req.Header.Set("User-Agent", agenteHTTP())
	cliente := clienteHTTP(s.Servidor, p.e.Transporte)
	cliente.Timeout = 0 // manda el plazo del contexto
	res, err := cliente.Do(req)
	if err != nil {
		return fallo(salidaServidor, "No se pudo bajar los datos de la organización.")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		cuerpo, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
		return errorAPI(&respuesta{estado: res.StatusCode, datos: cuerpo, cab: res.Header})
	}
	tmp, err := os.CreateTemp(dir, ".jh-bajando-*")
	if err != nil {
		return fallo(salidaOtro, "No se pudo escribir en esa carpeta.")
	}
	defer func() { _ = tmp.Close(); _ = os.Remove(tmp.Name()) }()
	n, err := io.Copy(tmp, io.LimitReader(res.Body, topeExportacionOrg+1))
	if err != nil {
		return fallo(salidaServidor, "La descarga se cortó.")
	}
	if n > topeExportacionOrg {
		return fallo(salidaServidor, "El archivo pasa de 1 GiB: pide menos secciones con --secciones.")
	}
	// Link, a diferencia de Rename, falla si el nombre ya existe.
	if err := os.Link(tmp.Name(), destino); err != nil {
		return fallo(salidaOtro, "No se pudo guardar "+linea(destino)+" (¿ya existe?).")
	}
	p.diSinJSON("%s", linea(destino))
	// Por el error estándar: con --json la salida es solo el objeto.
	p.avisa("No trae los proyectos. Siguiente: jh org exportar-proyectos " + linea(org) + " --en CARPETA. Qué más llevarse: " +
		s.Servidor + "/ayuda/llevarse-todo")
	return p.soltarJSON(archivoGuardado{Path: destino})
}
