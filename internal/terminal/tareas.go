package terminal

// Tareas en runners: las tareas y sus ejecuciones, registros y archivos, y lanzarlas, repetirlas y cancelarlas (GET …/tasks,
// …/task-runs y los POST). Órdenes, registros, archivos, nombres y detalles son contenido ajeno. Secretos, aceptar definiciones y
// autorizar máquinas no tienen orden: son de una persona, en la web.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"jighub/internal/ansi"
	"jighub/internal/logview"
	"jighub/internal/terminalid"
)

var nombreTarea = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

func ordenesTareas() []orden {
	return []orden{
		{ruta: "tareas", args: "<org/proyecto>", n: 1, hacer: (*peticion).tareas,
			ayuda: "Las tareas que declara jig.toml en la punta, con sus parámetros y cuáles puedes lanzar."},
		{ruta: "tarea ejecutar", args: "<org/proyecto> <tarea>", opts: "[--params JSON]", n: 2, valores: []string{"params"}, hacer: (*peticion).tareaEjecutar,
			ayuda: "Lanza una tarea sobre la punta. --params son sus parámetros, como {\"entorno\":\"pruebas\"}. Solo tareas sin secretos cuya definición aceptó\nquien administra. Pide project.land."},
		{ruta: "tarea repetir", args: "<org/proyecto> <id>", n: 2, hacer: (*peticion).tareaRepetir,
			ayuda: "Repite una ejecución: mismo @N y parámetros. Si la definición cambió desde entonces, no. Pide project.land."},
		{ruta: "tarea cancelar", args: "<org/proyecto> <id>", n: 2, hacer: (*peticion).tareaCancelar,
			ayuda: "Pide parar una ejecución que lanzaste tú. Pide project.land."},
		{ruta: "tarea borrar", args: "<org/proyecto> <id>", opts: "[--confirmar]", n: 2, marcas: []string{"confirmar"}, hacer: (*peticion).tareaBorrar,
			ayuda: "Borra una ejecución terminada, con su registro y sus archivos. No vuelve: solo una persona que administra el proyecto.\nSin --confirmar no borra nada."},
		{ruta: "tarea ejecuciones", args: "<org/proyecto>", opts: "[--tarea T] [--estado E] [--quien CUENTA] [--cambio @N] [--salio C] " + optPagina, n: 1,
			valores: append([]string{"tarea", "estado", "quien", "cambio", "salio"}, paginadas...), hacer: (*peticion).tareaEjecuciones,
			ayuda: "Las últimas ejecuciones de las tareas en runners. Se pueden acotar por tarea, estado (queued, running, ok, failed, canceled,\nexpired, lost), quién la lanzó, @N y cómo salió (--salio auto, manual, repeat, land, green, release o schedule). Solo miembros\ndel proyecto."},
		{ruta: "tarea ver", args: "<org/proyecto> <id>", n: 2, hacer: (*peticion).tareaVer,
			ayuda: "Una ejecución: su estado, el final del registro y sus archivos."},
		{ruta: "tarea registro", args: "<org/proyecto> <id>", opts: "[--seguir] [--max T] [--buscar T] [--desde N] [--lineas N] [--a ARCHIVO]", n: 2, valores: []string{"a", "buscar", "desde", "lineas", "max"}, marcas: []string{"seguir"}, sinJSON: true, hacer: (*peticion).tareaRegistro,
			ayuda: "El registro entero de una ejecución. Con --a lo guarda tal cual en un archivo nuevo. Con --buscar salen, numeradas, las líneas que lo\ncontengan (varias alternativas con «|», como \"error|FAIL|panic\") con dos de alrededor; con --desde y --lineas, ese tramo (--lineas\nsolo: las últimas). Con --seguir va saliendo según se escribe hasta que la ejecución acaba: sale con 0 si fue bien, 7 si falló y 9 si\nse acaba el tiempo (--max 90s, 30m, 2h; 30m sin él)."},
		{ruta: "tarea bajar", args: "<org/proyecto> <id>", opts: "[--en CARPETA] [--archivo RUTA]", n: 2, valores: []string{"en", "archivo"}, hacer: (*peticion).tareaBajar,
			ayuda: "Baja los archivos de una ejecución a la carpeta (o a la de --en), comprobando el SHA-256 de cada uno. No pisa nada."},
	}
}

type ejecucion struct {
	ID       string            `json:"id"`
	Task     string            `json:"task"`
	Tx       uint64            `json:"tx"`
	State    string            `json:"state"`
	Trigger  string            `json:"trigger"`
	By       string            `json:"by"`
	Runner   string            `json:"runner"`
	Params   map[string]string `json:"params"`
	Group    string            `json:"concurrency"`
	ExitCode *int              `json:"exit_code"`
	Detail   string            `json:"detail"`
	Created  time.Time         `json:"created_at"`
	URL      string            `json:"url"`
}

var estadoEjecucion = map[string]string{"queued": "esperando máquina", "running": "en marcha", "ok": "bien", "failed": "falló",
	"canceled": "cancelada", "expired": "caducó sin máquina", "lost": "se perdió la máquina"}

func (p *peticion) ejecucionLinea(x ejecucion) {
	estado, ok := estadoEjecucion[x.State]
	if !ok {
		estado = p.enClaraF(x.State)
	}
	estado = p.tr(estado)
	p.di("%s", partes(linea(x.ID), linea(x.Task), "@"+n10(x.Tx), estado, arroba(x.By), fecha(x.Created)))
}

// ejecucionPedida es la ejecución recién pedida: además, dónde verla y cómo aguardarla.
func (p *peticion) ejecucionPedida(x ejecucion) {
	p.ejecucionLinea(x)
	if x.URL != "" {
		p.di("%s", linea(x.URL))
	}
	p.di("Para aguardarla: %s esperar tarea %s %s", terminalid.Nombre, linea(p.args[0]), linea(x.ID))
}

// ejecucionRuta es la ruta de la ejecución que nombran los dos primeros argumentos.
func (p *peticion) ejecucionRuta() (string, error) {
	base, err := p.proyecto(0)
	if err != nil {
		return "", err
	}
	id, err := p.idArg(1)
	if err != nil {
		return "", err
	}
	return base + "/task-runs/" + id, nil
}

func (p *peticion) tareaBorrar() error {
	ruta, err := p.ejecucionRuta()
	if err != nil {
		return err
	}
	q := url.Values{}
	if p.marcas["confirmar"] {
		q.Set("confirm", "true")
	}
	return hecho(p, http.MethodDelete, ruta, q, nil, func(struct{}) { p.di("Borrada.") })
}

func (p *peticion) tareaEjecuciones() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	if v := p.valores["tarea"]; v != "" {
		q.Set("task", v)
	}
	if v := p.valores["estado"]; v != "" {
		q.Set("state", v)
	}
	if v := p.valores["salio"]; v != "" {
		q.Set("trigger", v)
	}
	if v := p.valores["quien"]; v != "" {
		q.Set("by", strings.TrimPrefix(v, "@"))
	}
	if v, ok := p.valores["cambio"]; ok {
		n, err := numero(strings.TrimPrefix(v, "@"), "--cambio")
		if err != nil {
			return err
		}
		q.Set("tx", fmt.Sprint(n))
	}
	hay := false
	err = lista(p, base+"/task-runs", q, "No hay ejecuciones.", func(x ejecucion) {
		hay = true
		p.ejecucionLinea(x)
	})
	if err == nil && hay && !p.json() {
		p.di("Una por dentro, con su registro y sus archivos: jh tarea ver %s <id>.", linea(p.args[0]))
	}
	return err
}

type archivoEjecucion struct {
	ID     string `json:"id"`
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type ejecucionDetalle struct {
	Run     ejecucion `json:"run"`
	Waiting *struct {
		Code   string `json:"code"`
		Reason string `json:"reason"`
	} `json:"waiting"`
	Diagnosis *struct {
		LastOKTx   uint64   `json:"last_ok_tx"`
		CompareURL string   `json:"compare_url"`
		Summary    []string `json:"summary"`
	} `json:"diagnosis"`
	Log    string             `json:"log"`
	LogCut bool               `json:"log_cut"`
	Files  []archivoEjecucion `json:"files"`
}

func (p *peticion) tareaVer() error {
	ruta, err := p.ejecucionRuta()
	if err != nil {
		return err
	}
	return leer(p, ruta, nil, func(x ejecucionDetalle) {
		r := x.Run
		p.ejecucionLinea(r)
		if x.Waiting != nil {
			p.di("No arranca: %s", linea(x.Waiting.Reason))
		}
		if r.Runner != "" {
			p.di("Máquina: %s", linea(r.Runner))
		}
		if r.Group != "" {
			p.di("Grupo de concurrencia: %s", linea(r.Group))
		}
		if r.ExitCode != nil {
			p.di("Salió con %d.", *r.ExitCode)
		}
		if r.Detail != "" {
			p.di("%s", linea(r.Detail))
		}
		if d := x.Diagnosis; d != nil {
			for _, frase := range d.Summary {
				p.di("Por qué pudo fallar: %s", linea(frase))
			}
			if d.CompareURL != "" {
				p.di("Lo que cambió desde la buena: jh comparar %s @%d @%d.", linea(p.args[0]), d.LastOKTx, r.Tx)
			}
		}
		nombres := make([]string, 0, len(r.Params))
		for k := range r.Params {
			nombres = append(nombres, k)
		}
		slices.Sort(nombres)
		for _, k := range nombres {
			p.di("Parámetro %s = %s", linea(k), linea(r.Params[k]))
		}
		for _, f := range x.Files {
			p.di("Archivo: %s (%d bytes)", linea(f.Path), f.Size)
		}
		if x.Log != "" {
			if x.LogCut {
				p.di("Final del registro (entero: «tarea registro»; para ir al error, «tarea registro … --buscar \"error|FAIL|panic\"»):")
			} else {
				p.di("Registro:")
			}
			p.cuerpo(ansi.Strip(x.Log))
		}
		switch r.State {
		case "queued", "running":
			p.di("Sin terminar. Para aguardar: jh esperar tarea %s %s; para ver el registro según sale: jh tarea registro %s %s --seguir.",
				linea(p.args[0]), linea(r.ID), linea(p.args[0]), linea(r.ID))
		case "failed":
			p.di("Para ir al error: jh tarea registro %s %s --buscar \"error|FAIL|panic\".", linea(p.args[0]), linea(r.ID))
		}
		if len(x.Files) > 0 {
			p.di("Para bajar los archivos: jh tarea bajar %s %s.", linea(p.args[0]), linea(r.ID))
		}
		p.di("%s", linea(r.URL))
	})
}

func (p *peticion) tareaRegistro() error {
	ruta, err := p.ejecucionRuta()
	if err != nil {
		return err
	}
	destino := p.valores["a"]
	tramo, pedido, err := p.tramoPedido()
	if err != nil {
		return err
	}
	if pedido && destino != "" {
		return uso("--a guarda el registro entero: no va con --buscar, --desde ni --lineas.")
	}
	if p.marcas["seguir"] {
		if pedido || destino != "" {
			return uso("--seguir no va con --a, --buscar, --desde ni --lineas.")
		}
		return p.tareaSeguir(ruta)
	}
	if _, hay := p.valores["max"]; hay {
		return uso("--max va con --seguir.")
	}
	datos, err := p.api(http.MethodGet, ruta+"/log", nil, nil)
	if err != nil {
		return err
	}
	if pedido {
		p.tramo(ansi.Strip(string(datos)), tramo)
		return nil
	}
	if destino == "" {
		p.cuerpo(ansi.Strip(string(datos)))
		return nil
	}
	f, err := os.OpenFile(destino, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return uso("No se pudo crear " + linea(destino) + " (¿ya existe?).")
	}
	_, err = io.WriteString(f, string(datos))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(destino) // lo creó esta orden: a medias estorbaría al repetirla
		return fallo(salidaOtro, "No se pudo escribir "+linea(destino)+".")
	}
	p.di("Guardado en %s.", linea(destino))
	return nil
}

// pasoSeguir es cada cuánto se mira un registro que se sigue.
const pasoSeguir = 10 * time.Second

// tareaSeguir enseña el registro según llega, hasta que la ejecución acaba o pasa --max.
func (p *peticion) tareaSeguir(ruta string) error {
	visto := ""
	return p.aguardar(func() (vistazo, error) {
		datos, err := p.api(http.MethodGet, ruta, nil, nil)
		if err != nil {
			return vistazo{}, err
		}
		var x ejecucionDetalle
		if json.Unmarshal(datos, &x) != nil || x.Run.State == "" {
			return vistazo{}, noSeEntiende()
		}
		v := vistazo{datos: datos, falta: p.tr("que termine la tarea"), paso: pasoSeguir, pinta: func() { p.ejecucionLinea(x.Run) }}
		switch x.Run.State {
		case "queued":
			v.falta = p.tr("que haya una máquina")
			if x.Waiting != nil {
				v.falta = linea(x.Waiting.Reason)
			}
			return v, nil
		case "running":
		case "ok":
			v.acabo = true
		default:
			v.acabo, v.err = true, fallo(salidaRechazo, "La tarea no salió bien: "+p.enClaraF(x.Run.State)+".")
		}
		registro, err := p.api(http.MethodGet, ruta+"/log", nil, nil)
		if err != nil {
			return vistazo{}, err
		}
		texto := ansi.Strip(string(registro))
		if !v.acabo { // la última línea puede venir a medias
			texto = texto[:strings.LastIndexByte(texto, '\n')+1]
		}
		p.cuerpo(logview.Fresh(visto, texto))
		visto = texto
		return v, nil
	})
}

// tramoPedido es el trozo del registro que piden --buscar, --desde y --lineas; con pedido falso no piden ninguno.
func (p *peticion) tramoPedido() (q logview.Query, pedido bool, err error) {
	for marca, valor := range map[string]*int{"desde": &q.From, "lineas": &q.MaxLines} {
		v, hay := p.valores[marca]
		if !hay {
			continue
		}
		n, err := numero(v, "--"+marca)
		if err != nil {
			return q, false, err
		}
		*valor, pedido = int(n), true
	}
	if q.Search, _ = p.valores["buscar"]; q.Search != "" {
		q.Context, pedido = 2, true
	}
	return q, pedido, nil
}

// tramo enseña ese trozo con sus números de línea y cómo seguir.
func (p *peticion) tramo(registro string, q logview.Query) {
	v := logview.Select(registro, q)
	switch {
	case v.Total == 0:
		p.di("El registro está vacío.")
		return
	case q.Search != "" && v.Matches == 0:
		p.di("Ninguna de las %d líneas casa con eso.", v.Total)
		return
	case len(v.Lines) == 0:
		p.di("El registro tiene %d líneas: no hay nada desde la %d.", v.Total, q.From)
		return
	}
	if q.Search != "" {
		p.di("Casan %d de %d líneas.", v.Matches, v.Total)
	} else {
		p.di("Líneas %d a %d de %d.", v.Lines[0].N, v.Lines[len(v.Lines)-1].N, v.Total)
	}
	p.cuerpo(v.Numbered())
	if v.Next > 0 {
		p.di("Sigue: --desde %d.", v.Next)
	}
}

func (p *peticion) tareaBajar() error {
	ruta, err := p.ejecucionRuta()
	if err != nil {
		return err
	}
	datos, err := p.api(http.MethodGet, ruta, nil, nil)
	if err != nil {
		return err
	}
	var x ejecucionDetalle
	if json.Unmarshal(datos, &x) != nil {
		return fallo(salidaServidor, "No entendimos la respuesta del servidor.")
	}
	dir := p.valores["en"]
	if dir == "" {
		dir = "."
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return uso("--en tiene que ser una carpeta que ya exista.")
	}
	solo, bajados := p.valores["archivo"], 0
	archivos := []archivoGuardado{}
	for _, a := range x.Files {
		if solo != "" && a.Path != solo {
			continue
		}
		// En la carpeta queda con su nombre suelto: la ruta que dio la máquina no decide dónde se escribe.
		nombre := path.Base(a.Path)
		if !nombreSuelto(nombre) || a.Size < 0 || strings.ContainsAny(a.ID, "/?#%.") {
			return fallo(salidaServidor, "El servidor dio un nombre o un tamaño de archivo que no se puede usar.")
		}
		destino := filepath.Join(dir, nombre)
		if _, err := os.Lstat(destino); err == nil {
			return uso("Ya existe " + linea(destino) + ": no se pisa.")
		}
		v := archivoVersion{Name: nombre, State: "ready", Size: a.Size, SHA256: a.SHA256}
		if err := p.bajarUno(ruta+"/files/"+url.PathEscape(a.ID), destino, v); err != nil {
			return err
		}
		p.diSinJSON("%s  %s", linea(strings.ToLower(a.SHA256)), linea(destino))
		archivos = append(archivos, archivoGuardado{Name: nombre, Path: destino, SHA256: strings.ToLower(a.SHA256)})
		bajados++
	}
	if bajados == 0 {
		return fallo(salidaNoExiste, "Esa ejecución no tiene ningún archivo que bajar con eso.")
	}
	return p.soltarJSON(map[string]any{"files": archivos})
}

func (p *peticion) tareas() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return leer(p, base+"/tasks", nil, func(x struct {
		Tx        uint64 `json:"tx"`
		Supported bool   `json:"supported"`
		Retention struct {
			RunDays  int `json:"run_days"`
			FileDays int `json:"file_days"`
		} `json:"retention"`
		Tasks []struct {
			Name    string   `json:"name"`
			Run     string   `json:"run"`
			Secrets []string `json:"secrets"`
			Problem string   `json:"problem"`
			CanRun  bool     `json:"can_run"`
			Warning string   `json:"warning"`
			Group   string   `json:"concurrency"`
			Replace bool     `json:"replace_waiting"`
			Needs   []string `json:"needs"`
			Waiting *struct {
				Reason  string   `json:"reason"`
				Changed []string `json:"changed"`
			} `json:"waiting_approval"`
			Params []struct {
				Name    string   `json:"name"`
				Default string   `json:"default"`
				Options []string `json:"options"`
			} `json:"params"`
		} `json:"tasks"`
	}) {
		if !x.Supported {
			p.di("El jig de esta instalación todavía no sabe de tareas.")
			return
		}
		if len(x.Tasks) == 0 {
			p.di("El proyecto no declara tareas.")
			return
		}
		p.di("Tareas en la punta, @%d.", x.Tx)
		p.di("Se guardan: ejecuciones y registros %d días, archivos %d.", x.Retention.RunDays, x.Retention.FileDays)
		for _, t := range x.Tasks {
			puede := p.tr("no la puedes lanzar")
			if t.CanRun {
				puede = p.tr("la puedes lanzar")
			}
			p.di("\n%s", partes(linea(t.Name), puede))
			p.cuerpo(t.Run)
			if len(t.Secrets) > 0 {
				p.di("  Usa secretos: la lanza una persona en la web.")
			}
			if t.Warning != "" {
				p.di("  Aviso: %s", linea(t.Warning))
			}
			if len(t.Needs) > 0 {
				p.di("  Antes tiene que salir bien en el mismo @N: %s", linea(strings.Join(t.Needs, ", ")))
			}
			if t.Group != "" {
				then := p.tr("la segunda espera")
				if t.Replace {
					then = p.tr("la nueva sustituye a la que espera")
				}
				p.di("  Una a la vez en el grupo %s: %s.", linea(t.Group), then)
			}
			if t.Problem != "" {
				p.di("  No se puede ejecutar: %s", linea(t.Problem))
			}
			if w := t.Waiting; w != nil {
				p.di("  Espera aprobación de una persona (web, en Tareas): %s", linea(w.Reason))
				if len(w.Changed) > 0 {
					p.di("  Cambió: %s", linea(strings.Join(w.Changed, ", ")))
				}
			}
			for _, a := range t.Params {
				p.di("  %s", partes(p.tr("Parámetro ")+linea(a.Name), p.tr("por omisión «")+linea(a.Default)+"»", linea(strings.Join(a.Options, " | "))))
			}
			if t.CanRun {
				p.di("  Lanzarla: jh tarea ejecutar %s %s", linea(p.args[0]), linea(t.Name))
			}
		}
	})
}

// pedirEjecucion manda un POST que contesta con una ejecución y la enseña.
func (p *peticion) pedirEjecucion(ruta string, cuerpo any) error {
	return hecho(p, http.MethodPost, ruta, nil, cuerpo, p.ejecucionPedida)
}

// lanzar es pedirEjecucion diciendo cómo seguir la que acaba de salir.
func (p *peticion) lanzar(ruta string, cuerpo any) error {
	return hecho(p, http.MethodPost, ruta, nil, cuerpo, func(x ejecucion) {
		p.ejecucionLinea(x)
		p.di("Para aguardar a que acabe: jh esperar tarea %s %s. Su registro: jh tarea registro %s %s.",
			linea(p.args[0]), linea(x.ID), linea(p.args[0]), linea(x.ID))
		p.paraDeshacer("tarea cancelar", p.args[0], x.ID)
	})
}

func (p *peticion) tareaEjecutar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	if !nombreTarea.MatchString(p.args[1]) {
		return uso("El nombre de una tarea son letras, números, guion y guion bajo.")
	}
	params := map[string]string{}
	if v, ok := p.valores["params"]; ok {
		if json.Unmarshal([]byte(v), &params) != nil {
			return uso("--params es un objeto JSON de textos, como {\"entorno\":\"pruebas\"}.")
		}
	}
	return p.lanzar(base+"/tasks/"+p.args[1]+"/run", map[string]any{"params": params})
}

func (p *peticion) tareaRepetir() error {
	ruta, err := p.ejecucionRuta()
	if err != nil {
		return err
	}
	return p.lanzar(ruta+"/repeat", nil)
}

func (p *peticion) tareaCancelar() error {
	ruta, err := p.ejecucionRuta()
	if err != nil {
		return err
	}
	return p.pedirEjecucion(ruta+"/cancel", nil)
}
