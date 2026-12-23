package main

import (
	"archive/zip"
	"bytes"
	"testing"

	"github.com/IdioticRemi/ze-search/internal/dictionary"
)

// A release in miniature, shaped like the real archive.
var files = map[string]string{
	"src/yaml/frames.json": `{"nonreferential": "It is ----ing"}`,
	"src/yaml/entries-a.json": `{
		"go": {"v": {"form": ["went"], "sense": [{"synset": "3-v"}]}, "n": {"sense": [{"synset": "1-n"}]}},
		"eBay": {"n": {"sense": [{"synset": "2-n"}]}},
		"New York": {"n-1": {"sense": [{"synset": "4-n"}]}, "n-2": {"sense": [{"synset": "2-n"}]}}
	}`,
	"src/yaml/entries-t.json":   `{"travel": {"v": {"sense": [{"synset": "3-v"}]}}}`,
	"src/yaml/noun.act.json":    `{"1-n": {"definition": ["a turn"], "example": ["it's\n your go", "another"]}, "2-n": {"definition": ["a site", "a shop"]}}`,
	"src/yaml/noun.place.json":  `{"4-n": {"definition": ["a city"]}}`,
	"src/yaml/verb.motion.json": `{"3-v": {"definition": ["move"], "example": [{"source": "Anon", "text": "go home"}]}}`,
}

func parse(t *testing.T, files map[string]string) (*release, error) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range files {
		w, _ := zw.Create(name)
		w.Write([]byte(data))
	}
	zw.Close()
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	return readRelease(zr)
}

func TestBuildRoundTrip(t *testing.T) {
	src, err := parse(t, files)
	if err != nil {
		t.Fatal(err)
	}
	b, err := build(src)
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := build(src); !bytes.Equal(b, again) {
		t.Error("the output isn't reproducible")
	}
	d, err := dictionary.Open(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}

	def, err := d.Lookup("went")
	if err != nil || len(def.Groups) != 1 {
		t.Fatalf("went = %+v, %v", def, err)
	}
	s := def.Groups[0].Senses[0]
	if def.Groups[0].Word != "go" || s.Definition != "move" || s.Example != "go home" || len(s.Synonyms) != 1 || s.Synonyms[0] != "travel" {
		t.Errorf("went = %+v", def)
	}
	def, _ = d.Lookup("go")
	if len(def.Groups) != 2 || def.Groups[0].Senses[0].Example != "it's your go" {
		t.Errorf("go = %+v", def)
	}
	// Homographs become one group, and spellings survive.
	def, _ = d.Lookup("new york")
	if len(def.Groups) != 1 || def.Groups[0].Word != "New York" || len(def.Groups[0].Senses) != 2 {
		t.Errorf("new york = %+v", def)
	}
	def, _ = d.Lookup("ebay")
	if len(def.Groups) != 1 || def.Groups[0].Word != "eBay" || def.Groups[0].Senses[0].Definition != "a site; a shop" {
		t.Errorf("ebay = %+v", def)
	}
}

func TestBuildRejectsUnknownMeaning(t *testing.T) {
	src, err := parse(t, map[string]string{"src/yaml/entries-a.json": `{"a": {"n": {"sense": [{"synset": "9-n"}]}}}`})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := build(src); err == nil {
		t.Error("no error")
	}
}
