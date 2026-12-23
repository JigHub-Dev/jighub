package issueimport

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/conv"
)

type fakePictures struct{ body string }

func (*fakePictures) ImportedTexts(context.Context, conv.Project, int) ([]ImportedText, error) {
	return nil, nil
}
func (*fakePictures) AddPicture(_ context.Context, _ conv.Project, _, _ uuid.UUID, data []byte) (string, error) {
	if string(data) != "png" {
		return "", ErrPicture
	}
	return "-/imagen/nueva", nil
}
func (f *fakePictures) SetImportedText(_ context.Context, _ uuid.UUID, _, body string) error {
	f.body = body
	return nil
}

type fakeUploads struct{ asked []string }

func (*fakeUploads) upload(link string) (string, bool) {
	return strings.CutPrefix(link, "https://git.ejemplo.test/attachments/")
}
func (f *fakeUploads) picture(_ context.Context, id string, save func(io.Reader) error) error {
	f.asked = append(f.asked, id)
	return save(strings.NewReader(id))
}

func TestOnlyUploadedImagesAreCopied(t *testing.T) {
	store, src := &fakePictures{}, &fakeUploads{}
	m, x := &Manager{Pictures: store}, &run{r: Run{ByID: uuid.New()}}
	body := "![a](https://git.ejemplo.test/attachments/png) <img src=\"https://git.ejemplo.test/attachments/png\">\n" +
		"![b](https://git.ejemplo.test/attachments/otro) ![c](https://fuera.test/x.png) [d](https://git.ejemplo.test/attachments/png)"
	m.textPictures(context.Background(), x, src, conv.Project{}, ImportedText{ID: uuid.New(), Body: body})
	want := "![a](-/imagen/nueva) <img src=\"-/imagen/nueva\">\n" +
		"![b](https://git.ejemplo.test/attachments/otro) ![c](https://fuera.test/x.png) [d](https://git.ejemplo.test/attachments/png)"
	if store.body != want {
		t.Errorf("texto = %q", store.body)
	}
	if strings.Join(src.asked, ",") != "png,otro" || x.r.Pictures != 1 || x.pics.left != 1 {
		t.Errorf("pedidas %v, copiadas %d, sin copiar %d", src.asked, x.r.Pictures, x.pics.left)
	}
}

func TestGitLabAndGiteaRecogniseTheirUploads(t *testing.T) {
	const hex = "0123456789abcdef0123456789abcdef"
	gl := &GitLab{project: GitLabProject{Server: "https://gitlab.ejemplo.test", Path: "grupo/app"}}
	if id, ok := gl.upload("https://gitlab.ejemplo.test/grupo/app/uploads/" + hex + "/a.png"); !ok || id != hex+"/a.png" {
		t.Errorf("GitLab: %q %v", id, ok)
	}
	if _, ok := gl.upload("https://gitlab.ejemplo.test/otro/app/uploads/" + hex + "/a.png"); ok {
		t.Error("de otro proyecto no")
	}
	const id = "11111111-2222-3333-4444-555555555555"
	gt := &Gitea{project: GiteaProject{Server: "https://git.ejemplo.test/gitea"}}
	if got, ok := gt.upload("https://git.ejemplo.test/gitea/attachments/" + id); !ok || got != id {
		t.Errorf("Gitea: %q %v", got, ok)
	}
	if _, ok := gt.upload("https://git.ejemplo.test/gitea/attachments/" + id + "/../x"); ok {
		t.Error("una dirección con más detrás no")
	}
}

func TestGitHubRecognisesItsUploadHosts(t *testing.T) {
	const id = "11111111-2222-3333-4444-555555555555"
	g := &GitHub{}
	for link, want := range map[string]bool{
		"https://github.com/user-attachments/assets/" + id:            true,
		"https://github.com/acme/app/assets/12/" + id:                 true,
		"https://user-images.githubusercontent.com/12/34-abc.png":     true,
		"https://github.com.fuera.test/user-attachments/assets/" + id: false,
		"http://github.com/user-attachments/assets/" + id:             false,
		"https://github.com/acme/app/raw/main/a.png":                  false,
	} {
		if _, ok := g.upload(link); ok != want {
			t.Errorf("%s: %v", link, ok)
		}
	}
}
