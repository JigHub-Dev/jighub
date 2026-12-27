package terminal

// La ficha de «cambio ver»: quién, por qué, qué comprobó el servidor, si sigue en pie y con qué otros @N se relaciona.

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"jighub/internal/declarado"
	"jighub/internal/espera"
	"jighub/internal/firmado"
	"jighub/internal/terminalid"
)

type enlaceCambio struct {
	Kind   string `json:"kind"`
	Tx     uint64 `json:"tx"`
	Motive string `json:"motive"`
}

type cambioDetalle struct {
	Tx        uint64     `json:"tx"`
	Kind      string     `json:"kind"`
	Agent     string     `json:"agent"`
	Human     string     `json:"human"`
	Reverts   uint64     `json:"reverts"`
	CreatedAt *time.Time `json:"created_at"`
	URL       string     `json:"url"`
	Review    string     `json:"review"`
	Says      struct {
		Motive string `json:"motive"`
		Task   string `json:"task"`
		Notes  string `json:"notes"`
	} `json:"agent_says"`
	Saw struct {
		Check *struct {
			Command string `json:"command"`
		} `json:"check"`
		Verified   json.RawMessage `json:"verified"`
		RevertedBy json.RawMessage `json:"reverted_by"`
		ApprovedBy json.RawMessage `json:"approved_by"`
		Warnings   []string        `json:"warnings"`
	} `json:"server_saw"`
	Files []struct {
		Path    string `json:"path"`
		OldPath string `json:"old_path"`
		Op      string `json:"op"`
	} `json:"changed_files"`
	Links struct {
		In  []enlaceCambio `json:"in"`
		Out []enlaceCambio `json:"out"`
	} `json:"links"`
	JigNotes []struct {
		Kind     string `json:"kind"`
		Agent    string `json:"agent"`
		Text     string `json:"text"`
		Resolved bool   `json:"resolved"`
	} `json:"jig_notes"`
	Next             *string `json:"next_cursor"`
	declarado.Campos         // solo en un cambio subido con jig
	firmado.Otros            // en lo unido desde una propuesta
}

// paginasDeArchivos son las páginas de archivos que sigue «cambio ver»: 2000 archivos.
const paginasDeArchivos = 20

// cambioEntero es la ficha con todos los archivos: la API los da por páginas.
func (p *peticion) cambioEntero(ruta string, q url.Values) error {
	q.Set("limit", "100")
	var todo cambioDetalle
	for n := range paginasDeArchivos {
		datos, err := p.api(http.MethodGet, ruta, q, nil)
		if err != nil {
			return err
		}
		var c cambioDetalle
		if json.Unmarshal(datos, &c) != nil {
			return fallo(salidaServidor, "El servidor contestó algo que no se entiende.")
		}
		if n == 0 {
			todo = c
		} else {
			todo.Files, todo.Next = append(todo.Files, c.Files...), c.Next
		}
		if c.Next == nil || *c.Next == "" {
			break
		}
		q.Set("cursor", *c.Next)
	}
	p.cambioFicha(todo)
	return nil
}

func (p *peticion) cambioFicha(c cambioDetalle) {
	quien := linea(c.Junto(c.Agent))
	if c.Human != "" && c.Human != c.Agent {
		quien += p.tr(" (de ") + linea(c.Human) + ")"
	}
	cuando := ""
	if c.CreatedAt != nil {
		cuando = fecha(*c.CreatedAt)
	}
	p.di("%s", partes("@"+n10(c.Tx), linea(c.Kind), quien, cuando, p.enClaraF(c.Review)))
	if c.Origen != nil {
		p.di("Estado: declarado. Agente, tarea, motivo, fecha y notas: %s.", declarado.Aviso)
		for _, f := range c.Faltan() {
			p.di("%s", f)
		}
		for _, d := range c.Datos() {
			p.cuerpo(p.tr("Declara el origen, ") + d)
		}
	}
	p.di("El agente dice: %s", p.motivoCorto(c.Says.Motive))
	if c.Says.Task != "" {
		p.di("Tarea: %s", linea(c.Says.Task))
	}
	p.cuerpo(c.Says.Notes)
	if c.Reverts > 0 {
		p.di("Deshace @%s.", n10(c.Reverts))
	}
	var revertidoEn uint64
	if n, err := strconv.ParseUint(strings.TrimSpace(string(c.Saw.RevertedBy)), 10, 64); err == nil && n > 0 {
		revertidoEn = n
		p.di("Revertido por @%s: ya no está en la punta.", n10(n))
		if t := p.valores["tronco"]; t == "" || t == "principal" {
			p.di("Por qué, con el registro de la prueba: %s verificacion por-que %s --cambio @%s.", terminalid.Nombre, linea(p.args[0]), n10(c.Tx))
		}
		if t := p.valores["tronco"]; !strings.HasPrefix(t, "propuesta/") {
			p.comoReponer("", p.args[0], t, c.Tx, n)
		} else {
			p.di("Con jig: jig reapply @%s", n10(c.Tx))
		}
	}
	if k := c.Saw.Check; k != nil && k.Command != "" {
		p.di("El servidor compiló antes de unirlo: %s", linea(k.Command))
	}
	for _, w := range c.Saw.Warnings {
		p.di("Aviso al entrar: %s", linea(w))
	}
	// Un verde que ya lleva la reversión probó el árbol sin este cambio: no dice nada de él.
	var verde struct {
		GreenTx uint64 `json:"green_tx"`
	}
	_ = json.Unmarshal(c.Saw.Verified, &verde)
	sinEl := revertidoEn != 0 && verde.GreenTx >= revertidoEn
	if v := strings.TrimSpace(string(c.Saw.Verified)); !sinEl && v != "" && v != "null" {
		p.di("Verificado por el servidor.")
	} else if revertidoEn == 0 && c.Origen == nil && p.retenidoEnRojo(c.Tx) {
		p.di("En rojo: falló las pruebas y el servidor no lo revierte solo; lo decide quien puede entrar cambios. Lo que dijeron: %s verificacion por-que %s --cambio @%s.", terminalid.Nombre, linea(p.args[0]), n10(c.Tx))
	} else if revertidoEn == 0 && c.Origen == nil { // de lo declarado no se dice ni verde ni «sin verificar»
		p.di("Sin verificar todavía. Si las pruebas ya corrieron, lo que dijeron: %s verificacion por-que %s --cambio @%s.", terminalid.Nombre, linea(p.args[0]), n10(c.Tx))
	}
	var aprobo string
	if json.Unmarshal(c.Saw.ApprovedBy, &aprobo) == nil && aprobo != "" {
		p.di("Aprobado por %s.", linea(aprobo))
	}
	for _, n := range c.JigNotes {
		estado := ""
		if n.Resolved {
			estado = p.tr("(cerrada)")
		}
		p.di("Nota en jig: %s", partes(linea(n.Kind), linea(n.Agent), estado, linea(n.Text)))
	}
	for _, x := range c.Links.Out {
		p.di("Enlaza (%s) con @%s %s", linea(x.Kind), n10(x.Tx), p.motivoCorto(x.Motive))
	}
	for _, x := range c.Links.In {
		p.di("Lo enlaza (%s) @%s %s", linea(x.Kind), n10(x.Tx), p.motivoCorto(x.Motive))
	}
	for _, f := range c.Files {
		ruta := linea(f.Path)
		if f.OldPath != "" {
			ruta += " (antes " + linea(f.OldPath) + ")"
		}
		p.di("%s", partes(linea(f.Op), ruta))
	}
	if c.Next != nil && *c.Next != "" {
		p.di("Hay más archivos de los que se listan aquí.")
	}
	if c.URL != "" {
		p.di("%s", linea(c.URL))
	}
}

// retenidoEnRojo dice si el verificador sospecha de @tx, que sigue rompiendo las pruebas, y lo deja a una persona. Solo en
// principal; si no se puede saber, no.
func (p *peticion) retenidoEnRojo(tx uint64) bool {
	if t := p.valores["tronco"]; t != "" && t != "principal" {
		return false
	}
	base, err := p.proyecto(0)
	if err != nil {
		return false
	}
	datos, err := p.api(http.MethodGet, base+"/verification", nil, nil)
	var x espera.Verificacion
	if err != nil || json.Unmarshal(datos, &x) != nil {
		return false
	}
	for _, h := range x.Held {
		if h.Tx == tx && h.StillRed {
			return true
		}
	}
	return false
}
