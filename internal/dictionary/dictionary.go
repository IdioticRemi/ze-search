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

// accented reports whether s has accents, which Fold drops: "rosé" isn't a form
// of "rise".
func accented(s string) bool {
	return strings.ContainsFunc(norm.NFD.String(s), func(r rune) bool { return unicode.Is(unicode.Mn, r) })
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
	irregular bool // listed by WordNet, not guessed from the spelling
	fallback  bool // counts only if no likelier base exists
}

// regularBases lists what word could be a regular inflection of, likeliest
// first. When the spelling settles it, only the first that exists counts:
// "hoping" is hope, because hop would double its p. Otherwise all do: "routed"
// is route or rout, and "corpses" could be corps.
func regularBases(word string, pos byte) (bases []string, all bool) {
	switch word { // the rules would put doe and lense first
	case "does":
		return []string{"do", "doe"}, true
	case "lenses":
		return []string{"lens"}, true
	}
	if pos == 'n' || pos == 'v' {
		if stem, ok := strings.CutSuffix(word, "s"); ok && len(stem) > 1 && !strings.HasSuffix(stem, "s") {
			e, ok := strings.CutSuffix(stem, "e")
			switch {
			case !ok || len(e) < 2:
			case strings.HasSuffix(e, "i"):
				return []string{stem, strings.TrimSuffix(e, "i") + "y"}, false // "movies", "cities"
			case strings.HasSuffix(e, "ss") || strings.HasSuffix(e, "x") || strings.HasSuffix(e, "z") || strings.HasSuffix(e, "ch") || strings.HasSuffix(e, "sh"):
				return []string{e, stem}, true // "crosses", "caches"
			case strings.HasSuffix(e, "s") || strings.HasSuffix(e, "o"):
				return []string{stem, e}, true // "senses", "shoes", but also "buses", "goes"
			}
			return []string{stem}, true
		}
		if stem, ok := strings.CutSuffix(word, "men"); ok && pos == 'n' && len(stem) > 1 {
			return []string{stem + "man"}, true
		}
	}
	for _, ending := range map[byte][]string{'v': {"ed", "ing"}, 'a': {"er", "est"}}[pos] {
		stem, ok := strings.CutSuffix(word, ending)
		if !ok || len(stem) < 2 {
			continue
		}
		vowel := func(i int) bool { return i >= 0 && strings.IndexByte("aeiou", stem[i]) >= 0 }
		n := len(stem)
		switch {
		case stem[n-1] == 'i' && ending != "ing":
			return []string{stem + "e", stem, stem[:n-1] + "y"}, false // "tied", "skied", "cried"
		case !vowel(n-1) && stem[n-1] == stem[n-2]:
			return []string{stem, stem[:n-1], stem + "e"}, false // "telling", "blogging", "silhouetted"
		case !vowel(n-1) && vowel(n-2) && !vowel(n-3) && stem[n-1] != 'y':
			return []string{stem + "e", stem}, false // "hoping", "opening"
		case stem[n-1] == 'y':
			return []string{stem, stem + "e"}, false // "playing", "eying"
		case ending == "ing" && strings.HasSuffix(stem, "ng"):
			return []string{stem, stem + "e"}, true // "swinging", "changing"
		}
		return []string{stem + "e", stem}, true // "tinged", "routed", "walked"
	}
	return nil, false
}

// bases lists what key could be an inflection of, irregular forms first.
func (d *Dictionary) bases(key string) []base {
	var out []base
	add := func(b base) {
		if !slices.ContainsFunc(out, func(o base) bool { return o.key == b.key && o.pos == b.pos }) {
			out = append(out, b)
		}
	}
	// Verb phrases inflect their first word: "kicked the bucket".
	verb, object, phrase := strings.Cut(key, " ")
	for line := range bytes.Lines(d.ix.Forms) {
		form, rest, _ := bytes.Cut(bytes.TrimSuffix(line, []byte("\n")), []byte("\t"))
		word, pos, ok := strings.Cut(string(rest), "\t")
		if !ok || pos == "" {
			continue
		}
		if foldsTo(form, key) {
			add(base{key: Fold(word), pos: pos[0], irregular: true})
		}
		if phrase && pos == "v" && foldsTo(form, verb) {
			add(base{key: Fold(word) + " " + object, pos: 'v', irregular: true})
		}
	}
	// The likeliest of each part of speech come first: "attaches" is attach
	// before attache.
	for i := range 3 {
		regular := func(word, rest string, pos byte) {
			if keys, all := regularBases(word, pos); i < len(keys) {
				add(base{key: keys[i] + rest, pos: pos, fallback: i > 0 && !all})
			}
		}
		for _, pos := range []byte("nva") {
			regular(key, "", pos)
		}
		if phrase {
			regular(verb, " "+object, 'v')
		}
	}
	return out
}

var partsOfSpeech = map[byte]string{'n': "noun", 'v': "verb", 'a': "adjective", 'r': "adverb"}

// match is an index entry that answers the lookup.
type match struct {
	word     string
	meanings []meaning
	rank     int  // order among the matches
	base     base // of an inflection
	acronym  bool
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
	bases := d.bases(key)
	var exact, irregular, regular []match
	err := d.scan(func(e *entry) {
		if foldsTo(e.lower, key) {
			// "polish" shows polish before Polish, and "Polish" the reverse.
			m := match{word: e.spelling(), meanings: slices.Clone(e.meanings), acronym: e.style == CaseExplicit}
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
			m := match{word: e.spelling(), rank: i, base: b}
			if e.style != CaseLower {
				m.rank += len(bases) // "uses" is a form of use before US
			}
			for _, s := range e.meanings {
				if s.pos == b.pos {
					m.meanings = append(m.meanings, s)
				}
			}
			switch {
			case len(m.meanings) == 0:
			case b.irregular:
				irregular = append(irregular, m)
			default:
				regular = append(regular, m)
			}
		}
	})
	if err != nil {
		return out, err
	}
	for _, m := range [][]match{exact, irregular, regular} {
		slices.SortStableFunc(m, func(a, b match) int { return cmp.Compare(a.rank, b.rank) })
	}
	known := len(exact) > 0
	listed := map[byte]bool{}
	for _, m := range irregular {
		listed[m.base.pos] = true
	}
	found := map[byte]bool{}
	regular = slices.DeleteFunc(regular, func(m match) bool {
		pos := m.base.pos
		switch {
		case m.base.fallback && (found[pos] || listed[pos]), // "dying" is die, not dye
			pos == 'a' && (known || listed['a']),       // "number" isn't "more numb"
			known && len(key) == 4 && key[1:] == "eed": // "seed" isn't a form of "see"
			return true
		case len(key) == 3 && key[2] == 's': // "ads", but not "gas", "was" or "his"
			return known || len(irregular) > 0 || key == "his" || key == "its"
		}
		found[pos] = true
		return false
	})

	// "left" is a word of its own, then a form of "leave". But "led" in lower
	// case is a form of "lead" before it is an LED, and "LED" is nothing else.
	inflected := slices.Concat(irregular, regular)
	if len(irregular) > 0 && irregular[0].base.pos == 'r' {
		inflected = slices.Concat(regular, irregular) // "deeper" is deep before deeply
	}
	matches := slices.Concat(exact, inflected)
	common := slices.ContainsFunc(exact, func(m match) bool { return m.word == strings.ToLower(m.word) })
	switch lower := strings.ToLower(text); {
	case !known:
		out.InflectedForm = text
	case text != lower && exact[0].word == text, accented(text):
		matches = exact
	case common, len(inflected) == 0:
	case len(irregular) > 0 || !exact[0].acronym: // "windows", but AIDS before aid
		matches = slices.Concat(inflected, exact)
		out.InflectedForm = text
	}
	if len(matches) == 0 {
		out.InflectedForm = ""
	}
	// Keep each word's parts of speech together.
	first := map[string]int{}
	for i, m := range matches {
		if _, ok := first[m.word]; !ok {
			first[m.word] = i
		}
	}
	slices.SortStableFunc(matches, func(a, b match) int { return cmp.Compare(first[a.word], first[b.word]) })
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
