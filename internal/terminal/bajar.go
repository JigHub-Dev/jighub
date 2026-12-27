package terminal

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// `version bajar`: los archivos de una versión, cada uno comprobado contra el SHA-256 que publica el servidor. El nombre que
// manda el servidor no decide dónde se escribe (solo un nombre suelto y visible, dentro de la carpeta pedida), nada que exista
// se pisa, y el archivo no aparece con su nombre hasta que su huella coincide.

const plazoBajada = 30 * time.Minute

type archivoVersion struct {
	Name   string `json:"name"`
	State  string `json:"state"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	// sinHuella: el servidor no publica SHA-256 de este archivo y solo se comprueba el tamaño.
	sinHuella bool
}

// nombreSuelto dice si el servidor puede poner ese nombre a un archivo de la carpeta: sin rutas, sin ocultos y sin nada que la
// terminal obedezca.
func nombreSuelto(n string) bool {
	return n != "" && n == filepath.Base(n) && !strings.ContainsAny(n, `/\:`) && !strings.HasPrefix(n, ".") && !strings.HasPrefix(n, "-") && linea(n) == n
}

func (p *peticion) versionBajar() error {
	ruta, err := p.etiquetaRuta()
	if err != nil {
		return err
	}
	if p.args[1] == "ultima" {
		ruta = strings.TrimSuffix(ruta, "ultima") + "latest"
	}
	var v struct {
		Tag    string           `json:"tag"`
		Assets []archivoVersion `json:"assets"`
	}
	datos, err := p.api(http.MethodGet, ruta, nil, nil)
	if err != nil {
		return err
	}
	if json.Unmarshal(datos, &v) != nil {
		return fallo(salidaServidor, "No entendimos la respuesta del servidor.")
	}
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	dir := p.valores["en"]
	if dir == "" {
		dir = "."
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return uso("--en tiene que ser una carpeta que ya exista.")
	}
	solo, bajados, sinPreparar := p.valores["archivo"], 0, 0
	archivos := []archivoGuardado{}
	estaban := []string{} // lo que una bajada anterior dejó entero: no se vuelve a bajar ni para la orden
	for _, a := range v.Assets {
		if solo != "" && !casaNombre(solo, a.Name) {
			continue
		}
		if a.State != "ready" || len(a.SHA256) != 2*sha256.Size {
			p.diSinJSON("%s: todavía no está listo; no se baja.", linea(a.Name))
			archivos = append(archivos, archivoGuardado{Name: a.Name, Error: p.tr("todavía no está listo")})
			sinPreparar++
			continue
		}
		if !nombreSuelto(a.Name) || a.Size < 0 {
			return fallo(salidaServidor, "El servidor dio un nombre o un tamaño de archivo que no se puede usar.")
		}
		destino := filepath.Join(dir, a.Name)
		if _, err := os.Lstat(destino); err == nil {
			if !yaBajado(destino, a) {
				return uso("Ya existe " + linea(destino) + ": no se pisa.")
			}
			p.diSinJSON("%s  %s (ya estaba)", strings.ToLower(a.SHA256), linea(destino))
			archivos = append(archivos, archivoGuardado{Name: a.Name, Path: destino, SHA256: strings.ToLower(a.SHA256)})
			estaban = append(estaban, destino)
			continue
		}
		de := strings.TrimPrefix(base, "/api/v1/projects") + "/versiones/" + url.PathEscape(v.Tag) + "/descargar/" + url.PathEscape(a.Name)
		if err := p.bajarUno(de, destino, a); err != nil {
			return err
		}
		p.diSinJSON("%s  %s", strings.ToLower(a.SHA256), linea(destino))
		archivos = append(archivos, archivoGuardado{Name: a.Name, Path: destino, SHA256: strings.ToLower(a.SHA256)})
		bajados++
	}
	if bajados == 0 && len(estaban) > 0 && sinPreparar == 0 {
		return uso("Ya existe " + linea(estaban[0]) + ": no se pisa. No había nada más que bajar.")
	}
	if bajados == 0 {
		return fallo(salidaNoExiste, "Esa versión no tiene ningún archivo que bajar con eso.")
	}
	if err := p.soltarJSON(map[string]any{"tag": v.Tag, "files": archivos}); err != nil {
		return err
	}
	if sinPreparar > 0 {
		return fallo(salidaOtro, fmt.Sprintf("Faltan %d archivos que aún no están listos: se bajaron los demás.", sinPreparar))
	}
	return nil
}

func (p *peticion) bajarUno(ruta, destino string, a archivoVersion) error {
	s, err := p.sesionVigente("")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(p.ctx, plazoBajada)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.Servidor+ruta, nil)
	if err != nil || req.URL.User != nil || req.URL.Scheme+"://"+strings.ToLower(req.URL.Host) != s.Servidor {
		return fallo(salidaOtro, "No se pudo armar la petición a ese servidor.")
	}
	req.Header.Set("Authorization", "Bearer "+s.Token)
	req.Header.Set("User-Agent", agenteHTTP())
	cliente := clienteHTTP(s.Servidor, p.e.Transporte)
	cliente.Timeout = 0 // manda el plazo del contexto: un archivo grande tarda más que una petición
	r, err := mandar(ctx, cliente, claseLectura, req, p.tr("No se pudo bajar ")+linea(a.Name)+".")
	if err != nil {
		return err
	}
	res := r.abierta
	defer res.Body.Close()
	if res.StatusCode == http.StatusBadGateway || res.StatusCode == http.StatusServiceUnavailable {
		return errorAPI(r)
	}
	if res.StatusCode != http.StatusOK {
		return noEntregado(a.Name, res)
	}
	tmp, err := os.CreateTemp(filepath.Dir(destino), ".jh-bajando-*")
	if err != nil {
		return fallo(salidaOtro, "No se pudo escribir en esa carpeta.")
	}
	defer func() { _ = tmp.Close(); _ = os.Remove(tmp.Name()) }()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(res.Body, a.Size+1))
	if err != nil {
		return fallo(salidaServidor, "La descarga de "+linea(a.Name)+" se cortó y no se guardó a medias: repite la orden.")
	}
	if n != a.Size {
		return fallo(salidaServidor, fmt.Sprintf("%s no coincide con lo publicado: se esperaban %d bytes y llegaron otros. No se guardó.", linea(a.Name), a.Size))
	}
	if suma := hex.EncodeToString(h.Sum(nil)); !a.sinHuella && !strings.EqualFold(suma, a.SHA256) {
		return fallo(salidaServidor, fmt.Sprintf("%s no coincide con su SHA-256: se publicó %s y se bajó %s. No se guardó.", linea(a.Name), linea(strings.ToLower(a.SHA256)), suma))
	}
	if err := tmp.Chmod(0o644); err != nil {
		return fallo(salidaOtro, "No se pudo guardar "+linea(a.Name)+".")
	}
	// Link, a diferencia de Rename, falla si el nombre ya existe.
	if err := os.Link(tmp.Name(), destino); err != nil {
		return fallo(salidaOtro, "No se pudo guardar "+linea(destino)+" (¿ya existe?).")
	}
	return nil
}

// noEntregado dice por qué no llegó el archivo: con el motivo de la API si lo dio (caducada, sin permiso, sin sesión) y, si no,
// con el número de la respuesta.
func noEntregado(nombre string, res *http.Response) error {
	datos, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if !json.Valid(datos) {
		return fallo(salidaDe(res.StatusCode), fmt.Sprintf("El servidor no entregó %s (contestó %d).", linea(nombre), res.StatusCode))
	}
	f := errorAPI(&respuesta{estado: res.StatusCode, datos: datos, cab: res.Header, metodo: http.MethodGet})
	f.msg = "El servidor no entregó " + linea(nombre) + ": " + f.msg
	return f
}

// yaBajado dice si en destino ya está ese mismo archivo, entero.
func yaBajado(destino string, a archivoVersion) bool {
	st, err := os.Lstat(destino)
	if err != nil || !st.Mode().IsRegular() || st.Size() != a.Size {
		return false
	}
	f, err := os.Open(destino)
	if err != nil {
		return false
	}
	defer f.Close()
	h := sha256.New()
	_, err = io.Copy(h, f)
	return err == nil && strings.EqualFold(hex.EncodeToString(h.Sum(nil)), a.SHA256)
}
