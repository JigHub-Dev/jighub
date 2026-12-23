package terminal

// Lo que pasa después del land: el tronco, su conversación, las revisiones, las aprobaciones de zona y los avisos.

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

func (p *peticion) quien() error {
	s, err := p.sesionVigente("")
	if err != nil {
		return err
	}
	return leer(p, "/api/v1/user", nil, func(u cuenta) {
		p.di("@%s (%s) en %s", linea(u.Handle), linea(u.Kind), s.Servidor)
		if u.Token == nil {
			return
		}
		p.di("Permisos: %s", linea(strings.Join(u.Token.Permissions, " ")))
		if n := len(u.Token.ProjectIDs); n > 0 {
			p.di("Proyectos a los que llega: %d.", n)
		}
		if !u.Token.ExpiresAt.IsZero() && s.Clase == claseToken {
			p.di("El token vence el %s.", fecha(u.Token.ExpiresAt))
		}
	})
}

func (p *peticion) avisos() error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	if p.marcas["hechos"] {
		q.Set("done", "true")
	}
	type aviso struct {
		ID      string `json:"id"`
		Urgency string `json:"urgency"`
		State   string `json:"state"`
		Title   string `json:"title"`
		Body    string `json:"body"`
		URL     string `json:"url"`
		Project string `json:"project"`
		Count   int    `json:"count"`
	}
	return lista(p, "/api/v1/user/notifications", q, "No tienes avisos sin atender.", func(a aviso) {
		veces := ""
		if a.Count > 1 {
			veces = "x" + strconv.Itoa(a.Count)
		}
		p.di("[%s] %s", linea(a.ID), partes(linea(a.Urgency), linea(a.State), linea(a.Project), linea(a.Title), veces))
		if a.URL != "" {
			p.di("  %s", linea(a.URL))
		}
	})
}

// avisoMarca cambia el estado de un aviso propio.
func (p *peticion) avisoMarca(estado string) error {
	n, err := p.idArg(0)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPut, "/api/v1/user/notifications/"+n, nil, map[string]any{"state": estado},
		func(r struct {
			State string `json:"state"`
		}) {
			p.di("Aviso %s: %s.", n, linea(r.State))
		})
}

func (p *peticion) avisoHecho() error { return p.avisoMarca("hecha") }
func (p *peticion) avisoVisto() error { return p.avisoMarca("vista") }

// ---- tronco ----

func (p *peticion) cambioRuta() (string, error) {
	base, err := p.proyecto(0)
	if err != nil {
		return "", err
	}
	n, err := p.cambioArg(1)
	return base + "/changes/" + n, err
}

type cambio struct {
	Tx        uint64    `json:"tx"`
	Kind      string    `json:"kind"`
	Agent     string    `json:"agent"`
	Motive    string    `json:"motive"`
	Task      string    `json:"task"`
	Files     int       `json:"files"`
	CreatedAt time.Time `json:"created_at"`
	Review    string    `json:"review"`
	Comments  int       `json:"comments"`
}

func (p *peticion) cambios() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	if v := p.valores["agente"]; v != "" {
		q.Set("agent", v)
	}
	return lista(p, base+"/changes", q, "No hay cambios.", func(c cambio) {
		p.di("%s", partes("@"+n10(c.Tx), fecha(c.CreatedAt), linea(c.Agent), linea(c.Motive), linea(c.Review)))
	})
}

type diffAPI struct {
	Files []struct {
		Path string `json:"path"`
		Op   string `json:"op"`
		Note string `json:"note"`
		Diff string `json:"diff"`
	} `json:"files"`
}

func (p *peticion) cambioVer() error {
	ruta, err := p.cambioRuta()
	if err != nil {
		return err
	}
	archivo, delArchivo := p.valores["archivo"]
	if p.marcas["diff"] || delArchivo {
		q := url.Values{}
		if delArchivo {
			q.Set("path", archivo)
		}
		return leer(p, ruta+"/diff", q, func(d diffAPI) {
			for _, f := range d.Files {
				p.di("%s", partes(linea(f.Op), linea(f.Path), linea(f.Note)))
				p.cuerpo(f.Diff)
			}
		})
	}
	type detalle struct {
		Tx    uint64 `json:"tx"`
		Kind  string `json:"kind"`
		Agent struct {
			Motive string `json:"motive"`
			Task   string `json:"task"`
			Notes  string `json:"notes"`
		} `json:"agent_says"`
		Server struct {
			Agent string `json:"agent"`
		} `json:"server_saw"`
		Files []struct {
			Path string `json:"path"`
			Op   string `json:"op"`
		} `json:"changed_files"`
		Next *string `json:"next_cursor"`
	}
	return leer(p, ruta, nil, func(c detalle) {
		p.di("%s", partes("@"+n10(c.Tx), linea(c.Kind), linea(c.Server.Agent)))
		p.di("El agente dice: %s", linea(c.Agent.Motive))
		if c.Agent.Task != "" {
			p.di("Tarea: %s", linea(c.Agent.Task))
		}
		p.cuerpo(c.Agent.Notes)
		for _, f := range c.Files {
			p.di("%s", partes(linea(f.Op), linea(f.Path)))
		}
		if c.Next != nil && *c.Next != "" {
			p.di("Hay más archivos (míralos con --diff --json).")
		}
	})
}

func (p *peticion) cambioComentarios() error {
	ruta, err := p.cambioRuta()
	if err != nil {
		return err
	}
	return p.conversacion(ruta)
}

func (p *peticion) cambioComentar() error {
	ruta, err := p.cambioRuta()
	if err != nil {
		return err
	}
	return p.comentar(ruta)
}

// ---- revisiones ----

func (p *peticion) revisiones() error {
	ruta, err := p.cambioRuta()
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	type revision struct {
		ID         string    `json:"id"`
		State      string    `json:"state"`
		Reviewer   string    `json:"reviewer"`
		Body       string    `json:"body"`
		CreatedAt  time.Time `json:"created_at"`
		Open       bool      `json:"open"`
		Resolution string    `json:"resolution"`
	}
	return lista(p, ruta+"/reviews", q, "Ese cambio no tiene revisiones.", func(r revision) {
		abierta := ""
		if r.Open {
			abierta = "abierto"
		}
		p.di("%s", partes(linea(r.State), arroba(r.Reviewer), fecha(r.CreatedAt), abierta, linea(r.ID)))
		p.cuerpo(r.Body)
		if r.Resolution != "" {
			p.di("  Resuelto: %s", linea(r.Resolution))
		}
	})
}

func (p *peticion) revisar() error {
	ruta, err := p.cambioRuta()
	if err != nil {
		return err
	}
	ok, reparo := p.marcas["ok"], p.marcas["reparo"]
	if ok == reparo {
		return uso("Di qué viste: --ok o --reparo (uno de los dos).")
	}
	texto, err := p.texto("texto", reparo)
	if err != nil {
		return err
	}
	in := map[string]string{"state": "ok", "body": texto}
	if reparo {
		in["state"] = "concern"
	}
	type hecha struct {
		ID    string `json:"id"`
		State string `json:"state"`
	}
	return hecho(p, http.MethodPost, ruta+"/reviews", nil, in, func(h hecha) { p.di("Revisión guardada (%s): %s", linea(h.State), linea(h.ID)) })
}

func (p *peticion) revisionResolver() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	id, err := p.idArg(1)
	if err != nil {
		return err
	}
	texto, err := p.texto("texto", true)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, base+"/reviews/"+url.PathEscape(id)+"/resolve", nil, map[string]string{"resolution": texto},
		func(struct{}) { p.di("Reparo resuelto.") })
}

// ---- aprobaciones de zona ----

func (p *peticion) aprobaciones() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	type aprobacion struct {
		ID         string   `json:"id"`
		State      string   `json:"state"`
		Agent      string   `json:"agent"`
		Motive     string   `json:"motive"`
		Zones      []string `json:"zones"`
		BaseTx     uint64   `json:"base_tx"`
		FilesTotal int      `json:"files_total"`
		Paths      []struct {
			Path   string `json:"path"`
			Op     string `json:"op"`
			Secret bool   `json:"secret_like"`
		} `json:"paths"`
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	q.Set("state", "pending") // las decididas no esperan nada
	return lista(p, base+"/approvals", q, "No hay nada esperando aprobación.", func(a aprobacion) {
		p.di("%s", partes(linea(a.ID), linea(a.State), linea(a.Agent), linea(a.Motive), "sobre @"+n10(a.BaseTx), "zonas: "+linea(strings.Join(a.Zones, " "))))
		for _, f := range a.Paths {
			secreto := ""
			if f.Secret {
				secreto = "(parece un secreto)"
			}
			p.di("  %s", partes(linea(f.Op), linea(f.Path), secreto))
		}
		if resto := a.FilesTotal - len(a.Paths); resto > 0 {
			p.di("  y %d archivos más", resto)
		}
	})
}

func (p *peticion) aprobacionRuta() (string, error) {
	base, err := p.proyecto(0)
	if err != nil {
		return "", err
	}
	id, err := p.idArg(1)
	return base + "/approvals/" + url.PathEscape(id), err
}

func (p *peticion) aprobar() error {
	ruta, err := p.aprobacionRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta+"/approve", nil, nil, func(struct{}) { p.di("Aprobado.") })
}

func (p *peticion) rechazar() error {
	ruta, err := p.aprobacionRuta()
	if err != nil {
		return err
	}
	motivo := p.valores["motivo"]
	if strings.TrimSpace(motivo) == "" {
		return uso("Falta --motivo.")
	}
	return hecho(p, http.MethodPost, ruta+"/reject", nil, map[string]string{"reason": motivo}, func(struct{}) { p.di("Rechazado.") })
}

// ---- versiones ----

type version struct {
	Tag        string    `json:"tag"`
	Title      string    `json:"title"`
	State      string    `json:"state"`
	Prerelease bool      `json:"prerelease"`
	Tx         uint64    `json:"tx"`
	Published  time.Time `json:"published_at"`
	URL        string    `json:"url"`
	Notes      string    `json:"notes"`
	Assets     []struct {
		Name        string `json:"name"`
		State       string `json:"state"`
		Size        int64  `json:"size"`
		DownloadURL string `json:"download_url"`
		SHA256      string `json:"sha256"`
	} `json:"assets"`
}

func (p *peticion) versionLinea(v version) {
	previa := ""
	if v.Prerelease {
		previa = "previa"
	}
	p.di("%s", partes(linea(v.Tag), linea(v.State), previa, "@"+n10(v.Tx), fecha(v.Published), linea(v.Title)))
}

func (p *peticion) versiones() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, base+"/releases", q, "No hay versiones.", p.versionLinea)
}

// etiquetaRuta es /releases/<etiqueta>; la etiqueta puede ser cualquier cosa que jighub acepte, así que va escapada.
func (p *peticion) etiquetaRuta() (string, error) {
	base, err := p.proyecto(0)
	if err != nil {
		return "", err
	}
	tag := p.args[1]
	if slices.Contains([]string{"", ".", ".."}, tag) {
		return "", uso("Esa etiqueta no vale.")
	}
	return base + "/releases/" + url.PathEscape(tag), nil
}

func (p *peticion) versionVer() error {
	ruta, err := p.etiquetaRuta()
	if err != nil {
		return err
	}
	if p.args[1] == "ultima" {
		ruta = strings.TrimSuffix(ruta, "ultima") + "latest"
	}
	return leer(p, ruta, nil, func(v version) {
		p.versionLinea(v)
		p.di("%s", linea(v.URL))
		p.cuerpo(v.Notes)
		for _, a := range v.Assets {
			p.di("%s", partes(linea(a.Name), linea(a.State), strconv.FormatInt(a.Size, 10)+" bytes", linea(a.SHA256)))
			p.di("  %s", linea(a.DownloadURL))
		}
	})
}

func (p *peticion) versionCrear() error {
	ruta, err := p.etiquetaRuta()
	if err != nil {
		return err
	}
	notas, hay := p.valores["notas"]
	if de, ok := p.valores["notas-de"]; ok {
		if hay {
			return uso("Usa --notas o --notas-de, no los dos.")
		}
		if notas, err = p.leerArchivo(de, maxTexto); err != nil {
			return err
		}
	}
	in := map[string]any{"tag": p.args[1], "title": p.valores["titulo"], "notes": notas, "prerelease": p.marcas["previa"], "publish": p.marcas["publicar"]}
	if c := p.valores["cambio"]; c != "" {
		n, err := numero(strings.TrimPrefix(c, "@"), "--cambio")
		if err != nil {
			return err
		}
		in["tx"] = n
	}
	return hecho(p, http.MethodPost, ruta[:strings.LastIndex(ruta, "/")], nil, in, func(v version) {
		p.di("Creada la versión %s (%s) en @%d: %s", linea(v.Tag), linea(v.State), v.Tx, linea(v.URL))
	})
}

func (p *peticion) versionNotas() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	in := map[string]any{"tag": p.valores["version"], "previous_tag": p.valores["desde"]}
	if c := p.valores["cambio"]; c != "" {
		if p.valores["version"] != "" {
			return uso("Usa --version o --cambio, no los dos.")
		}
		n, err := numero(strings.TrimPrefix(c, "@"), "--cambio")
		if err != nil {
			return err
		}
		in["tx"] = n
	}
	return hecho(p, http.MethodPost, base+"/releases/generate-notes", nil, in, func(v struct {
		Notes     string `json:"notes"`
		Truncated bool   `json:"truncated"`
		Excluded  int    `json:"excluded"`
	}) {
		if v.Notes == "" && v.Excluded > 0 {
			p.di("Las notas quedan vacías: las etiquetas dejan fuera lo que entró (%d cambios).", v.Excluded)
			return
		}
		if v.Notes == "" {
			p.di("No entró ningún cambio: no hay notas que escribir.")
			return
		}
		p.cuerpo(v.Notes)
		if v.Truncated {
			p.di("No cupo todo: las notas están cortadas.")
		}
	})
}

func (p *peticion) versionPublicar() error {
	ruta, err := p.etiquetaRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta+"/publish", nil, nil, func(v version) { p.di("Publicada %s: %s", linea(v.Tag), linea(v.URL)) })
}
