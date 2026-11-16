package server

import "testing"

func TestNearbyQuery(t *testing.T) {
	for _, tc := range []struct {
		q, want string
		near    bool
	}{
		{"pharmacy near me", "pharmacy in Ghent", true},
		{"NEAR ME pharmacy", "pharmacy in Ghent", true},
		{"pharmacy nearby open", "pharmacy open in Ghent", true},
		{"bakery close to me", "bakery in Ghent", true},
		{"around me restaurant", "restaurant in Ghent", true},
		{"pharmacie près de moi", "pharmacie in Ghent", true},
		{"À PROXIMITÉ boulangerie", "boulangerie in Ghent", true},
		{"restaurant proche de moi ouvert", "restaurant ouvert in Ghent", true},
		{"apotheek in de buurt", "apotheek in Ghent", true},
		{"dichtbij bakkerij", "bakkerij in Ghent", true},
		{"bakkerij bij mij in de buurt", "bakkerij in Ghent", true},
		{"Apotheke in der NÄHE", "Apotheke in Ghent", true},
		{"in meiner Nähe Bäckerei", "Bäckerei in Ghent", true},
		{"near me", "", true},
		{"near me!", "", true},
		{"pharmacy near me in antwerp", "pharmacy near me in antwerp", false},
		{"pharmacy in antwerp near me", "pharmacy in antwerp near me", false},
		{"pharmacie près de moi à Bruxelles", "pharmacie près de moi à Bruxelles", false},
		{"apotheek bij mij in de buurt nabij Brussel", "apotheek bij mij in de buurt nabij Brussel", false},
		{"apotheke in meiner Nähe bei Berlin", "apotheke in meiner Nähe bei Berlin", false},
		{"pharmacy ghent", "pharmacy ghent", false},
		{"walk-in clinic near me", "walk-in clinic in Ghent", true},
		{"drive-in nearby", "drive-in in Ghent", true},
		{"pharmacy near me in the morning", "pharmacy in the morning in Ghent", true},
		{"apotheek in de buurt van Antwerpen", "apotheek in de buurt van Antwerpen", false},
		{"Apotheke in meiner Nähe von Berlin", "Apotheke in meiner Nähe von Berlin", false},
		{"nearbyish pharmacy", "nearbyish pharmacy", false},
		{"près de moine", "près de moine", false},
		{"énearby pharmacy", "énearby pharmacy", false},
		{"near-me pharmacy", "near-me pharmacy", false},
	} {
		t.Run(tc.q, func(t *testing.T) {
			got, near := nearbyQuery(tc.q, "Ghent")
			if got != tc.want || near != tc.near {
				t.Fatalf("got %q, %v; want %q, %v", got, near, tc.want, tc.near)
			}
		})
	}
}
