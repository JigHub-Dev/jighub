package issueimport

import "testing"

func TestUploadedFilesPointToTheOrigin(t *testing.T) {
	const hex = "0123456789abcdef0123456789abcdef"
	gl := GitLabProject{Server: "https://gitlab.ejemplo.test", Path: "grupo/app"}
	gt := GiteaProject{Server: "https://git.ejemplo.test/gitea", Path: "acme/app"}
	const id = "11111111-2222-3333-4444-555555555555"
	for _, c := range []struct{ got, want string }{
		{gl.Links("![a](/uploads/" + hex + "/a.png)"), "![a](https://gitlab.ejemplo.test/grupo/app/uploads/" + hex + "/a.png)"},
		{gl.Links(`<img src="/-/project/7/uploads/` + hex + `/a.png">`), `<img src="https://gitlab.ejemplo.test/-/project/7/uploads/` + hex + `/a.png">`},
		{gl.Links("ver /uploads/" + hex + "/a.png y [b](/otra/cosa)"), "ver /uploads/" + hex + "/a.png y [b](/otra/cosa)"},
		{gt.Links("![a](/attachments/" + id + ")"), "![a](https://git.ejemplo.test/gitea/attachments/" + id + ")"},
		{gt.attached("Hola", []gtAsset{{Name: "a[1].log", UUID: id}, {Name: "x", UUID: "../x"}}),
			"Hola\n\n**Adjuntos en el origen**\n\n- [a1.log](https://git.ejemplo.test/gitea/attachments/" + id + ")"},
		{gt.attached("ya está "+id, []gtAsset{{Name: "a", UUID: id}}), "ya está " + id},
		{gt.Links("[a](https://otro.test/attachments/" + id + ")"), "[a](https://otro.test/attachments/" + id + ")"},
	} {
		if c.got != c.want {
			t.Errorf("dio %q, quería %q", c.got, c.want)
		}
	}
}
