package search

import (
	"math"
	"sort"
	"strings"

	"github.com/IdioticRemi/ze-search/internal/api"
)

func distanceM(lat1, lon1, lat2, lon2 float64) float64 {
	rad := math.Pi / 180
	a := math.Pow(math.Sin((lat2-lat1)*rad/2), 2) + math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Pow(math.Sin((lon2-lon1)*rad/2), 2)
	a = math.Max(0, math.Min(1, a))
	return 6371000 * 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
}

// Home-dependent details never enter the shared provider cache.
func applyPlaceRules(resp *api.SearchResponse, home *api.HomeArea, nearby bool) *api.SearchResponse {
	if home == nil {
		return resp
	}
	cp := *resp
	cp.Results = make([]api.Result, 0, len(resp.Results))
	for _, r := range resp.Results {
		if r.Place != nil {
			place := *r.Place
			distance := distanceM(home.Lat, home.Lon, place.Lat, place.Lon)
			if nearby && distance > 50000 {
				continue
			}
			d := int(math.Round(distance))
			place.DistanceM = &d
			sameCountry := home.CountryCode != "" && place.CountryCode != "" && strings.EqualFold(home.CountryCode, place.CountryCode)
			if home.CountryCode == "" || place.CountryCode == "" {
				sameCountry = home.Country != "" && strings.EqualFold(home.Country, place.Country)
			}
			if sameCountry && place.Country != "" {
				place.Address = strings.TrimSuffix(place.Address, ", "+place.Country)
				if place.Address == place.Country {
					place.Address = ""
				}
			}
			r.Place = &place
		}
		cp.Results = append(cp.Results, r)
	}
	if nearby {
		sort.SliceStable(cp.Results, func(i, j int) bool {
			a, b := cp.Results[i].Place, cp.Results[j].Place
			if a == nil {
				return false
			}
			if b == nil {
				return true
			}
			return *a.DistanceM < *b.DistanceM
		})
	}
	return &cp
}
