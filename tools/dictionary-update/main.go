// Command dictionary-update regenerates internal/dictionary/data/oewn.bin from
// a pinned release of Open English WordNet (CC BY 4.0, derived from Princeton
// WordNet).
//
// It is the only code that contacts the source. The server never does. The
// archive is untrusted: it is checked against its known hash, read in memory
// and never unpacked to disk.
//
// To move to a newer edition, change the three constants below, run this and
// update the edition in internal/dictionary/data/LICENSE.oewn.
//
//	go run ./tools/dictionary-update
package main

import (
	"archive/zip"
	"bytes"
	"cmp"
	"compress/flate"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/IdioticRemi/ze-search/internal/dictionary"
)

const (
	releaseURL    = "https://github.com/globalwordnet/english-wordnet/releases/download/2026-edition/english-wordnet-2026-json.zip"
	releaseSHA256 = "126d271824ccfb57a991bbdfdf4d73b2662bda54b461a010b1aed83eb2a04597"
	minWords      = 120_000

	outFile   = "internal/dictionary/data/oewn.bin"
	userAgent = "ze-search dictionary-update (https://github.com/IdioticRemi/ze-search)"

	// Bigger blocks compress better but make every lookup inflate more.
	blockSize = 256 << 10
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "dictionary-update:", err)
		os.Exit(1)
	}
}

func run() error {
	archive, err := get(releaseURL)
	if err != nil {
		return err
	}
	if sum := sha256.Sum256(archive); hex.EncodeToString(sum[:]) != releaseSHA256 {
		return fmt.Errorf("%s has SHA-256 %x, want %s", releaseURL, sum, releaseSHA256)
	}
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return err
	}
	src, err := readRelease(zr)
	if err != nil {
		return err
	}
	if len(src.words) < minWords {
		return fmt.Errorf("suspiciously few words (%d)", len(src.words))
	}
	b, err := build(src)
	if err != nil {
		return err
	}
	if _, err := dictionary.Open(bytes.NewReader(b)); err != nil {
		return err
	}
	if err := os.WriteFile(outFile, b, 0o644); err != nil {
		return err
	}
	fmt.Printf("updated %s: %d words, %d meanings (%d KB)\n", outFile, len(src.words), len(src.synsets), len(b)/1024)
	return nil
}

// ---- reading the release ----

// lexeme is a word used as one part of speech.
type lexeme struct {
	Form  []string `json:"form"` // irregular inflections
	Sense []struct {
		Synset string `json:"synset"`
	} `json:"sense"`
}

type synset struct {
	Definition []string          `json:"definition"`
	Example    []json.RawMessage `json:"example"`
	topic      string            // e.g. "noun.animal"
}

type release struct {
	words   map[string]map[string]lexeme // word, then "n", "v", "a", "r" or a homograph such as "n-1"
	synsets map[string]synset
}

func readRelease(zr *zip.Reader) (*release, error) {
	src := &release{words: map[string]map[string]lexeme{}, synsets: map[string]synset{}}
	for _, f := range zr.File {
		name, ok := strings.CutSuffix(path.Base(f.Name), ".json")
		if !ok || name == "frames" {
			continue
		}
		if err := src.readFile(f, name); err != nil {
			return nil, fmt.Errorf("%s: %w", f.Name, err)
		}
	}
	return src, nil
}

func (src *release) readFile(f *zip.File, name string) error {
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	dec := json.NewDecoder(io.LimitReader(rc, 32<<20))
	if strings.HasPrefix(name, "entries-") {
		return dec.Decode(&src.words)
	}
	synsets := map[string]synset{}
	if err := dec.Decode(&synsets); err != nil {
		return err
	}
	for id, s := range synsets {
		s.topic = name
		src.synsets[id] = s
	}
	return nil
}

// line returns "definition" or "definition\texample", with the first example only.
func (s synset) line() (string, error) {
	clean := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	if len(s.Definition) == 0 {
		return "", errors.New("no definition")
	}
	out := clean(strings.Join(s.Definition, "; "))
	if len(s.Example) == 0 {
		return out, nil
	}
	// An example is a string, or an object when it cites a source.
	var text string
	if json.Unmarshal(s.Example[0], &text) != nil {
		var cited struct{ Text string }
		if err := json.Unmarshal(s.Example[0], &cited); err != nil {
			return "", err
		}
		text = cited.Text
	}
	if text = clean(text); text != "" {
		out += "\t" + text
	}
	return out, nil
}

// ---- writing the data file; see dictionary.Index for the format ----

func build(src *release) ([]byte, error) {
	words := slices.SortedFunc(maps.Keys(src.words), func(a, b string) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a), strings.ToLower(b)), cmp.Compare(a, b))
	})

	// Number the meanings by topic, then by first use.
	byTopic := map[string][]string{}
	seen := map[string]bool{}
	for _, w := range words {
		for _, id := range src.meanings(w) {
			s, ok := src.synsets[id]
			if !ok {
				return nil, fmt.Errorf("%q has unknown meaning %q", w, id)
			}
			if !seen[id] {
				seen[id] = true
				byTopic[s.topic] = append(byTopic[s.topic], id)
			}
		}
	}

	var ix dictionary.Index
	var blocks, text bytes.Buffer
	inBlock := 0
	flush := func() error {
		z, err := deflate(text.Bytes())
		if err != nil {
			return err
		}
		ix.Blocks = binary.AppendUvarint(ix.Blocks, uint64(inBlock))
		ix.Blocks = binary.AppendUvarint(ix.Blocks, uint64(len(z)))
		blocks.Write(z)
		text.Reset()
		inBlock = 0
		return nil
	}
	number := map[string]int{}
	topicOf := map[string]int{}
	var next []int
	for i, topic := range slices.Sorted(maps.Keys(byTopic)) {
		pos, ok := map[string]byte{"noun": 'n', "verb": 'v', "adj": 'a', "adv": 'r'}[strings.Split(topic, ".")[0]]
		if !ok || i >= dictionary.EndOfWord {
			return nil, fmt.Errorf("unexpected topic %q", topic)
		}
		topicOf[topic] = i
		next = append(next, len(number))
		ix.TopicInfo = binary.AppendUvarint(append(ix.TopicInfo, pos), uint64(len(byTopic[topic])))
		for _, id := range byTopic[topic] {
			number[id] = len(number)
			line, err := src.synsets[id].line()
			if err != nil {
				return nil, fmt.Errorf("meaning %s: %w", id, err)
			}
			text.WriteString(line + "\n")
			if inBlock++; text.Len() >= blockSize {
				if err := flush(); err != nil {
					return nil, err
				}
			}
		}
	}
	if inBlock > 0 {
		if err := flush(); err != nil {
			return nil, err
		}
	}

	previous := ""
	for _, w := range words {
		lower := strings.ToLower(w)
		n := 0
		for n < min(len(lower), len(previous), 255) && lower[n] == previous[n] {
			n++
		}
		previous = lower
		ix.Prefixes = append(ix.Prefixes, byte(n))
		ix.Suffixes = append(ix.Suffixes, lower[n:]+"\n"...)
		switch w {
		case lower:
			ix.Case = append(ix.Case, dictionary.CaseLower)
		case dictionary.TitleCase(lower):
			ix.Case = append(ix.Case, dictionary.CaseTitle)
		case dictionary.UpperFirst(lower):
			ix.Case = append(ix.Case, dictionary.CaseFirst)
		default:
			ix.Case = append(ix.Case, dictionary.CaseExplicit)
			ix.Spellings = append(ix.Spellings, w+"\n"...)
		}
		for _, id := range src.meanings(w) {
			t := topicOf[src.synsets[id].topic]
			ix.Topics = append(ix.Topics, byte(t))
			ix.Distances = binary.AppendVarint(ix.Distances, int64(number[id]-next[t]))
			next[t] = max(next[t], number[id]+1)
		}
		ix.Topics = append(ix.Topics, dictionary.EndOfWord)

		for _, pos := range slices.Sorted(maps.Keys(src.words[w])) {
			for _, form := range src.words[w][pos].Form {
				ix.Forms = fmt.Appendf(ix.Forms, "%s\t%s\t%c\n", strings.ToLower(form), w, pos[0])
			}
		}
	}

	var raw []byte
	for _, s := range ix.Sections() {
		raw = append(binary.AppendUvarint(raw, uint64(len(*s))), *s...)
	}
	z, err := deflate(raw)
	if err != nil {
		return nil, err
	}
	out := binary.BigEndian.AppendUint32([]byte(dictionary.Magic), uint32(len(z)))
	return slices.Concat(out, z, blocks.Bytes()), nil
}

// meanings lists the ids of a word's meanings: nouns, verbs, adjectives, then
// adverbs, each in WordNet's order (most common first).
func (src *release) meanings(word string) []string {
	var out []string
	lexemes := src.words[word]
	order := func(pos string) int { return strings.IndexByte("nvar", pos[0]) }
	for _, pos := range slices.SortedFunc(maps.Keys(lexemes), func(a, b string) int {
		return cmp.Or(cmp.Compare(order(a), order(b)), cmp.Compare(a, b))
	}) {
		for _, s := range lexemes[pos].Sense {
			if !slices.Contains(out, s.Synset) {
				out = append(out, s.Synset)
			}
		}
	}
	return out
}

func deflate(b []byte) ([]byte, error) {
	var out bytes.Buffer
	w, err := flate.NewWriter(&out, flate.BestCompression)
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(b); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func get(u string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	c := &http.Client{Timeout: 2 * time.Minute}
	res, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", u, res.Status)
	}
	return io.ReadAll(io.LimitReader(res.Body, 32<<20))
}
