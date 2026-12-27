package issueimport

import "testing"

// Gitea escribe lo pegado en un issue como «attachments/<uuid>», sin la barra: también es un archivo suyo.
func TestGiteaRelativeAttachments(t *testing.T) {
	p := GiteaProject{Server: "https://git.example/gitea", Path: "o/r"}
	id := "01234567-89ab-cdef-0123-456789abcdef"
	got := p.Links("![a](attachments/" + id + `) <img width="10" src="attachments/` + id + `"> [b](/attachments/` + id + `)`)
	at := "https://git.example/gitea/attachments/" + id
	if want := "![a](" + at + `) <img width="10" src="` + at + `"> [b](` + at + `)`; got != want {
		t.Fatalf("%q", got)
	}
}
