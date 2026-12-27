package terminal

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ---- exportar el proyecto entero ----

type exportacion struct {
	ID        string    `json:"id"`
	State     string    `json:"state"`
	Error     string    `json:"error"`
	Notes     []string  `json:"notes"`
	Bytes     int64     `json:"bytes"`
	CreatedAt time.Time `json:"created_at"`
	URL       string    `json:"url"` // solo al pedirla
}

func (p *peticion) proyectoExportar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, base+"/exports", nil, nil, func(x exportacion) {
		p.di("Exportación pedida: %s. Mira cómo va con «jh proyecto exportaciones %s».", linea(x.ID), linea(p.args[0]))
		if x.URL != "" {
			p.di("%s", linea(x.URL))
		}
	})
}

func (p *peticion) proyectoExportaciones() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, base+"/exports", q, "No has pedido ninguna exportación de este proyecto.", func(x exportacion) {
		p.di("%s  %s  %s  %d bytes %s", linea(x.ID), p.enClaraF(x.State), fecha(x.CreatedAt), x.Bytes, linea(x.Error))
		for _, n := range x.Notes {
			p.di("  %s", linea(n))
		}
	})
}

func (p *peticion) proyectoExportacionBajar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	id := p.args[1]
	if strings.ContainsAny(id, "/?#%.") {
		return uso("Ese no es un identificador de exportación.")
	}
	dir := p.valores["en"]
	if dir == "" {
		dir = "."
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return uso("--en tiene que ser una carpeta que ya exista.")
	}
	var bajada error
	err = leer(p, base+"/exports/"+id, nil, func(x exportacion) {
		if x.State != "ready" {
			bajada = fallo(salidaNoExiste, "Esa exportación no está lista: "+p.enClaraF(x.State)+" "+linea(x.Error))
			return
		}
		// El nombre lo arma jh: el del servidor no decide dónde se escribe.
		nombre := "proyecto-" + strings.ReplaceAll(p.args[0], "/", "-") + "-" + x.CreatedAt.UTC().Format("20060102-1504") + ".zip"
		destino := filepath.Join(dir, nombre)
		if _, err := os.Lstat(destino); err == nil {
			bajada = uso("Ya existe " + linea(destino) + ": no se pisa.")
			return
		}
		if bajada = p.bajarUno(base+"/exports/"+id+"/file", destino, archivoVersion{Name: nombre, Size: x.Bytes, sinHuella: true}); bajada == nil {
			p.di("%s", linea(destino))
			p.avisa(p.tr("Abre su LEEME.md: dice qué se recortó y cómo llevarte lo que no va (los paquetes: jh paquete bajar ") + linea(p.args[0]) + ").")
		}
	})
	if err != nil {
		return err
	}
	return bajada
}
