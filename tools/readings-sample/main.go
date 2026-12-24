// Command readings-sample cuts the small dictionary that tests and the offline
// dev stack use for readings out of kagome's IPA dictionary. It keeps every
// word that could be in the texts of testdata/readings.txt, so these are read
// exactly as with the whole dictionary.
//
//	go run ./tools/readings-sample <ipa.dict> internal/japanese/testdata
//
// The whole file is at japanese.ReadingsURL. Copy the printed checksum to
// japanese.SampleReadingsSHA256.
package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ikawaha/kagome-dict/dict"

	"github.com/IdioticRemi/ze-search/internal/japanese/japanesetest"
)

func main() {
	log.SetFlags(0)
	if len(os.Args) != 3 {
		log.Fatal("usage: readings-sample <ipa.dict> <testdata directory>")
	}
	if err := run(os.Args[1], os.Args[2]); err != nil {
		log.Fatal(err)
	}
}

func run(from, dir string) error {
	full, err := dict.LoadDictFile(from)
	if err != nil {
		return err
	}
	texts, err := os.ReadFile(filepath.Join(dir, "readings.txt"))
	if err != nil {
		return err
	}
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	if err := cut(full, japanesetest.Texts(texts)).Save(z); err != nil {
		return err
	}
	if err := z.Close(); err != nil {
		return err
	}
	fmt.Printf("%d bytes, SHA-256 %x\n", b.Len(), sha256.Sum256(b.Bytes()))
	return os.WriteFile(filepath.Join(dir, "ipadic-sample.dict"), b.Bytes(), 0o644)
}

func cut(full *dict.Dict, texts []string) dict.Dict {
	words := map[int]string{}
	for _, text := range texts {
		for i := range text {
			full.Index.CommonPrefixSearchCallback(text[i:], func(id, size int) { words[id] = text[i : i+size] })
		}
	}
	ids := make([]int, 0, len(words))
	for id := range words {
		ids = append(ids, id)
	}
	// The index needs its words in order.
	slices.SortFunc(ids, func(a, b int) int {
		if c := strings.Compare(words[a], words[b]); c != 0 {
			return c
		}
		return a - b
	})

	// Number the rows and columns of the connection table that are left.
	var rows, cols []int16
	number := func(of *[]int16, id int16) int16 {
		n := slices.Index(*of, id)
		if n < 0 {
			n = len(*of)
			*of = append(*of, id)
		}
		return int16(n)
	}
	number(&rows, 0) // the start and the end of a text
	number(&cols, 0)
	renumber := func(m dict.Morph) dict.Morph {
		return dict.Morph{LeftID: number(&cols, m.LeftID), RightID: number(&rows, m.RightID), Weight: m.Weight}
	}

	out := *full
	out.Morphs, out.POSTable.POSs, out.Contents = nil, nil, nil
	var surfaces []string
	for _, id := range ids {
		surfaces = append(surfaces, words[id])
		out.Morphs = append(out.Morphs, renumber(full.Morphs[id]))
		out.POSTable.POSs = append(out.POSTable.POSs, full.POSTable.POSs[id])
		out.Contents = append(out.Contents, full.Contents[id])
	}
	out.UnkDict.Morphs = nil
	for _, m := range full.UnkDict.Morphs {
		out.UnkDict.Morphs = append(out.UnkDict.Morphs, renumber(m))
	}
	out.Connection = dict.ConnectionTable{Row: int64(len(rows)), Col: int64(len(cols))}
	for _, col := range cols {
		for _, row := range rows {
			out.Connection.Vec = append(out.Connection.Vec, full.Connection.At(int(row), int(col)))
		}
	}
	var err error
	if out.Index, err = dict.BuildIndexTable(surfaces); err != nil {
		log.Fatal(err)
	}
	return out
}
