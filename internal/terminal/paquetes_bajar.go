package terminal

// `jh paquete bajar`: los archivos de todas las versiones vigentes de los paquetes de un proyecto, para llevárselos, en
// formato/nombre/versión/archivo. Repetirlo sigue donde quedó: lo que ya está, con el mismo SHA-256, no se vuelve a bajar.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

func (p *peticion) paqueteBajar() error {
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
	solo, pedida := p.valores["paquete"], p.valores["version"]
	bajados, presentes, fallidos := 0, 0, 0
	archivos := []archivoGuardado{}
	q := url.Values{"limit": {"100"}}
	for {
		datos, err := p.api(http.MethodGet, base+"/packages", q, nil)
		if err != nil {
			return err
		}
		var lista pagina[paqueteJSON]
		if json.Unmarshal(datos, &lista) != nil {
			return noSeEntiende()
		}
		for _, x := range lista.Data {
			nombre := sinAmbito(p.args[0], x.Name)
			if solo != "" && nombre != sinAmbito(p.args[0], solo) {
				continue
			}
			versiones, err := p.versionesDePaquete(base, x.Format, nombre)
			if err != nil {
				return err
			}
			for _, v := range versiones {
				if v.File == "" { // retirada: queda el número, no el contenido
					continue
				}
				if pedida != "" && v.Version != pedida && !slices.Contains(v.Tags, pedida) {
					continue
				}
				de, err := url.Parse(v.DownloadURL)
				if v.Size < 0 || len(v.SHA256) != 2*sha256.Size || err != nil || !strings.Contains(de.Path, "/paquetes/") {
					return fallo(salidaServidor, "El servidor dio un archivo que no se puede usar.")
				}
				destino, ok := rutaDePaquete(dir, x.Format, x.Name, v.Version, v.File)
				if !ok {
					return fallo(salidaServidor, "El servidor dio un nombre que no se puede usar como carpeta o archivo.")
				}
				if err := os.MkdirAll(filepath.Dir(destino), 0o755); err != nil {
					return fallo(salidaOtro, "No se pudo crear "+linea(filepath.Dir(destino))+".")
				}
				if igual, existe := mismoArchivo(destino, v.SHA256); existe {
					if igual {
						presentes++
						archivos = append(archivos, archivoGuardado{Name: v.File, Path: destino, SHA256: strings.ToLower(v.SHA256)})
					} else {
						fallidos++
						p.diSinJSON("%s: ya hay algo distinto ahí; no se pisa.", linea(destino))
						archivos = append(archivos, archivoGuardado{Name: v.File, Path: destino, Error: p.tr("ya hay algo distinto ahí")})
					}
					continue
				}
				if err := p.bajarUno(de.EscapedPath(), destino, archivoVersion{Name: v.File, Size: v.Size, SHA256: v.SHA256}); err != nil {
					if p.ctx.Err() != nil {
						return err
					}
					fallidos++
					p.diSinJSON("%s: %s", linea(v.File), linea(err.Error()))
					archivos = append(archivos, archivoGuardado{Name: v.File, Error: err.Error()})
					continue
				}
				bajados++
				p.diSinJSON("%s  %s", strings.ToLower(v.SHA256), linea(destino))
				archivos = append(archivos, archivoGuardado{Name: v.File, Path: destino, SHA256: strings.ToLower(v.SHA256)})
			}
		}
		if lista.NextCursor == nil || *lista.NextCursor == "" {
			break
		}
		q.Set("cursor", *lista.NextCursor)
	}
	if bajados+presentes+fallidos > 0 {
		if err := p.soltarJSON(map[string]any{"downloaded": bajados, "present": presentes, "files": archivos}); err != nil {
			return err
		}
	}
	switch {
	case fallidos > 0:
		return fallo(salidaOtro, fmt.Sprintf("Faltan %d archivos: repite la orden para intentar solo esos.", fallidos))
	case bajados+presentes == 0 && pedida != "":
		return fallo(salidaNoExiste, "Ningún paquete tiene esa versión o etiqueta vigente. Las que hay salen con «paquete ver».")
	case bajados+presentes == 0:
		return fallo(salidaNoExiste, "No hay ningún archivo de paquete que bajar.")
	}
	p.diSinJSON("%s bajados; %s ya estaban.", strconv.Itoa(bajados), strconv.Itoa(presentes))
	return nil
}

// rutaDePaquete arma dir/formato/nombre/versión/archivo. El nombre puede llevar barras (npm): cada trozo se comprueba, porque
// todos deciden dónde se escribe.
func rutaDePaquete(dir, formato, nombre, version, archivo string) (string, bool) {
	trozos := append([]string{formato}, strings.Split(nombre, "/")...)
	trozos = append(trozos, version, archivo)
	for _, t := range trozos {
		if !nombreSuelto(t) {
			return "", false
		}
	}
	return filepath.Join(append([]string{dir}, trozos...)...), true
}

type archivoPaquete struct {
	Version     string   `json:"version"`
	Tags        []string `json:"tags"`
	File        string   `json:"file"`
	Size        int64    `json:"size"`
	SHA256      string   `json:"sha256"`
	DownloadURL string   `json:"download_url"`
}

func (p *peticion) versionesDePaquete(base, formato, nombre string) ([]archivoPaquete, error) {
	for _, s := range []string{formato, nombre} {
		if s == "" || s == "." || s == ".." {
			return nil, noSeEntiende()
		}
	}
	datos, err := p.api(http.MethodGet, base+"/packages/"+url.PathEscape(formato)+"/"+url.PathEscape(nombre), nil, nil)
	if err != nil {
		return nil, err
	}
	var x struct {
		Versions []archivoPaquete `json:"versions"`
	}
	if json.Unmarshal(datos, &x) != nil {
		return nil, noSeEntiende()
	}
	return x.Versions, nil
}

// mismoArchivo dice si ya hay algo en ruta y, si lo hay, si tiene ese SHA-256.
func mismoArchivo(ruta, huella string) (igual, existe bool) {
	st, err := os.Lstat(ruta)
	if err != nil {
		return false, false
	}
	if !st.Mode().IsRegular() {
		return false, true
	}
	f, err := os.Open(ruta)
	if err != nil {
		return false, true
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return false, true
	}
	return strings.EqualFold(hex.EncodeToString(h.Sum(nil)), huella), true
}
