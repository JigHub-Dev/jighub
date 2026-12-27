package terminal

// Lo de `ajustes.json` que `org importar` monta solo: la revisión de las propuestas, los troncos y las referencias automáticas.
// Nunca afloja nada de lo que ya haya en el destino, lo corra quien lo corra; lo que además es de una persona lo niega el
// servidor a un agente. Lo que no se monta se dice para hacerlo a mano.

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
)

const mudanzaAjustesNombre = "ajustes.json"

type mudanzaAjustes struct {
	Propuestas *struct {
		Avisa      bool   `json:"avisa_sin_movimiento"`
		Dias       int    `json:"dias_sin_movimiento"`
		DiasCierre int    `json:"dias_para_cerrar"`
		Resueltas  bool   `json:"exige_conversaciones_resueltas"`
		Revision   bool   `json:"exige_revision"`
		Retira     bool   `json:"retira_el_visto_bueno_al_cambiar"`
		Vistos     int    `json:"vistos_buenos_minimos"`
		Pide       bool   `json:"pide_revision_a_responsables"`
		Recordar   int    `json:"recordar_revision_a_los_dias"`
		Etiquetas  string `json:"etiquetas_por_ruta"`
	} `json:"propuestas"`
	Troncos *struct {
		PorResponsable int      `json:"por_responsable"`
		Proposito      string   `json:"proposito_de_principal"`
		Marcadores     []string `json:"marcadores_protegidos"`
	} `json:"troncos"`
	Referencias []struct {
		Prefijo   string `json:"prefijo"`
		Direccion string `json:"direccion"`
	} `json:"referencias_automaticas"`
}

// mudanzaAjustesAparte son las claves de ajustes.json que no van a «a mano»: las que se montan aquí y las que ya trae el JSON
// de la organización (datos del proyecto y propiedades).
var mudanzaAjustesAparte = []string{"propuestas", "troncos", "referencias_automaticas", "proyecto", "propiedades"}

// mudanzaConAlgo dice si ese valor tiene algo que montar.
func mudanzaConAlgo(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case float64:
		return x != 0
	case []any:
		return len(x) > 0
	case map[string]any:
		for _, y := range x {
			if mudanzaConAlgo(y) {
				return true
			}
		}
		return false
	}
	return true
}

// mudanzaSinMontar son los apartados de ajustes.json que traen algo y no se montan solos; hay dice si el zip lo lleva.
func mudanzaSinMontar(z *zip.Reader) (nombres []string, hay bool) {
	datos, err := mudanzaLeer(z, mudanzaAjustesNombre, 4<<20)
	if err != nil || datos == nil {
		return nil, err != nil
	}
	var apartados map[string]any
	if json.Unmarshal(datos, &apartados) != nil {
		return nil, true
	}
	for nombre, v := range apartados {
		if !slices.Contains(mudanzaAjustesAparte, nombre) && mudanzaConAlgo(v) {
			nombres = append(nombres, strings.ReplaceAll(nombre, "_", " "))
		}
	}
	slices.Sort(nombres)
	return nombres, true
}

// ajusteNo apunta un ajuste que no se pudo poner. Lo que el servidor no deja a quien importa no es un fallo: queda a mano.
func (m *mudanza) ajusteNo(que string, err error) {
	var f *falla
	if errors.As(err, &f) && (f.estado == http.StatusForbidden || f.estado == http.StatusConflict || f.estado == http.StatusUnprocessableEntity) {
		m.aMano(m.p.tr("%s: ponlo tú (%s)."), que, f.msg)
		return
	}
	m.fallo(que, err)
}

func (m *mudanza) ajuste(que, metodo, ruta string, cuerpo any) {
	if _, err := m.pedir(metodo, ruta, cuerpo); err != nil {
		m.ajusteNo(que, err)
		return
	}
	m.listo("%s", que)
}

// leerAjuste lee lo que hay hoy en el destino; sin saberlo no se escribe nada.
func (m *mudanza) leerAjuste(que, ruta string, v any) bool {
	datos, err := m.pedir(http.MethodGet, ruta, nil)
	if err == nil && json.Unmarshal(datos, v) != nil {
		err = noSeEntiende()
	}
	if err != nil {
		m.ajusteNo(que, err)
		return false
	}
	return true
}

func (m *mudanza) dejado(ref string, que []string) {
	if len(que) > 0 {
		m.aMano(m.p.tr("%s: aquí se deja como está, para no aflojar ni pisar nada: %s."), ref, strings.Join(que, ", "))
	}
}

func (m *mudanza) ajustesRevision(ref, ruta string, a mudanzaAjustes) {
	src := a.Propuestas
	if src == nil {
		return
	}
	ruta += "/proposals/settings"
	var hay struct {
		Required   bool   `json:"review_required"`
		Dismiss    bool   `json:"review_dismiss_on_push"`
		Min        int    `json:"review_min"`
		AskOwners  bool   `json:"review_ask_owners"`
		LabelRules string `json:"label_rules"`
		Reminder   int    `json:"review_reminder_days"`
		Resolved   bool   `json:"require_resolved"`
		Stale      bool   `json:"stale_enabled"`
	}
	if !m.leerAjuste(ref+m.p.tr(": las reglas de revisión"), ruta, &hay) {
		return
	}
	var flojo []string
	// Uno por llamada: lo que el servidor niega a un agente no se lleva por delante lo demás.
	poner := func(que string, cuerpo map[string]any) { m.ajuste(ref+": "+que, http.MethodPut, ruta, cuerpo) }
	regla := func(que, campo string, origen, destino bool) {
		switch {
		case origen && !destino:
			poner(que, map[string]any{campo: true})
		case !origen && destino:
			flojo = append(flojo, que)
		}
	}
	regla(m.p.tr("exigir revisión"), "review_required", src.Revision, hay.Required)
	regla(m.p.tr("retirar el visto bueno al cambiar"), "review_dismiss_on_push", src.Retira, hay.Dismiss)
	regla(m.p.tr("exigir las conversaciones resueltas"), "require_resolved", src.Resueltas, hay.Resolved)
	regla(m.p.tr("pedir revisión a los responsables"), "review_ask_owners", src.Pide, hay.AskOwners)
	switch {
	case src.Vistos > max(hay.Min, 1):
		poner(m.p.tr("vistos buenos mínimos"), map[string]any{"review_min": src.Vistos})
	case max(src.Vistos, 1) < hay.Min:
		flojo = append(flojo, m.p.tr("vistos buenos mínimos"))
	}
	switch {
	case src.Etiquetas == "" || src.Etiquetas == hay.LabelRules:
	case hay.LabelRules == "":
		poner(m.p.tr("etiquetas automáticas por ruta"), map[string]any{"label_rules": src.Etiquetas})
	default:
		flojo = append(flojo, m.p.tr("etiquetas automáticas por ruta"))
	}
	switch {
	case src.Recordar <= 0 || src.Recordar == hay.Reminder:
	case hay.Reminder == 0:
		poner(m.p.tr("recordar las revisiones pendientes"), map[string]any{"review_reminder_days": src.Recordar})
	default:
		flojo = append(flojo, m.p.tr("recordar las revisiones pendientes"))
	}
	// Cerrar lo que no se mueve solo se enciende donde no lo está: sus plazos no se pisan.
	if src.Avisa && !hay.Stale {
		poner(m.p.tr("cerrar propuestas sin movimiento"), map[string]any{"stale_enabled": true, "stale_days": src.Dias, "stale_close_days": src.DiasCierre})
	}
	m.dejado(ref, flojo)
}

func (m *mudanza) ajustesTroncos(ref, ruta string, a mudanzaAjustes) {
	src := a.Troncos
	if src == nil {
		return
	}
	var hay struct {
		PerOwner int    `json:"per_owner"`
		Purpose  string `json:"principal_purpose"`
	}
	if m.leerAjuste(ref+m.p.tr(": los ajustes de troncos"), ruta+"/trunk-settings", &hay) {
		cuerpo := map[string]any{}
		var flojo []string
		switch {
		case src.PorResponsable > 0 && src.PorResponsable < hay.PerOwner:
			cuerpo["per_owner"] = src.PorResponsable
		case src.PorResponsable > hay.PerOwner:
			flojo = append(flojo, m.p.tr("el cupo de troncos por responsable"))
		}
		switch {
		case src.Proposito == "" || src.Proposito == hay.Purpose:
		case hay.Purpose == "":
			cuerpo["principal_purpose"] = src.Proposito
		default:
			flojo = append(flojo, m.p.tr("el propósito de principal"))
		}
		if len(cuerpo) > 0 {
			m.ajuste(ref+m.p.tr(": ajustes de troncos"), http.MethodPatch, ruta+"/trunk-settings", cuerpo)
		}
		m.dejado(ref, flojo)
	}
	if len(src.Marcadores) == 0 {
		return
	}
	var marcadores struct {
		Patterns []string `json:"patterns"`
	}
	if !m.leerAjuste(ref+m.p.tr(": los marcadores protegidos"), ruta+"/protected-markers", &marcadores) {
		return
	}
	// Se suman a los que haya: la lista que se envía nunca quita ninguno.
	todos := slices.Clone(marcadores.Patterns)
	for _, x := range src.Marcadores {
		if !slices.Contains(todos, x) {
			todos = append(todos, x)
		}
	}
	if len(todos) > len(marcadores.Patterns) {
		m.ajuste(ref+": marcadores protegidos", http.MethodPut, ruta+"/protected-markers", map[string]any{"patterns": todos})
	}
}

func (m *mudanza) ajustesReferencias(ref, ruta string, a mudanzaAjustes) {
	if len(a.Referencias) == 0 {
		return
	}
	ruta += "/autolinks"
	hay, _, err := enteras[struct {
		Prefix   string `json:"prefix"`
		Template string `json:"url_template"`
	}](m.p, ruta)
	if err != nil {
		m.ajusteNo(ref+m.p.tr(": las referencias automáticas"), err)
		return
	}
	ya := map[string]string{}
	for _, x := range hay {
		ya[strings.ToLower(x.Prefix)] = x.Template
	}
	var distintas []string
	for _, x := range a.Referencias {
		switch direccion, esta := ya[strings.ToLower(x.Prefijo)]; {
		case !esta:
			m.ajuste(ref+m.p.tr(": la referencia ")+x.Prefijo, http.MethodPost, ruta, map[string]string{"prefix": x.Prefijo, "url_template": x.Direccion})
		case direccion != x.Direccion:
			distintas = append(distintas, m.p.tr("la referencia ")+x.Prefijo)
		}
	}
	m.dejado(ref, distintas)
}

// ajustes monta lo que se puede del ajustes.json de su zip.
func (m *mudanza) ajustes(slug, ruta string, z *zip.Reader) {
	ref := m.destino + "/" + slug
	datos, err := mudanzaLeer(z, mudanzaAjustesNombre, 4<<20)
	if err == nil && datos == nil {
		return
	}
	var a mudanzaAjustes
	if err == nil && json.Unmarshal(datos, &a) != nil {
		err = errors.New("ajustes.json no se entiende")
	}
	if err != nil {
		m.fallo("los ajustes de "+ref, err)
		return
	}
	m.ajustesRevision(ref, ruta, a)
	m.ajustesTroncos(ref, ruta, a)
	m.ajustesReferencias(ref, ruta, a)
}
