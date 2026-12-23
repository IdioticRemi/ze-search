package searxng

import (
	"encoding/json"
	"strings"

	"github.com/IdioticRemi/ze-search/internal/api"
)

// Lengths are in characters.
const (
	maxFacts     = 12
	maxFactLabel = 60
	maxFactValue = 200
)

type rawInfobox struct {
	Infobox string `json:"infobox"`
	Content string `json:"content"`
	ID      string `json:"id"`
	URLs    []struct {
		Title string `json:"title"`
		URL   string `json:"url"`
	} `json:"urls"`
	// Decoded leniently: DuckDuckGo passes some attribute values through as
	// objects, and an odd decoration must never fail the whole search.
	ImgSrc     json.RawMessage `json:"img_src"`
	Attributes json.RawMessage `json:"attributes"`
}

func (ib rawInfobox) toInfobox() *api.Infobox {
	box := &api.Infobox{Title: ib.Infobox, Content: ib.Content, Facts: infoboxFacts(ib.Attributes)}
	if page := strings.TrimSpace(ib.ID); isWebURL(page, false) {
		box.URL = page
	}
	for _, l := range ib.URLs {
		box.Links = append(box.Links, api.Link{Title: l.Title, URL: l.URL})
	}
	// The image proxy only fetches https.
	if img := strings.TrimSpace(rawString(ib.ImgSrc)); isWebURL(img, true) {
		box.Image = img
	}
	return box
}

// infoboxFacts keeps the first maxFacts attributes that have a plain text
// label and value, without repeats.
func infoboxFacts(raw json.RawMessage) []api.Fact {
	var attrs []json.RawMessage
	if json.Unmarshal(raw, &attrs) != nil {
		return nil
	}
	var facts []api.Fact
	seen := map[api.Fact]bool{}
	for _, attr := range attrs {
		var a struct {
			Label json.RawMessage `json:"label"`
			Value json.RawMessage `json:"value"`
		}
		if json.Unmarshal(attr, &a) != nil {
			continue
		}
		f := api.Fact{Label: factText(a.Label, maxFactLabel), Value: factText(a.Value, maxFactValue)}
		key := api.Fact{Label: strings.ToLower(f.Label), Value: strings.ToLower(f.Value)}
		if f.Label == "" || f.Value == "" || seen[key] {
			continue
		}
		seen[key] = true
		if facts = append(facts, f); len(facts) == maxFacts {
			break
		}
	}
	return facts
}

func factText(raw json.RawMessage, limit int) string {
	s := strings.Join(strings.Fields(cleanText(rawString(raw))), " ")
	if r := []rune(s); len(r) > limit {
		return strings.TrimSpace(string(r[:limit-1])) + "…"
	}
	return s
}

// rawString returns raw if it is a JSON string, else "".
func rawString(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}
