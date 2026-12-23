package api

// Los enlaces rotos de la wiki (internal/wiki/enlaces.go): GET …/wiki/broken-links.

import "net/http"

type wikiBrokenLinkJSON struct {
	Slug       string `json:"slug"` // la página que lo tiene
	Title      string `json:"title"`
	Target     string `json:"target"` // lo escrito como destino
	Image      bool   `json:"image,omitempty"`
	Section    bool   `json:"section,omitempty"`    // la página existe y no tiene esa sección («#»)
	Suggestion string `json:"suggestion,omitempty"` // dirección de la página que seguramente se quería
	URL        string `json:"url"`                  // de la página que lo tiene
}

type wikiBrokenJSON struct {
	Links   []wikiBrokenLinkJSON `json:"links"`
	Checked int                  `json:"checked"` // páginas revisadas
	Total   int                  `json:"total"`   // páginas que puedes ver
	More    bool                 `json:"more,omitempty"`
}

func (a *API) wikiBrokenLinks(w http.ResponseWriter, r *http.Request, c caller) {
	wc, who, good := a.wikiRead(w, r, c)
	if !good {
		return
	}
	report, err := a.wiki.BrokenLinks(r.Context(), wc.p, who, wc.base+"/wiki")
	if err != nil {
		a.failWiki(w, err)
		return
	}
	out := wikiBrokenJSON{Links: make([]wikiBrokenLinkJSON, 0, len(report.Broken)), Checked: report.Checked, Total: report.Total, More: report.More}
	for _, b := range report.Broken {
		out.Links = append(out.Links, wikiBrokenLinkJSON{Slug: b.Slug, Title: b.Title, Target: b.Target, Image: b.Image, Section: b.Section, Suggestion: b.Suggestion,
			URL: a.webURL(wc.base + "/wiki/" + b.Slug)})
	}
	okDiff(w, out)
}
