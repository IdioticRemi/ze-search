package dictionary

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/IdioticRemi/ze-search/internal/api"
)

func lookup(t *testing.T, text string) api.Definition {
	t.Helper()
	d, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	def, err := d.Lookup(text)
	if err != nil {
		t.Fatalf("Lookup(%q): %v", text, err)
	}
	return def
}

func groups(def api.Definition) string {
	var out []string
	for _, g := range def.Groups {
		out = append(out, g.Word+" "+g.PartOfSpeech)
	}
	return strings.Join(out, ", ")
}

func TestLookup(t *testing.T) {
	for _, tc := range []struct{ text, form, groups string }{
		{"happy", "", "happy adjective"},
		{"  Ephemeral ", "", "ephemeral noun, ephemeral adjective"},
		{"run", "", "run noun, run verb"},
		// Phrases, however they are joined.
		{"ice cream", "", "ice cream noun"},
		{"ice-cream", "", "ice cream noun"},
		{"kick the bucket", "", "kick the bucket verb"},
		// Irregular forms.
		{"mice", "mice", "mouse noun"},
		{"Went", "Went", "go verb"},
		{"children", "children", "child noun"},
		// Regular ones.
		{"walked", "walked", "walk verb"},
		{"cities", "cities", "city noun"},
		{"phones", "phones", "phone noun, phone verb"},
		{"uses", "uses", "use noun, use verb"},
		{"crosses", "crosses", "cross noun, cross verb, crosse noun, Cross noun"},
		{"hoping", "hoping", "hope verb"},
		{"changing", "", "changing adjective, change verb"},
		{"blogging", "blogging", "blog verb"},
		{"cuter", "cuter", "cute adjective"},
		{"happiest", "happiest", "happy adjective"},
		{"TVs", "TVs", "tv noun, TV noun"},
		{"windows", "windows", "window noun, Windows noun"},
		{"does", "does", "do noun, do verb, doe noun, DO noun, DOE noun"},
		{"lenses", "lenses", "lens noun"},
		{"buses", "buses", "bus noun, bus verb"},
		{"harder", "harder", "hard adjective, hard adverb"},
		{"silhouetted", "silhouetted", "silhouette verb"},
		{"teed up", "teed up", "tee up verb"},
		{"amen", "", ""},
		// Spelling can't tell these apart, so all are shown.
		{"senses", "senses", "sense noun, sense verb, sens noun"},
		{"corpses", "corpses", "corpse noun, corps noun"},
		{"routed", "routed", "route verb, rout verb"},
		{"tinged", "tinged", "tinge verb, ting verb"},
		{"attaches", "attaches", "attach verb, attache noun"},
		{"deeper", "deeper", "deep adjective, deeply adverb"},
		{"eying", "eying", "eye verb"},
		{"dying", "", "dying noun, dying adjective, die verb"},
		{"aids", "", "AIDS noun, aid noun, aid verb"},
		{"kicked the bucket", "kicked the bucket", "kick the bucket verb"},
		{"took off", "took off", "take off verb"},
		{"his", "", ""},
		{"seed", "", "seed noun, seed verb"},
		{"number", "", "number noun, number verb"},
		// A form that is also a word shows both.
		{"names", "", "names noun, name noun, name verb"},
		{"stopped", "", "stopped adjective, stop verb"},
		{"axes", "axes", "ax noun, ax verb, axis noun, Axis noun"},
		// Capitals decide between a common word and a name.
		{"polish", "", "polish noun, polish verb, Polish noun, Polish adjective"},
		{"Polish", "", "Polish noun, Polish adjective, polish noun, polish verb"},
		{"led", "led", "lead verb, LED noun"},
		{"LED", "", "LED noun"},
		// Accents may be typed, left out or decomposed.
		{"provençal", "", "Provençal noun, Provencal noun, provencal adjective"},
		{"provencal", "", "provencal adjective, Provencal noun"},
		{"Provenc\u0327al", "", "Provençal noun, Provencal noun, provencal adjective"},
		{"naïve", "", "naive adjective"},
		// No match.
		{"", "", ""},
		{"-", "", ""},
		{"zzyzx", "", ""},
		{"function in python", "", ""},
	} {
		t.Run(tc.text, func(t *testing.T) {
			def := lookup(t, tc.text)
			if got := groups(def); got != tc.groups || def.InflectedForm != tc.form {
				t.Errorf("groups %q, form %q; want %q, %q", got, def.InflectedForm, tc.groups, tc.form)
			}
			if def.Groups == nil {
				t.Error("groups is nil, which encodes as null")
			}
		})
	}
}

func TestLookupContent(t *testing.T) {
	happy := lookup(t, "happy").Groups[0].Senses
	if len(happy) < 2 || happy[0].Definition != "enjoying or showing or marked by joy or pleasure" || happy[0].Example != "a happy smile" {
		t.Errorf("happy = %+v", happy)
	}
	// Synonyms are words that share the meaning, without the word itself.
	led := lookup(t, "LED").Groups[0].Senses[0].Synonyms
	if !slices.Equal(led, []string{"light-emitting diode"}) {
		t.Errorf("LED synonyms = %q", led)
	}
}

// Every word must resolve to itself, and every meaning must have a definition.
func TestDataIsComplete(t *testing.T) {
	d, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	words, last := 0, 0
	seen := map[int]bool{}
	err = d.scan(func(e *entry) {
		words++
		if w := e.spelling(); strings.ToLower(w) != string(e.lower) || len(e.meanings) == 0 || !foldsTo(e.lower, Fold(w)) {
			t.Errorf("bad entry %q spelled %q with %d meanings", e.lower, w, len(e.meanings))
		}
		for _, m := range e.meanings {
			seen[m.id] = true
			last = max(last, m.id)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if words < 120_000 || len(seen) != last+1 {
		t.Fatalf("%d words, %d meanings, last %d", words, len(seen), last)
	}
	ids := make([]int, last+1)
	for i := range ids {
		ids[i] = i
	}
	texts, err := d.texts(ids)
	if err != nil {
		t.Fatal(err)
	}
	for id, s := range texts {
		if s == "" || strings.HasPrefix(s, "\t") {
			t.Fatalf("meaning %d has no definition", id)
		}
	}
}

func TestLicenceIsEmbedded(t *testing.T) {
	b, err := dataFS.ReadFile("data/LICENSE.oewn")
	if err != nil || !bytes.Contains(b, []byte("Princeton University")) || !bytes.Contains(b, []byte("creativecommons.org/licenses/by/4.0")) {
		t.Fatalf("licence: %v\n%s", err, b)
	}
}

func TestOpenRejectsCorruptData(t *testing.T) {
	good, err := dataFS.ReadFile("data/oewn.bin")
	if err != nil {
		t.Fatal(err)
	}
	for name, b := range map[string][]byte{
		"empty":     nil,
		"magic":     append([]byte("other---"), good[8:]...),
		"truncated": good[:1000],
	} {
		if _, err := Open(bytes.NewReader(b)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	// Damage past the index surfaces as an error, not as "no match".
	d, err := Open(bytes.NewReader(good[:len(good)/2]))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Lookup("run"); err == nil {
		t.Error("missing text blocks not reported")
	}
}

func BenchmarkLookup(b *testing.B) {
	d, err := Builtin()
	if err != nil {
		b.Fatal(err)
	}
	for _, w := range []string{"ephemeral", "break", "function in python"} {
		b.Run(w, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := d.Lookup(w); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
