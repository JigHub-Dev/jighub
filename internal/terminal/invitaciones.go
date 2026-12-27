package terminal

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// rutaEnlaces es la de los enlaces de una organización o, con «organización/proyecto», la de un proyecto.
func (p *peticion) rutaEnlaces() (string, error) {
	if strings.Contains(p.args[0], "/") {
		ruta, err := p.proyecto(0)
		return ruta + "/invite-links", err
	}
	if s := p.args[0]; s == "" || s == "." || s == ".." || strings.ContainsAny(s, "?#%") {
		return "", uso("La organización se escribe con su nombre corto.")
	}
	return "/api/v1/orgs/" + url.PathEscape(p.args[0]) + "/invite-links", nil
}

func (p *peticion) enlaceCrear() error {
	ruta, err := p.rutaEnlaces()
	if err != nil {
		return err
	}
	cuerpo := map[string]any{"role": p.args[1]}
	if nota := p.valores["nota"]; nota != "" {
		cuerpo["note"] = nota
	}
	if dia := p.valores["acceso-hasta"]; dia != "" {
		if _, err := time.Parse("2006-01-02", dia); err != nil {
			return uso("--acceso-hasta es un día, AAAA-MM-DD.")
		}
		cuerpo["access_until"] = dia
	}
	for opcion, campo := range map[string]string{"usos": "uses", "horas": "hours"} {
		if v := p.valores[opcion]; v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 {
				return uso("--" + opcion + " es un número mayor que cero.")
			}
			cuerpo[campo] = n
		}
	}
	return hecho(p, http.MethodPost, ruta, nil, cuerpo, func(r struct {
		ID        string    `json:"id"`
		URL       string    `json:"url"`
		Role      string    `json:"role"`
		Uses      int       `json:"uses"`
		ExpiresAt time.Time `json:"expires_at"`
		Until     time.Time `json:"access_expires_at"`
	}) {
		p.di("%s", linea(r.URL))
		p.di("rol %s, %d usos, vence %s. La dirección solo se enseña ahora. id %s", p.enClaroRol(r.Role), r.Uses, r.ExpiresAt.UTC().Format("2006-01-02 15:04 UTC"), linea(r.ID))
		if !r.Until.IsZero() {
			p.di("El acceso que da caduca %s.", r.Until.UTC().Format("2006-01-02 15:04 UTC"))
		}
	})
}

func (p *peticion) enlaceLista() error {
	ruta, err := p.rutaEnlaces()
	if err != nil {
		return err
	}
	return leer(p, ruta, nil, func(rows []struct {
		ID      string    `json:"id"`
		Role    string    `json:"role"`
		Note    string    `json:"note"`
		State   string    `json:"state"`
		Uses    int       `json:"uses"`
		Used    int       `json:"used"`
		Joined  []string  `json:"joined"`
		Expires time.Time `json:"expires_at"`
		Until   string    `json:"access_expires_at"`
	}) {
		if len(rows) == 0 {
			p.di("No hay enlaces.")
		}
		for _, r := range rows {
			estado := p.enClaraF(r.State)
			switch r.State { // cuándo caducó o caduca; de los gastados y anulados no dice nada
			case "active":
				estado += p.tr(" (vence ") + r.Expires.UTC().Format("2006-01-02") + ")"
			case "expired":
				estado += p.tr(" (el ") + r.Expires.UTC().Format("2006-01-02") + ")"
			}
			p.di("%s  %s  %s  %d/%d  %s", linea(r.ID), p.enClaroRol(r.Role), estado, r.Used, r.Uses, linea(r.Note))
			if r.Until != "" {
				p.di("  su acceso caduca: %s", linea(r.Until))
			}
			if len(r.Joined) > 0 {
				p.di("  entraron: %s", linea(strings.Join(r.Joined, ", ")))
			}
		}
	})
}

func (p *peticion) enlaceAnular() error {
	ruta, err := p.rutaEnlaces()
	if err != nil {
		return err
	}
	id, err := uuid.Parse(p.args[1])
	if err != nil {
		return uso("El id es el que enseña «jh enlace lista».")
	}
	return hecho(p, http.MethodDelete, ruta+"/"+id.String(), nil, nil, func(struct{}) { p.di("Enlace anulado.") })
}
