package notify

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"html"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/textproto"
	"regexp"
	"strings"
	"time"

	"jighub/internal/tapado"
)

// Cómo se escribe un correo: texto plano y una parte HTML con lo mismo, las dos en quoted-printable (ninguna línea pasa de 76
// octetos, sea lo largo que sea lo que escribió una persona).

// maxAsunto es cuántas letras lleva como mucho un asunto.
const maxAsunto = 150

// asunto quita saltos, recorta y pliega las palabras codificadas.
func asunto(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > maxAsunto {
		s = strings.TrimSpace(string(r[:maxAsunto-1])) + "…"
	}
	return strings.ReplaceAll(mime.QEncoding.Encode("utf-8", s), "?= =?", "?=\r\n =?")
}

// cuerpoHTML es el mismo texto en HTML, escapado. Solo se enlaza lo de esta instalación: una dirección escrita por otra persona
// queda como texto. Sin colores propios, para que el cliente pinte claro u oscuro.
func cuerpoHTML(body, base string) string {
	var b strings.Builder
	b.WriteString(`<!doctype html><html lang="es"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">` +
		`<meta name="color-scheme" content="light dark"></head><body style="margin:0;padding:16px">` +
		`<div style="max-width:600px;margin:0 auto;font:16px/1.5 system-ui,sans-serif">`)
	if base != "" { // una imagen fija, igual para todos; bloqueada, queda su texto
		b.WriteString(`<img src="` + html.EscapeString(base) + `/pwa/logo-correo.png" width="133" height="51" alt="jighub" style="display:block;margin:0 0 16px;border:0">`)
	}
	b.WriteString(`<div style="white-space:pre-wrap;overflow-wrap:anywhere">`)
	last := 0
	if base != "" {
		for _, m := range regexp.MustCompile(regexp.QuoteMeta(base)+`/[^\s<>"]*`).FindAllStringIndex(body, -1) {
			u := html.EscapeString(body[m[0]:m[1]])
			b.WriteString(html.EscapeString(body[last:m[0]]) + `<a href="` + u + `">` + u + `</a>`)
			last = m[1]
		}
	}
	b.WriteString(html.EscapeString(body[last:]) + "</div></div></body></html>")
	return b.String()
}

// sinEnlaces deja como texto las direcciones que escribió otra persona: en la parte de texto plano cualquier cliente las
// enlazaría junto al enlace bueno.
// Todo título y cuerpo de un aviso entra al correo por aquí: antes se tapa lo que parezca una clave.
func sinEnlaces(s string) string { return enlaces.Replace(tapado.Texto(s)) }

var enlaces = strings.NewReplacer("://", "[://]", "www.", "www[.]")

// mensaje arma el correo entero. `from` es la dirección del sobre y `header` la de la cabecera (con nombre). Con `hilo`, los
// correos de una misma cosa llevan la misma referencia y el cliente los junta.
func mensaje(base, from, header, to, subject, body, unsubscribe, hilo string, now time.Time) ([]byte, error) {
	var partes bytes.Buffer
	mw := multipart.NewWriter(&partes)
	for _, p := range []struct{ tipo, texto string }{{"text/plain", body}, {"text/html", cuerpoHTML(body, base)}} {
		w, err := mw.CreatePart(textproto.MIMEHeader{"Content-Type": {p.tipo + "; charset=utf-8"}, "Content-Transfer-Encoding": {"quoted-printable"}})
		if err != nil {
			return nil, err
		}
		qp := quotedprintable.NewWriter(w)
		if _, err := qp.Write([]byte(p.texto)); err != nil {
			return nil, err
		}
		if err := qp.Close(); err != nil {
			return nil, err
		}
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}
	var msg bytes.Buffer
	fmt.Fprintf(&msg, "From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nAuto-Submitted: auto-generated\r\n", header, to, asunto(subject), now.Format(time.RFC1123Z))
	if unsubscribe != "" {
		msg.WriteString("List-Unsubscribe: <" + unsubscribe + ">\r\nList-Unsubscribe-Post: List-Unsubscribe=One-Click\r\n")
	}
	if hilo != "" {
		_, dominio, _ := strings.Cut(from, "@")
		h := sha256.Sum256([]byte(hilo))
		ref := fmt.Sprintf("<hilo.%x@%s>", h[:16], dominio)
		msg.WriteString("In-Reply-To: " + ref + "\r\nReferences: " + ref + "\r\n")
	}
	fmt.Fprintf(&msg, "MIME-Version: 1.0\r\nContent-Type: multipart/alternative; boundary=%s\r\n\r\n", mw.Boundary())
	msg.Write(partes.Bytes())
	return msg.Bytes(), nil
}

// hiloDe es la página común de las entradas, sin ancla; vacío si hablan de cosas distintas.
func hiloDe(list []entry) string {
	h := ""
	for i, e := range list {
		page, _, _ := strings.Cut(e.link, "#")
		if i > 0 && page != h {
			return ""
		}
		h = page
	}
	return h
}
