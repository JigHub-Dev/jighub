package vcomunidad

// «Artículos relacionados»: salen de los enlaces que los propios archivos se hacen, sin lista aparte que mantener.

import (
	"regexp"
	"slices"
	"sort"
)

// helpRelatedMax es cuántos artículos relacionados se enseñan al pie.
const helpRelatedMax = 4

var reHelpPageLink = regexp.MustCompile(`\]\(/ayuda/([a-z0-9-]+)`)

func helpLinks(p *HelpPage) (out []string) {
	for _, m := range reHelpPageLink.FindAllStringSubmatch(p.Src, -1) {
		out = append(out, m[1])
	}
	return out
}

// Related son las páginas que p enlaza y las que la enlazan: primero las de ida y vuelta, luego las que ella enlaza y después
// las demás. A igualdad, las de su mismo grupo y el orden del índice.
func (h *Help) Related(p *HelpPage) []*HelpPage {
	mine := helpLinks(p)
	score := map[*HelpPage]int{}
	var out []*HelpPage
	for _, q := range h.Pages {
		if q.Slug == p.Slug {
			continue
		}
		n := 0
		if slices.Contains(mine, q.Slug) {
			n += 4
		}
		if slices.Contains(helpLinks(q), p.Slug) {
			n += 2
		}
		if n == 0 {
			continue
		}
		if q.Group == p.Group {
			n++
		}
		score[q] = n
		out = append(out, q)
	}
	sort.SliceStable(out, func(i, j int) bool { return score[out[i]] > score[out[j]] })
	return out[:min(len(out), helpRelatedMax)]
}
