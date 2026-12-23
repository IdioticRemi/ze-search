// Package dictionary looks up English words and phrases in a bundled copy of
// Open English WordNet.
//
// The data is embedded at build time and refreshed by hand with
// `go run ./tools/dictionary-update`. It is never fetched at runtime, and a
// lookup never leaves the process.
//
// Nothing is read until the first lookup, which inflates the word index (about
// 2 MB) and keeps it. Definitions stay compressed: each lookup inflates only
// the text blocks it needs.
package dictionary

import (
	"bytes"
	"cmp"
	"compress/flate"
	"embed"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"sync"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/IdioticRemi/ze-search/internal/api"
)

// The licence has to travel with the data, so it is embedded too.
//
//go:embed data/oewn.bin data/LICENSE.oewn
var dataFS embed.FS

// Magic starts the data file. Change it whenever the format changes.
const Magic = "ze-dict1"

// EndOfWord ends a word's list of topics in Index.Topics.
const EndOfWord = 0xff

// How a word is capitalised, one byte per word in Index.Case. The index holds
// words in lower case, which compresses better.
const (
	CaseLower    = iota // "run"
	CaseTitle           // "New York": every space-separated part
	CaseFirst           // "Homo sapiens": the first letter
	CaseExplicit        // "eBay": the next line of Index.Spellings
)

// Index is the uncompressed word index, as written by tools/dictionary-update.
//
// Meanings are numbered by topic (WordNet's lexicographer files, which imply
// the part of speech), then by the first word that has them. A word's
// meanings are stored as one topic byte each, plus the distance from the next
// unused number in that topic: usually 0, so the lists compress to very little.
// Synonyms are the words that share a meaning, so they aren't stored.
type Index struct {
	TopicInfo []byte // per topic: part of speech letter, uvarint number of meanings
	Blocks    []byte // per text block: uvarint number of meanings, uvarint compressed size
	Prefixes  []byte // per word: length of the prefix shared with the previous word
	Suffixes  []byte // per word: the rest of it, then "\n"
	Case      []byte
	Spellings []byte
	Topics    []byte // per word: a byte per meaning, then EndOfWord
	Distances []byte // per meaning: varint
	Forms     []byte // irregular forms, a line each: "went\tgo\tv"
}

// Sections lists the parts in file order.
func (ix *Index) Sections() []*[]byte {
	return []*[]byte{&ix.TopicInfo, &ix.Blocks, &ix.Prefixes, &ix.Suffixes, &ix.Case, &ix.Spellings, &ix.Topics, &ix.Distances, &ix.Forms}
}

// Dictionary is safe for concurrent use.
type Dictionary struct {
	file   io.ReaderAt
	ix     Index
	topics []topic
	blocks []block
}

type topic struct {
	pos   byte
	first int // number of its first meaning
}

type block struct {
	first, count int // meanings
	offset, size int64
}

var load = sync.OnceValues(func() (*Dictionary, error) {
	f, err := dataFS.Open("data/oewn.bin")
	if err != nil {
		return nil, err
	}
	// Embedded files support ReadAt; ReadFile would keep a second copy in memory.
	return Open(f.(io.ReaderAt))
})

// Builtin returns the embedded dictionary, reading its index on the first call.
func Builtin() (*Dictionary, error) { return load() }

var errCorrupt = errors.New("dictionary: corrupt data")

// Open reads a data file: Magic, the size of the compressed index (4 bytes,
// big endian), the index and the text blocks, each a raw deflate stream.
func Open(file io.ReaderAt) (*Dictionary, error) {
	head := make([]byte, len(Magic)+4)
	if _, err := file.ReadAt(head, 0); err != nil || string(head[:len(Magic)]) != Magic {
		return nil, errCorrupt
	}
	size := int64(binary.BigEndian.Uint32(head[len(Magic):]))
	raw, err := inflate(file, int64(len(head)), size)
	if err != nil {
		return nil, err
	}
	raw = bytes.Clone(raw) // drop the spare capacity: the index stays in memory
	offset := int64(len(head)) + size

	d := &Dictionary{file: file}
	for _, s := range d.ix.Sections() {
		size, n := binary.Uvarint(raw)
		if n <= 0 || size > uint64(len(raw)-n) {
			return nil, errCorrupt
		}
		*s, raw = raw[n:n+int(size)], raw[n+int(size):]
	}
	first := 0
	for r := bytes.NewReader(d.ix.TopicInfo); r.Len() > 0; {
		pos, _ := r.ReadByte()
		count, err := binary.ReadUvarint(r)
		if err != nil {
			return nil, errCorrupt
		}
		d.topics = append(d.topics, topic{pos, first})
		first += int(count)
	}
	first = 0
	for r := bytes.NewReader(d.ix.Blocks); r.Len() > 0; {
		count, err1 := binary.ReadUvarint(r)
		size, err2 := binary.ReadUvarint(r)
		if err1 != nil || err2 != nil {
			return nil, errCorrupt
		}
		d.blocks = append(d.blocks, block{first, int(count), offset, int64(size)})
		first, offset = first+int(count), offset+int64(size)
	}
	return d, nil
}

func inflate(file io.ReaderAt, offset, size int64) ([]byte, error) {
	out, err := io.ReadAll(flate.NewReader(io.NewSectionReader(file, offset, size)))
	if err != nil {
		return nil, fmt.Errorf("dictionary: %w", err)
	}
	return out, nil
}

// Fold maps spellings that should find each other to one key: it drops case
// and accents and treats hyphens and underscores as spaces.
func Fold(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.Is(unicode.Mn, r):
			return -1
		case r == '-' || r == '_':
			return ' '
		case r == '’':
			return '\''
		}
		return unicode.ToLower(r)
	}, norm.NFD.String(s))
	return strings.Join(strings.Fields(s), " ")
}

type meaning struct {
	id  int
	pos byte
}

// entry is a word of the index during a scan. It is reused for the next word.
type entry struct {
	lower    []byte
	style    byte
	explicit []byte
	meanings []meaning
}

// spelling returns the word as written.
func (e *entry) spelling() string {
	switch e.style {
	case CaseTitle:
		return TitleCase(string(e.lower))
	case CaseFirst:
		return UpperFirst(string(e.lower))
	case CaseExplicit:
		return string(e.explicit)
	}
	return string(e.lower)
}

// scan walks the whole index in order. That takes a few milliseconds, which is
// cheaper than keeping 128,000 words in a map.
func (d *Dictionary) scan(visit func(*entry)) error {
	next := make([]int, len(d.topics))
	for i, t := range d.topics {
		next[i] = t.first
	}
	var e entry
	suffixes, spellings, topics, distances := d.ix.Suffixes, d.ix.Spellings, d.ix.Topics, d.ix.Distances
	for i, prefix := range d.ix.Prefixes {
		end := bytes.IndexByte(suffixes, '\n')
		if end < 0 || int(prefix) > len(e.lower) || i >= len(d.ix.Case) {
			return errCorrupt
		}
		e.lower = append(e.lower[:prefix], suffixes[:end]...)
		suffixes = suffixes[end+1:]
		if e.style = d.ix.Case[i]; e.style == CaseExplicit {
			e.explicit, spellings, _ = bytes.Cut(spellings, []byte("\n"))
		}
		e.meanings = e.meanings[:0]
		for {
			if len(topics) == 0 {
				return errCorrupt
			}
			t := topics[0]
			topics = topics[1:]
			if t == EndOfWord {
				break
			}
			delta, n := binary.Varint(distances)
			if n <= 0 || int(t) >= len(next) {
				return errCorrupt
			}
			distances = distances[n:]
			id := next[t] + int(delta)
			next[t] = max(next[t], id+1)
			e.meanings = append(e.meanings, meaning{id, d.topics[t].pos})
		}
		visit(&e)
	}
	return nil
}

// TitleCase capitalises every space-separated part.
func TitleCase(s string) string {
	parts := strings.Split(s, " ")
	for i, p := range parts {
		parts[i] = UpperFirst(p)
	}
	return strings.Join(parts, " ")
}

// UpperFirst capitalises the first letter.
func UpperFirst(s string) string {
	for i, r := range s {
		if i == 0 {
			return string(unicode.ToUpper(r)) + s[len(string(r)):]
		}
	}
	return s
}

// foldsTo reports whether Fold(word) == key for a word already in lower case,
// without allocating for the ASCII words that make up nearly all of the index.
func foldsTo(word []byte, key string) bool {
	for i, c := range word {
		if c >= 0x80 {
			return Fold(string(word)) == key
		}
		if c == '-' {
			c = ' '
		}
		if i >= len(key) || c != key[i] {
			return false
		}
	}
	return len(word) == len(key)
}

// base is a word that a typed word may be an inflection of.
type base struct {
	key       string // folded
	pos       byte
	irregular bool // listed by WordNet, not guessed from the ending
}

// Regular English inflections, after WordNet's own rules.
var endings = []struct {
	pos       byte
	from, to  string
	unlessEnd string
}{
	{'n', "es", "", ""}, {'n', "s", "", "ss"}, {'n', "ies", "y", ""}, {'n', "men", "man", ""},
	{'v', "es", "", ""}, {'v', "s", "", "ss"}, {'v', "ies", "y", ""},
	{'v', "ed", "e", ""}, {'v', "ed", "", ""}, {'v', "ied", "y", ""},
	{'v', "ing", "e", ""}, {'v', "ing", "", ""},
	{'a', "er", "", ""}, {'a', "er", "e", ""}, {'a', "ier", "y", ""},
	{'a', "est", "", ""}, {'a', "est", "e", ""}, {'a', "iest", "y", ""},
}

// bases lists what key could be an inflection of, irregular forms first.
func (d *Dictionary) bases(key string) []base {
	var out []base
	add := func(b base) {
		if !slices.ContainsFunc(out, func(o base) bool { return o.key == b.key && o.pos == b.pos }) {
			out = append(out, b)
		}
	}
	for line := range bytes.Lines(d.ix.Forms) {
		form, rest, _ := bytes.Cut(bytes.TrimSuffix(line, []byte("\n")), []byte("\t"))
		if foldsTo(form, key) {
			word, pos, _ := strings.Cut(string(rest), "\t")
			add(base{Fold(word), pos[0], true})
		}
	}
	for _, e := range endings {
		stem, ok := strings.CutSuffix(key, e.from)
		// Two letters are enough for "goes", but "his" isn't a plural.
		if ok && len(stem) > 1 && (len(stem) > 2 || e.from != "s") && (e.unlessEnd == "" || !strings.HasSuffix(key, e.unlessEnd)) {
			add(base{stem + e.to, e.pos, false})
		}
	}
	return out
}

var partsOfSpeech = map[byte]string{'n': "noun", 'v': "verb", 'a': "adjective", 'r': "adverb"}

// match is an index entry that answers the lookup.
type match struct {
	word     string
	meanings []meaning
	rank     int // order among the matches
}

// synonym is a word that shares a meaning. Words that mostly have that meaning
// (a low rank) are the better synonyms.
type synonym struct {
	word string
	rank int
}

// Lookup finds a word or phrase as written, or else the words it is an
// inflection of ("mice", "went"). Without a match the result has no groups.
func (d *Dictionary) Lookup(text string) (api.Definition, error) {
	out := api.Definition{Groups: []api.DefinitionGroup{}}
	text = strings.TrimSpace(norm.NFC.String(text))
	key := Fold(text)
	if key == "" {
		return out, nil
	}
	lower := text == strings.ToLower(text)
	bases := d.bases(key)
	var exact, inflected, irregular []match
	err := d.scan(func(e *entry) {
		if foldsTo(e.lower, key) {
			// "polish" shows polish before Polish, and "Polish" the reverse.
			m := match{word: e.spelling(), meanings: slices.Clone(e.meanings)}
			switch {
			case m.word == text:
			case strings.EqualFold(m.word, text):
				m.rank = 1
			default:
				m.rank = 2
			}
			exact = append(exact, m)
		}
		for i, b := range bases {
			if !foldsTo(e.lower, b.key) {
				continue
			}
			m := match{word: e.spelling(), rank: 2 * i}
			if e.style != CaseLower {
				m.rank++ // "cats" are cats before CAT scans
			}
			for _, s := range e.meanings {
				if s.pos == b.pos {
					m.meanings = append(m.meanings, s)
				}
			}
			if len(m.meanings) == 0 {
				continue
			}
			inflected = append(inflected, m)
			if b.irregular {
				irregular = append(irregular, m)
			}
		}
	})
	if err != nil {
		return out, err
	}
	for _, m := range [][]match{exact, inflected, irregular} {
		slices.SortStableFunc(m, func(a, b match) int { return cmp.Compare(a.rank, b.rank) })
	}

	// "left" is a word of its own, then a form of "leave". But "led" in lower
	// case is a form of "lead" before it is an LED.
	matches := exact
	if lower || len(exact) > 0 && exact[0].word != text {
		matches = slices.Concat(exact, irregular)
	}
	common := slices.ContainsFunc(exact, func(m match) bool { return m.word == strings.ToLower(m.word) })
	if len(inflected) > 0 && (len(exact) == 0 || lower && !common) {
		matches = slices.Concat(inflected, exact)
		out.InflectedForm = text
	}
	if err := d.describe(&out, matches); err != nil {
		return api.Definition{}, err
	}
	return out, nil
}

// describe fills out.Groups with the matches' meanings by part of speech. A
// meaning that matches share ("ax" and "axe") is listed once.
func (d *Dictionary) describe(out *api.Definition, matches []match) error {
	var ids [][]int // per group
	synonyms := map[int][]synonym{}
	for _, m := range matches {
		groupOf := map[byte]int{}
		for _, s := range m.meanings {
			if _, ok := synonyms[s.id]; ok {
				continue
			}
			g, ok := groupOf[s.pos]
			if !ok {
				g = len(ids)
				groupOf[s.pos] = g
				ids = append(ids, nil)
				out.Groups = append(out.Groups, api.DefinitionGroup{Word: m.word, PartOfSpeech: partsOfSpeech[s.pos]})
			}
			ids[g] = append(ids[g], s.id)
			synonyms[s.id] = nil
		}
	}
	if len(ids) == 0 {
		return nil
	}
	texts, err := d.texts(slices.Sorted(maps.Keys(synonyms)))
	if err != nil {
		return err
	}
	err = d.scan(func(e *entry) {
		for rank, s := range e.meanings {
			if words, ok := synonyms[s.id]; ok {
				synonyms[s.id] = append(words, synonym{e.spelling(), rank})
			}
		}
	})
	if err != nil {
		return err
	}
	for g := range out.Groups {
		group := &out.Groups[g]
		self := Fold(group.Word)
		for _, id := range ids[g] {
			sense := api.DefinitionSense{Synonyms: []string{}}
			sense.Definition, sense.Example, _ = strings.Cut(texts[id], "\t")
			words := slices.Clone(synonyms[id])
			slices.SortStableFunc(words, func(a, b synonym) int { return cmp.Compare(a.rank, b.rank) })
			for _, w := range words {
				if Fold(w.word) != self {
					sense.Synonyms = append(sense.Synonyms, w.word)
				}
			}
			group.Senses = append(group.Senses, sense)
		}
	}
	return nil
}

// texts reads the "definition" or "definition\texample" lines of the sorted
// meaning ids, inflating each block that holds one of them once.
func (d *Dictionary) texts(ids []int) (map[int]string, error) {
	out := make(map[int]string, len(ids))
	for _, b := range d.blocks {
		n, _ := slices.BinarySearch(ids, b.first+b.count)
		if n == 0 {
			continue
		}
		raw, err := inflate(d.file, b.offset, b.size)
		if err != nil {
			return nil, err
		}
		i := b.first
		for line := range bytes.Lines(raw) {
			if n == 0 {
				break
			}
			if i == ids[0] {
				out[i] = string(bytes.TrimSuffix(line, []byte("\n")))
				ids, n = ids[1:], n-1
			}
			i++
		}
		if n > 0 {
			return nil, errCorrupt
		}
	}
	if len(ids) > 0 {
		return nil, errCorrupt
	}
	return out, nil
}
