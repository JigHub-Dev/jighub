package terminal

// `jh org exportar-proyectos`: pide, espera y baja la exportación de cada proyecto de una organización, de uno en uno (la cola
// solo prepara uno por organización). Repetirlo sigue donde quedó: lo que ya está en la carpeta no se vuelve a pedir.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	pasoExportacion  = 5 * time.Second
	plazoExportacion = 30 * time.Minute // por proyecto
)

func (p *peticion) orgExportarProyectos() error {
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
	datos, err := p.api(http.MethodGet, "/api/v1/orgs/"+url.PathEscape(org)+"/export", url.Values{"section": {"proyectos"}}, nil)
	if err != nil {
		return err
	}
	var x struct {
		Projects []struct {
			Slug string `json:"nombre_corto"`
		} `json:"proyectos"`
	}
	if json.Unmarshal(datos, &x) != nil {
		return noSeEntiende()
	}
	if len(x.Projects) == 0 {
		p.diSinJSON("La organización no tiene proyectos.")
		return p.soltarJSON(map[string]any{"files": []archivoGuardado{}})
	}
	fallidos := 0
	archivos := []archivoGuardado{}
	for i, pr := range x.Projects {
		if !reProyecto.MatchString(org + "/" + pr.Slug) {
			return noSeEntiende() // el nombre decide dónde se escribe
		}
		nombre := "proyecto-" + org + "-" + pr.Slug + ".zip"
		destino := filepath.Join(dir, nombre)
		if _, err := os.Lstat(destino); err == nil {
			p.diSinJSON("%d/%d %s: ya está en %s.", i+1, len(x.Projects), linea(pr.Slug), linea(destino))
			archivos = append(archivos, archivoGuardado{Name: pr.Slug, Path: destino})
			continue
		}
		p.diSinJSON("%d/%d %s: preparando…", i+1, len(x.Projects), linea(pr.Slug))
		if err := p.exportarYBajar("/api/v1/projects/"+url.PathEscape(org)+"/"+url.PathEscape(pr.Slug)+"/exports", destino, nombre); err != nil {
			if p.ctx.Err() != nil {
				return err
			}
			fallidos++
			p.diSinJSON("    no salió: %s", linea(err.Error()))
			archivos = append(archivos, archivoGuardado{Name: pr.Slug, Error: err.Error()})
			continue
		}
		p.diSinJSON("    %s", linea(destino))
		archivos = append(archivos, archivoGuardado{Name: pr.Slug, Path: destino})
	}
	if err := p.soltarJSON(map[string]any{"files": archivos}); err != nil {
		return err
	}
	if fallidos > 0 {
		return fallo(salidaOtro, fmt.Sprintf("Faltan %d de %d proyectos: repite la orden para intentar solo esos.", fallidos, len(x.Projects)))
	}
	p.avisa(p.tr("Abre el LEEME.md de cada zip: dice qué se recortó. No traen la historia del código (su LEEME.md dice cómo sacarla), ni los ") +
		"paquetes (jh paquete bajar " + linea(org) + "/proyecto). Los datos de la organización: jh org exportar " + linea(org) + ".")
	return nil
}

// exportarYBajar usa la exportación que ya esté lista o en marcha, o pide una, espera y la baja a destino.
func (p *peticion) exportarYBajar(base, destino, nombre string) error {
	datos, err := p.api(http.MethodGet, base, nil, nil)
	if err != nil {
		return err
	}
	var mias pagina[exportacion]
	if json.Unmarshal(datos, &mias) != nil {
		return noSeEntiende()
	}
	var x exportacion
	for _, e := range mias.Data {
		if e.State == "ready" || e.State == "queued" || e.State == "running" {
			x = e
			break
		}
	}
	if x.ID == "" {
		if datos, err = p.api(http.MethodPost, base, nil, nil); err != nil {
			return err
		}
		if json.Unmarshal(datos, &x) != nil || x.ID == "" {
			return noSeEntiende()
		}
	}
	if strings.ContainsAny(x.ID, "/?#%.") {
		return noSeEntiende()
	}
	for esperado := time.Duration(0); x.State == "queued" || x.State == "running"; esperado += pasoExportacion {
		if esperado >= plazoExportacion {
			return fallo(salidaOtro, "Sigue preparándose: repite la orden más tarde.")
		}
		if err := p.e.Dormir(p.ctx, pasoExportacion); err != nil {
			return err
		}
		if datos, err = p.api(http.MethodGet, base+"/"+x.ID, nil, nil); err != nil {
			return err
		}
		if json.Unmarshal(datos, &x) != nil {
			return noSeEntiende()
		}
	}
	if x.State != "ready" {
		return fallo(salidaOtro, "La exportación quedó "+p.enClaraF(x.State)+" "+linea(x.Error))
	}
	return p.bajarUno(base+"/"+x.ID+"/file", destino, archivoVersion{Name: nombre, Size: x.Bytes, sinHuella: true})
}
