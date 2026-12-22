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
	solo, bajados := p.valores["archivo"], 0
	for _, a := range v.Assets {
		if solo != "" && a.Name != solo {
			continue
		}
		if a.State != "ready" || len(a.SHA256) != 2*sha256.Size {
			p.di("%s: todavía no está listo; no se baja.", linea(a.Name))
			continue
		}
		if !nombreSuelto(a.Name) || a.Size < 0 {
			return fallo(salidaServidor, "El servidor dio un nombre o un tamaño de archivo que no se puede usar.")
		}
		destino := filepath.Join(dir, a.Name)
		if _, err := os.Lstat(destino); err == nil {
			return uso("Ya existe " + linea(destino) + ": no se pisa.")
		}
		de := strings.TrimPrefix(base, "/api/v1/projects") + "/versiones/" + url.PathEscape(v.Tag) + "/descargar/" + url.PathEscape(a.Name)
		if err := p.bajarUno(de, destino, a); err != nil {
			return err
		}
		p.di("%s  %s", strings.ToLower(a.SHA256), linea(destino))
		bajados++
	}
	if bajados == 0 {
		return fallo(salidaNoExiste, "Esa versión no tiene ningún archivo que bajar con eso.")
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
	req.Header.Set("User-Agent", "jighub-terminal")
	cliente := clienteHTTP(s.Servidor, p.e.Transporte)
	cliente.Timeout = 0 // manda el plazo del contexto: un archivo grande tarda más que una petición
	res, err := cliente.Do(req)
	if err != nil {
		return fallo(salidaServidor, "No se pudo bajar "+linea(a.Name)+".")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fallo(salidaDe(res.StatusCode), "El servidor no entregó "+linea(a.Name)+".")
	}
	tmp, err := os.CreateTemp(filepath.Dir(destino), ".jh-bajando-*")
	if err != nil {
		return fallo(salidaOtro, "No se pudo escribir en esa carpeta.")
	}
	defer func() { _ = tmp.Close(); _ = os.Remove(tmp.Name()) }()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(res.Body, a.Size+1))
	if err != nil {
		return fallo(salidaServidor, "La descarga de "+linea(a.Name)+" se cortó.")
	}
	if n != a.Size || !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), a.SHA256) {
		return fallo(salidaServidor, linea(a.Name)+" no coincide con su SHA-256: no se guardó.")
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
