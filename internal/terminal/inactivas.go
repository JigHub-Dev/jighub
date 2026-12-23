package terminal

// «jh discusion inactividad»: los plazos del cierre de discusiones sin actividad (GET y PUT …/discussion-inactivity).

import "net/http"

var ordenDiscusionInactividad = orden{ruta: "discusion inactividad", args: "<org/proyecto>", opts: "[--dias N [--cierre M]] [--apagar]", n: 1,
	valores: []string{"dias", "cierre"}, marcas: []string{"apagar"}, hacer: (*peticion).discusionInactividad,
	ayuda: "Cierre de discusiones sin actividad, apagado como viene. Sin opciones lo dice. Con --dias N (7 a 365) avisa a los N días sin actividad y\ncierra como desactualizada M días después (--cierre, 14 sin decirlo); --apagar lo quita. Lo cambia una persona que mantiene el proyecto."}

func (p *peticion) discusionInactividad() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	dias, cierre := p.valores["dias"], p.valores["cierre"]
	if p.marcas["apagar"] && (dias != "" || cierre != "") {
		return uso("--apagar va solo.")
	}
	if cierre != "" && dias == "" {
		return uso("--cierre va con --dias.")
	}
	metodo, cuerpo := http.MethodGet, any(nil)
	switch {
	case p.marcas["apagar"]:
		metodo, cuerpo = http.MethodPut, map[string]int{"days": 0}
	case dias != "":
		n, err := numero(dias, "--dias")
		if err != nil {
			return err
		}
		in := map[string]int{"days": int(n)}
		if cierre != "" {
			m, err := numero(cierre, "--cierre")
			if err != nil {
				return err
			}
			in["close_days"] = int(m)
		}
		metodo, cuerpo = http.MethodPut, in
	}
	return hecho(p, metodo, base+"/discussion-inactivity", nil, cuerpo, func(d struct {
		Enabled   bool `json:"enabled"`
		Days      int  `json:"days"`
		CloseDays int  `json:"close_days"`
	}) {
		if !d.Enabled {
			p.di("Apagado: las discusiones sin actividad no se cierran solas.")
			return
		}
		p.di("Aviso a los %d días sin actividad; se cierra como desactualizada %d días después si nadie escribe.", d.Days, d.CloseDays)
	})
}
