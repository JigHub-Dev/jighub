package md

import (
	"path"
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/util"
)

// Un `![demo](demo.mp4)` de un README o de un documento que apunta a un vídeo del propio proyecto se ve como reproductor,
// como en GitLab. No arranca solo y el archivo no se pide hasta que se le da (preload="metadata").

var (
	videoExt = map[string]bool{".mp4": true, ".m4v": true, ".webm": true, ".mov": true, ".ogv": true}
	audioExt = map[string]bool{".mp3": true, ".wav": true, ".ogg": true, ".oga": true, ".m4a": true, ".flac": true, ".opus": true}
)

// isVideo dice si el destino de una imagen es un vídeo que el navegador puede reproducir.
func isVideo(dest string) bool { return videoExt[destExt(dest)] }

// isAudio dice si el destino de una imagen del propio proyecto es un audio.
func isAudio(dest string) bool { return !strings.Contains(dest, ":") && audioExt[destExt(dest)] }

func destExt(dest string) string {
	dest, _, _ = strings.Cut(dest, "#")
	dest, _, _ = strings.Cut(dest, "?")
	return strings.ToLower(path.Ext(dest))
}

// audioLink es el enlace que ocupa el sitio de la «imagen» de un audio; su texto es el alternativo o el nombre del archivo.
func audioLink(img *ast.Image, url string, src []byte) *ast.Link {
	label := nodeText(img, src)
	if label == "" {
		label, _, _ = strings.Cut(path.Base(string(img.Destination)), "?")
	}
	link := ast.NewLink()
	link.Destination = []byte(url)
	link.AppendChild(link, ast.NewString([]byte(label)))
	return link
}

var kindVideo = ast.NewNodeKind("Video")

type videoNode struct {
	ast.BaseInline
	src, label string
}

func (n *videoNode) Kind() ast.NodeKind { return kindVideo }

func (n *videoNode) Dump(src []byte, level int) {
	ast.DumpHelper(n, src, level, map[string]string{"src": n.src}, nil)
}

// nodeText es el texto de un nodo en línea, sin su formato.
func nodeText(n ast.Node, src []byte) string {
	var b strings.Builder
	_ = ast.Walk(n, func(c ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			switch t := c.(type) {
			case *ast.Text:
				b.Write(t.Segment.Value(src))
			case *ast.String:
				b.Write(t.Value)
			}
		}
		return ast.WalkContinue, nil
	})
	return b.String()
}

type videoRenderer struct{}

func (videoRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(kindVideo, func(w util.BufWriter, _ []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		v := n.(*videoNode)
		_, _ = w.WriteString(`<video src="`)
		_, _ = w.Write(util.EscapeHTML([]byte(v.src)))
		_, _ = w.WriteString(`" controls="" preload="metadata"`)
		if v.label != "" {
			_, _ = w.WriteString(` aria-label="`)
			_, _ = w.Write(util.EscapeHTML([]byte(v.label)))
			_, _ = w.WriteString(`"`)
		}
		_, _ = w.WriteString(`></video>`)
		return ast.WalkContinue, nil
	})
}
