package issues

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	nethtml "golang.org/x/net/html"

	"jighub/internal/conv"
	"jighub/internal/md"
)

// ShownImages son las imágenes de issues que la ficha enseña de raw, en su orden y sin repetir: la de un comentario HTML o la
// escrita dentro de código no cuenta. Para quien lee el texto sin verlo pintado (MCP). Sin poder pintarlo, ninguna.
func ShownImages(ctx context.Context, raw string) []uuid.UUID {
	if len(conv.ImageRefs(raw)) == 0 {
		return nil
	}
	page, err := md.RenderRichWith([]byte(raw), nil, md.RichOptions{Ctx: ctx})
	if err != nil && !errors.Is(err, md.ErrNoColor) {
		return nil
	}
	page, _ = md.Painted(page)
	seen := map[uuid.UUID]bool{}
	var out []uuid.UUID
	md.EachHTMLToken([]byte(page), func(tt nethtml.TokenType, name string, z *nethtml.Tokenizer) {
		if name != "img" || tt != nethtml.StartTagToken && tt != nethtml.SelfClosingTagToken {
			return
		}
		for more := true; more; {
			var k, v []byte
			k, v, more = z.TagAttr()
			if string(k) != "src" || !strings.HasPrefix(string(v), "-/imagen/") {
				continue
			}
			for _, id := range conv.ImageRefs(string(v)) {
				if !seen[id] {
					seen[id] = true
					out = append(out, id)
				}
			}
		}
	})
	return out
}
