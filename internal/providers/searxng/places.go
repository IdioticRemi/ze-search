package searxng

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/IdioticRemi/ze-search/internal/api"
)

var websiteLabel = regexp.MustCompile(`(?i)website|webseite|site web|site officiel|sitio web|sito web|sito ufficiale|site oficial|ホームページ|公式サイト`)

type mapAddress struct {
	Name        string `json:"name"`
	HouseNumber string `json:"house_number"`
	Road        string `json:"road"`
	Locality    string `json:"locality"`
	Postcode    string `json:"postcode"`
	Country     string `json:"country"`
	CountryCode string `json:"country_code"`
}

func addressLine(a mapAddress) string {
	number := strings.TrimSpace(strings.Split(a.HouseNumber, ";")[0])
	numberFirst := false
	switch strings.ToLower(a.CountryCode) {
	case "us", "ca", "gb", "ie", "au", "nz", "fr":
		numberFirst = true
	}
	street, town := joinParts(" ", a.Road, number), joinParts(" ", a.Postcode, a.Locality)
	if numberFirst {
		street, town = joinParts(" ", number, a.Road), joinParts(" ", a.Locality, a.Postcode)
	}
	return joinParts(", ", street, town, a.Country)
}

func joinParts(sep string, parts ...string) string {
	var out []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, sep)
}

// Photon emits numbers, Nominatim strings. Bad coordinates discard only that
// result, rather than making the entire provider response fail to decode.
func coordinate(raw json.RawMessage, limit float64) (float64, bool) {
	s := string(raw)
	if len(raw) > 0 && raw[0] == '"' {
		if json.Unmarshal(raw, &s) != nil {
			return 0, false
		}
	}
	v, err := strconv.ParseFloat(s, 64)
	return v, err == nil && !math.IsNaN(v) && !math.IsInf(v, 0) && math.Abs(v) <= limit
}

func validPhone(s string) bool {
	digits := 0
	for _, c := range s {
		if c >= '0' && c <= '9' {
			digits++
			continue
		}
		if !strings.ContainsRune(" +-()", c) {
			return false
		}
	}
	return digits >= 6 && digits <= 20
}

func placeResult(x rawResult) (api.Result, bool) {
	lat, latOK := coordinate(x.Latitude, 90)
	lon, lonOK := coordinate(x.Longitude, 180)
	title := cleanText(x.Title)
	if !latOK || !lonOK || title == "" {
		return api.Result{}, false
	}
	identity := fmt.Sprintf("%.5f/%.5f/%s", lat, lon, title)
	objectURL := fmt.Sprintf("https://www.openstreetmap.org/?mlat=%f&mlon=%f", lat, lon)
	if x.OSM.ID > 0 && (x.OSM.Type == "node" || x.OSM.Type == "way" || x.OSM.Type == "relation") {
		identity = fmt.Sprintf("%s/%d", x.OSM.Type, x.OSM.ID)
		objectURL = "https://openstreetmap.org/" + identity
	}
	info := &api.PlaceInfo{Lat: lat, Lon: lon, Category: x.MapType, Address: addressLine(x.Address)}
	info.Country, info.CountryCode, info.Locality = x.Address.Country, strings.ToLower(x.Address.CountryCode), x.Address.Locality
	// Type is translated upstream. Address-only matches have a road but no
	// distinct venue name; use structured data when picking a home locality.
	info.IsAddress = x.Address.Road != "" && (x.Address.Name == "" || strings.EqualFold(x.Address.Name, x.Address.Road) || strings.EqualFold(x.Address.Name, strings.Split(info.Address, ",")[0]))
	for _, d := range x.Data {
		if d.Key == "opening_hours" {
			info.OpeningHours = d.Value
		}
	}
	for _, l := range x.Links {
		// get_links() emits url_label == url for website/contact:website;
		// Labels are translated; recognise website labels in our UI languages
		// rather than mistaking another contact link for a business website.
		if info.Website == "" && l.URL == l.URLLabel && websiteLabel.MatchString(l.Label) && isWebURL(l.URL, false) {
			info.Website = l.URL
		}
		if strings.HasPrefix(l.URL, "tel:") {
			phone := strings.TrimPrefix(l.URL, "tel:")
			if validPhone(phone) {
				info.Phone = phone
			}
		}
	}
	// Do not repeat a bare address as both name and address.
	if strings.EqualFold(strings.TrimFunc(info.Address, unicode.IsSpace), title) {
		info.Address = ""
	}
	sum := sha256.Sum256([]byte(identity))
	return api.Result{ID: "p" + hex.EncodeToString(sum[:8]), Kind: api.ResultKindPlace, Title: title, URL: objectURL, Host: "openstreetmap.org", DisplayURL: objectURL, Sources: []api.Source{{Provider: Type, Engines: x.Engines}}, Place: info}, true
}
