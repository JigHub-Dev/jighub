package terminal

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type gastoEntrada struct {
	Key              string `json:"key"`
	Day              string `json:"day"`
	Model            string `json:"model"`
	InputTokens      int64  `json:"input_tokens"`
	OutputTokens     int64  `json:"output_tokens"`
	CacheReadTokens  int64  `json:"cache_read_tokens"`
	CacheWriteTokens int64  `json:"cache_write_tokens"`
	Change           uint64 `json:"change,omitempty"`
	Proposal         uint64 `json:"proposal,omitempty"`
	Task             string `json:"task,omitempty"`

	tramo *tramoClaude // al importar: la tarea de jig en que se gastó (gasto_cambios.go)
}

func (p *peticion) gastoRuta() (string, error) {
	ruta, err := p.proyecto(0)
	return ruta + "/token-usage", err
}

func (p *peticion) gastoVer() error {
	ruta, err := p.gastoRuta()
	if err != nil {
		return err
	}
	q := url.Values{}
	if v, ok := p.valores["dias"]; ok {
		n, err := numero(v, "--dias")
		if err != nil || n > 366 {
			return uso("--dias va de 1 a 366.")
		}
		q.Set("days", strconv.FormatUint(n, 10))
	}
	if v, ok := p.valores["cambio"]; ok {
		n, err := numero(strings.TrimPrefix(v, "@"), "--cambio")
		if err != nil {
			return err
		}
		q.Set("change", strconv.FormatUint(n, 10))
	}
	return hecho(p, http.MethodGet, ruta, q, nil, func(x struct {
		Total struct {
			Total int64 `json:"total_tokens"`
		} `json:"total"`
		Data []struct {
			Account string `json:"account"`
			Model   string `json:"model"`
			Input   int64  `json:"input_tokens"`
			Output  int64  `json:"output_tokens"`
			Read    int64  `json:"cache_read_tokens"`
			Write   int64  `json:"cache_write_tokens"`
			Total   int64  `json:"total_tokens"`
		} `json:"data"`
		Yield *struct {
			Total     gastoRinde   `json:"total"`
			Models    []gastoRinde `json:"models"`
			Accounts  []gastoRinde `json:"accounts"`
			Truncated bool         `json:"truncated"`
		} `json:"yield"`
		Standing *struct {
			Days      int        `json:"window_days"`
			Agents    []gastoPie `json:"agents"`
			Truncated bool       `json:"truncated"`
		} `json:"standing"`
	}) {
		for _, l := range x.Data {
			p.di("%s  %s  %d  (entrada %d, salida %d, caché leída %d, escrita %d)", linea(l.Account), linea(l.Model), l.Total, l.Input, l.Output, l.Read, l.Write)
		}
		p.di("Total: %d tokens.", x.Total.Total)
		if st := x.Standing; st != nil && len(st.Agents) > 0 {
			p.di("\nQué sigue en pie de cada agente (últimos %d días; en orden alfabético, no es una clasificación):", st.Days)
			for _, a := range st.Agents {
				p.di("  %s: %d tokens declarados, %d cambios entrados; %s; %s", linea(a.Account), a.Tokens, a.Changes, a.After7.texto(7), a.After30.texto(30))
			}
			if st.Truncated {
				p.di("  Hay demasiados cambios: solo cuentan los más recientes.")
			}
		}
		y := x.Yield
		if y == nil {
			return
		}
		p.di("\nCuánto rinde (lo declarado, no una medida: puede faltar gasto y el @N lo pone quien envía):")
		p.di("  %s", y.Total.texto())
		for _, f := range y.Models {
			p.di("  modelo %s: %s", linea(f.Name), f.texto())
		}
		for _, f := range y.Accounts {
			p.di("  enviado por %s: %s", linea(f.Name), f.texto())
		}
		if y.Truncated {
			p.di("Hay demasiado gasto para sumarlo entero: pide menos días.")
		}
	})
}

type gastoPlazo struct {
	Measured int  `json:"measured"`
	Standing int  `json:"standing"`
	FewData  bool `json:"few_data"`
}

func (g gastoPlazo) texto(dias int) string {
	if g.Measured == 0 {
		return fmt.Sprintf("a los %d días: aún ninguno los cumplió", dias)
	}
	s := fmt.Sprintf("a los %d días: %d de %d en pie", dias, g.Standing, g.Measured)
	if g.FewData {
		s += " (pocos datos)"
	}
	return s
}

// gastoPie es lo de un agente que sigue en pie.
type gastoPie struct {
	Account string     `json:"account"`
	Changes int        `json:"changes"`
	Tokens  int64      `json:"declared_tokens"`
	After7  gastoPlazo `json:"after_7_days"`
	After30 gastoPlazo `json:"after_30_days"`
}

// gastoRinde es una fila de lo gastado cruzado con lo que entró.
type gastoRinde struct {
	Name     string `json:"name"`
	Changes  int    `json:"changes"`
	Reverted int    `json:"reverted"`
	Tokens   int64  `json:"tokens"`
	Median   int64  `json:"median_tokens_per_change"`
	Undone   int64  `json:"reverted_tokens"`
	Other    int64  `json:"other_change_tokens"`
	Without  int64  `json:"unassigned_tokens"`
}

func (f gastoRinde) texto() string {
	var parte float64
	if todo := f.Tokens + f.Other + f.Without; todo > 0 {
		parte = float64(f.Without) * 100 / float64(todo)
	}
	return fmt.Sprintf("%d cambios entrados, %d tokens en ellos (mediana %d por cambio), %d revertidos (%d tokens), %d con otro @N, %d sin @N (%.1f %%)",
		f.Changes, f.Tokens, f.Median, f.Reverted, f.Undone, f.Other, f.Without, parte)
}

func (p *peticion) gastoCSV() error {
	ruta, err := p.gastoRuta()
	if err != nil {
		return err
	}
	q := url.Values{"format": {"csv"}}
	if v, ok := p.valores["dias"]; ok {
		n, err := numero(v, "--dias")
		if err != nil || n > 366 {
			return uso("--dias va de 1 a 366.")
		}
		q.Set("days", strconv.FormatUint(n, 10))
	}
	return p.bajarCortable(ruta, q, p.tr("Pide menos días con --dias N."))
}

func (p *peticion) gastoAnotar() error {
	ruta, err := p.gastoRuta()
	if err != nil {
		return err
	}
	e := gastoEntrada{Key: p.valores["clave"], Day: p.valores["dia"], Model: p.valores["modelo"], Task: p.valores["tarea"]}
	if e.Key == "" || e.Model == "" {
		return uso("Faltan --clave y --modelo.")
	}
	if e.Day == "" {
		e.Day = p.e.Ahora().Format(time.DateOnly)
	}
	for _, c := range []struct {
		opcion  string
		destino *int64
	}{{"entrada", &e.InputTokens}, {"salida", &e.OutputTokens}, {"cache-leida", &e.CacheReadTokens}, {"cache-escrita", &e.CacheWriteTokens}} {
		if v, ok := p.valores[c.opcion]; ok {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || n < 0 {
				return uso("--" + c.opcion + " es un número de tokens.")
			}
			*c.destino = n
		}
	}
	if v, ok := p.valores["cambio"]; ok {
		if e.Change, err = numero(strings.TrimPrefix(v, "@"), "--cambio"); err != nil {
			return err
		}
	}
	if v, ok := p.valores["propuesta"]; ok {
		if e.Proposal, err = numero(strings.TrimPrefix(v, "#"), "--propuesta"); err != nil {
			return err
		}
	}
	return hecho(p, http.MethodPost, ruta, nil, map[string]any{"entries": []gastoEntrada{e}}, func(struct{}) {
		p.di("Anotado. Se borra con «gasto borrar %s --clave %s».", linea(p.args[0]), linea(e.Key))
	})
}

func (p *peticion) gastoBorrar() error {
	ruta, err := p.gastoRuta()
	if err != nil {
		return err
	}
	q := url.Values{}
	if v, ok := p.valores["clave"]; ok {
		if v == "" {
			return uso("--clave va vacía.")
		}
		q.Set("key", v)
	}
	return hecho(p, http.MethodDelete, ruta, q, nil, func(x struct {
		Deleted int `json:"deleted"`
	}) {
		p.di("Borradas %d entradas.", x.Deleted)
	})
}
