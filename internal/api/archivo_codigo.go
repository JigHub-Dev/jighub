package api

import (
	"errors"
	"net/http"
	"strings"

	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/tope"
	"jighub/internal/trunks"
)

// El código de un proyecto en un archivo (GET …/archive/{archive}). Lo arma la web (internal/web/code_descargas.go), con los
// topes y los puestos de su botón Descargar; aquí están el permiso y la forma de decir que no.

// ArchiveReply es cómo contesta quien pide el archivo mientras se arma.
type ArchiveReply struct {
	// Stream entrega la conexión: se pide al empezar a mandar el archivo (o el 304), no antes.
	Stream func() http.ResponseWriter
	// Refuse dice que no; con head vacío, que eso no existe.
	Refuse func(status int, head, detail string)
	// Fail es un fallo de jig o de la memoria.
	Fail func(err error)
}

// ArchiveTools lo pone la web.
type ArchiveTools struct {
	// Serve envía `name` (`@85.tar.gz`, `punta.zip`, `<marcador>.tar.gz`) de la carpeta dir de p. u es quien pide (nil, un
	// visitante): quien llama ya comprobó que puede leer p.
	Serve func(w http.ResponseWriter, r *http.Request, p store.Project, u *store.User, name, dir string, no ArchiveReply)
	// Raw manda por trozos el archivo rel de @tx (0: la punta), que no cabe en una respuesta en memoria, con los puestos y la
	// memoria de la web. Quien llama ya comprobó que puede leer p y no tiene nada apartado.
	Raw func(w http.ResponseWriter, r *http.Request, p store.Project, tx uint64, rel string, no ArchiveReply)
}

// SetArchive pone quién arma los archivos del código.
func (a *API) SetArchive(t ArchiveTools) { a.archive = t }

// isCodeArchive dice si path es la ruta del archivo del código.
func isCodeArchive(path string) bool {
	p := strings.Split(path, "/")
	return len(p) == 8 && p[1] == "api" && p[2] == "v1" && p[3] == "projects" && p[6] == "archive"
}

func (a *API) codeArchive(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if a.archive.Serve == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta instalación no arma archivos del código.")
		return
	}
	if t := r.URL.Query().Get("trunk"); t != "" && t != trunks.Principal {
		r = r.WithContext(jigd.WithTrunk(r.Context(), t)) // la web comprueba que exista
	}
	var u *store.User
	if !c.actor.IsAnonymous() {
		got, err := a.d.Q.GetUser(r.Context(), c.actor.ID)
		if err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer tu cuenta.")
			return
		}
		u = &got
	}
	a.archive.Serve(w, r, p, u, r.PathValue("archive"), r.URL.Query().Get("path"), a.archiveReply(w))
}

// isRawFile dice si la petición es la de un archivo tal cual o su suma (GET …/file?format=raw o sha256), que puede tardar en salir
// lo que tarde.
func isRawFile(r *http.Request) bool {
	p := strings.Split(r.URL.EscapedPath(), "/")
	format := r.URL.Query().Get("format")
	return len(p) == 7 && p[1] == "api" && p[2] == "v1" && p[3] == "projects" && p[6] == "file" && (format == "raw" || format == "sha256")
}

// archiveReply es cómo contesta lo que manda la web por trozos.
func (a *API) archiveReply(w http.ResponseWriter) ArchiveReply {
	return ArchiveReply{
		Stream: w.(*bufWriter).direct, // no cabe en memoria: sale según se lee
		Refuse: func(status int, head, detail string) {
			code := "not_found"
			switch status {
			case http.StatusTooManyRequests:
				code = "rate_limited"
			case http.StatusRequestEntityTooLarge:
				code = "too_large"
			}
			msg := head + ". " + detail
			if head == "" {
				msg = "No existe ese archivo: se pide @N, punta o un marcador, con .tar.gz o .zip."
			}
			fail(w, status, code, msg)
		},
		Fail: func(err error) {
			var mem *tope.MemoryError
			if errors.As(err, &mem) {
				failMemory(w, err)
				return
			}
			a.failJD(w, err)
		},
	}
}
