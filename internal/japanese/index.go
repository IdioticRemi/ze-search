package japanese

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash/crc32"
	"io"
	"os"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/IdioticRemi/ze-search/internal/api"
)

// The index file holds, in this order:
//
//	magic
//	word blocks   blockWords words each, as deflated JSON
//	key blocks    up to blockKeys sorted keys each, deflated
//	footer        deflated JSON: what the dictionary is and where blocks are
//	trailer       footer size and CRC-32 of everything before the CRC
//
// Only the footer stays in memory. A lookup reads one key block and the word
// blocks of its matches.
const (
	magic       = "ze-jmdict1\n"
	blockWords  = 32
	blockKeys   = 256
	trailerSize = 8
	// maxBlock bounds what one block may inflate to. Real ones stay under 100 kB.
	maxBlock = 8 << 20
)

// Keys start with what they are, so both kinds share one sorted list.
const (
	keyJapanese = "j"
	keyEnglish  = "e"
)

var errCorrupt = errors.New("japanese: corrupt index")

type footer struct {
	Version   string   `json:"version"`
	Date      string   `json:"date"`
	Words     int      `json:"words"`
	WordSizes []int64  `json:"wordSizes"`
	FirstKeys []string `json:"firstKeys"`
	KeySizes  []int64  `json:"keySizes"`
}

// word is a JMdict entry, reduced to what a lookup shows.
type word struct {
	Kanji  []form  `json:"k,omitempty"`
	Kana   []form  `json:"r"`
	Senses []sense `json:"s"`
}

type form struct {
	Text   string `json:"t"`
	Common bool   `json:"c,omitempty"`
	// Hidden forms are misspellings that only exist to be found.
	Hidden bool `json:"h,omitempty"`
	// Odd forms are rare, outdated or irregular.
	Odd bool `json:"o,omitempty"`
	// For lists the kanji forms a reading belongs to; nil means all.
	For []string `json:"f,omitzero"`
}

type sense struct {
	Pos   []string `json:"p,omitempty"`
	Usage []string `json:"u,omitempty"`
	Info  []string `json:"i,omitempty"`
	Gloss []string `json:"g"`
	// ForKanji and ForKana restrict the sense to some forms; nil means all.
	ForKanji []string `json:"fk,omitzero"`
	ForKana  []string `json:"fr,omitzero"`
}

// Index is an open index file, safe for concurrent use.
type Index struct {
	file        *os.File
	size        int64
	foot        footer
	wordOffsets []int64
	keyOffsets  []int64
}

// openIndex checks the whole file against its checksum once.
func openIndex(path string) (*Index, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	ix, err := readIndex(f)
	if err != nil {
		f.Close()
		return nil, err
	}
	return ix, nil
}

func readIndex(f *os.File) (*Index, error) {
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	size := info.Size()
	if size < int64(len(magic)+trailerSize) {
		return nil, errCorrupt
	}
	sum := crc32.NewIEEE()
	if _, err := io.Copy(sum, io.NewSectionReader(f, 0, size-4)); err != nil {
		return nil, err
	}
	head, tail := make([]byte, len(magic)), make([]byte, trailerSize)
	if _, err := f.ReadAt(head, 0); err != nil {
		return nil, err
	}
	if _, err := f.ReadAt(tail, size-trailerSize); err != nil {
		return nil, err
	}
	footSize := int64(binary.BigEndian.Uint32(tail))
	footAt := size - trailerSize - footSize
	if string(head) != magic || binary.BigEndian.Uint32(tail[4:]) != sum.Sum32() || footAt < int64(len(magic)) {
		return nil, errCorrupt
	}
	ix := &Index{file: f, size: size}
	raw, err := ix.inflate(footAt, footSize)
	if err != nil {
		return nil, err
	}
	if json.Unmarshal(raw, &ix.foot) != nil || len(ix.foot.FirstKeys) != len(ix.foot.KeySizes) {
		return nil, errCorrupt
	}
	at := int64(len(magic))
	offsets := func(sizes []int64) []int64 {
		out := make([]int64, len(sizes))
		for i, n := range sizes {
			out[i] = at
			at += n
		}
		return out
	}
	ix.wordOffsets = offsets(ix.foot.WordSizes)
	ix.keyOffsets = offsets(ix.foot.KeySizes)
	if at != footAt {
		return nil, errCorrupt
	}
	return ix, nil
}

func (ix *Index) Close() error { return ix.file.Close() }

func (ix *Index) inflate(at, size int64) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(flate.NewReader(io.NewSectionReader(ix.file, at, size)), maxBlock))
	if err != nil {
		return nil, errors.Join(errCorrupt, err)
	}
	return raw, nil
}

// find returns the numbers of the words listed under key, best first.
func (ix *Index) find(key string) ([]int, error) {
	b, exact := slices.BinarySearch(ix.foot.FirstKeys, key)
	if !exact {
		b--
	}
	if b < 0 {
		return nil, nil
	}
	raw, err := ix.inflate(ix.keyOffsets[b], ix.foot.KeySizes[b])
	if err != nil {
		return nil, err
	}
	number := func() int {
		n, size := binary.Uvarint(raw)
		if size <= 0 || n > 1<<31 {
			raw = nil
			return -1
		}
		raw = raw[size:]
		return int(n)
	}
	var current []byte
	for len(raw) > 0 {
		shared, rest := number(), number()
		if shared < 0 || rest < 0 || shared > len(current) || rest > len(raw) {
			return nil, errCorrupt
		}
		current = append(current[:shared], raw[:rest]...)
		raw = raw[rest:]
		count := number()
		order := bytes.Compare(current, []byte(key))
		var words []int
		for range count {
			n := number()
			if n < 0 {
				return nil, errCorrupt
			}
			if order == 0 {
				words = append(words, n)
			}
		}
		if order >= 0 {
			return words, nil
		}
	}
	return nil, nil
}

func (ix *Index) word(n int) (word, error) {
	b := n / blockWords
	if b >= len(ix.wordOffsets) {
		return word{}, errCorrupt
	}
	raw, err := ix.inflate(ix.wordOffsets[b], ix.foot.WordSizes[b])
	if err != nil {
		return word{}, err
	}
	var block []word
	if err := json.Unmarshal(raw, &block); err != nil || n%blockWords >= len(block) || len(block[n%blockWords].Kana) == 0 {
		return word{}, errCorrupt
	}
	return block[n%blockWords], nil
}

// maxEntries bounds an answer. Kana like こう have dozens of homophones.
const maxEntries = 6

// lookup finds words by key.
func (ix *Index) lookup(key string) ([]api.JapaneseEntry, error) {
	return ix.lookupIf(key, anyWord)
}

func anyWord(word) bool { return true }

// wellKnown accepts common words and greetings (おはよう isn't marked common).
// Rare words would turn "taken" and "kinda" into Japanese.
func (w word) wellKnown() bool {
	return slices.ContainsFunc(slices.Concat(w.Kanji, w.Kana), func(f form) bool { return f.Common }) ||
		slices.ContainsFunc(w.Senses[0].Pos, func(t string) bool { return t == "int" || t == "exp" })
}

func (ix *Index) lookupIf(key string, wanted func(word) bool) ([]api.JapaneseEntry, error) {
	numbers, err := ix.find(key)
	if err != nil {
		return nil, err
	}
	var out []api.JapaneseEntry
	for _, n := range numbers[:min(len(numbers), maxEntries)] {
		w, err := ix.word(n)
		if err != nil {
			return nil, err
		}
		if wanted(w) {
			out = append(out, w.entry(key))
		}
	}
	return out, nil
}

// lookupText finds text written in kanji or kana, or else in English.
func (ix *Index) lookupText(text string) ([]api.JapaneseEntry, error) {
	if HasJapanese(text) {
		return ix.lookup(keyJapanese + foldJapanese(text))
	}
	en := foldEnglish(text)
	if en == "" {
		return nil, nil
	}
	out, err := ix.lookup(keyEnglish + en)
	if err != nil {
		return nil, err
	}
	if ja, ok := preferred[en]; ok {
		first, err := ix.lookup(keyJapanese + foldJapanese(ja))
		if err != nil {
			return nil, err
		}
		if len(first) > 0 {
			same := func(e api.JapaneseEntry) bool { return e.Kana == first[0].Kana && e.Kanji == first[0].Kanji }
			out = append(first[:1:1], slices.DeleteFunc(out, same)...)
			out = out[:min(len(out), maxEntries)]
		}
	}
	return out, nil
}

func (ix *Index) lookupRomaji(text string, wanted func(word) bool) ([]api.JapaneseEntry, error) {
	for _, kana := range romajiReadings(text) {
		if out, err := ix.lookupIf(keyJapanese+foldJapanese(kana), wanted); err != nil || len(out) > 0 {
			return out, err
		}
	}
	return nil, nil
}

// foldEnglish maps a gloss or a typed phrase to its key: no case, accents,
// punctuation, article or infinitive "to".
func foldEnglish(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.Is(unicode.Mn, r), r == '\'', r == '’':
			return -1
		case unicode.IsLetter(r), unicode.IsDigit(r):
			return unicode.ToLower(r)
		}
		return ' '
	}, norm.NFKD.String(s))
	words := strings.Fields(s)
	if len(words) > 1 && slices.Contains([]string{"to", "a", "an", "the"}, words[0]) {
		words = words[1:]
	}
	return strings.Join(words, " ")
}

// answer looks up what a recognised query asks for.
func (ix *Index) answer(r Request) ([]api.JapaneseEntry, error) {
	switch r.Kind {
	case Word:
		return ix.lookupText(r.Text)
	case ToJapanese:
		out, err := ix.lookupText(r.Text)
		if err != nil || len(out) > 0 || HasJapanese(r.Text) {
			return out, err
		}
		return ix.lookupRomaji(r.Text, anyWord)
	case RomajiWord, ToEnglish:
		if HasJapanese(r.Text) {
			return ix.lookupText(r.Text)
		}
		// "potato" is ポテト in romaji too, but nobody means that.
		english, err := ix.find(keyEnglish + foldEnglish(r.Text))
		if err != nil || len(english) > 0 {
			return nil, err
		}
		if r.Kind == ToEnglish {
			return ix.lookupRomaji(r.Text, anyWord)
		}
		return ix.lookupRomaji(r.Text, word.wellKnown)
	}
	return nil, nil
}

const (
	maxSenses   = 3
	maxMeanings = 5
	maxReadings = 3
)

func applies(list []string, text string) bool { return list == nil || slices.Contains(list, text) }

// entry renders a word for the form that was looked up.
func (w word) entry(key string) api.JapaneseEntry {
	kind, folded := key[:1], key[1:]
	matches := func(f form) bool { return kind == keyJapanese && !f.Hidden && foldJapanese(f.Text) == folded }
	// A misspelt reading leads to the right one: こんにちわ to こんにちは.
	reads := func(f form) bool { return !f.Odd && matches(f) }

	kana := pick(w.Kana, reads, func(form) bool { return true })
	kanji := pick(w.Kanji, matches, func(f form) bool { return !reads(kana) || applies(kana.For, f.Text) })
	if !reads(kana) || !applies(kana.For, kanji.Text) {
		kana = pick(w.Kana, func(form) bool { return false }, func(f form) bool { return applies(f.For, kanji.Text) })
	}
	if kana.Text == "" {
		kana = w.Kana[0]
	}

	out := api.JapaneseEntry{Kanji: kanji.Text, Kana: kana.Text, OtherReadings: []string{}, Senses: []api.JapaneseSense{}}
	seen := []string{foldJapanese(kana.Text)}
	for _, f := range w.Kana {
		if f.Hidden || f.Odd || kanji.Text == "" || !applies(f.For, kanji.Text) || slices.Contains(seen, foldJapanese(f.Text)) || len(out.OtherReadings) == maxReadings {
			continue
		}
		seen = append(seen, foldJapanese(f.Text))
		out.OtherReadings = append(out.OtherReadings, f.Text)
	}

	var senses, asked []sense
	for _, s := range w.Senses {
		switch {
		case kanji.Text != "" && !applies(s.ForKanji, kanji.Text), !applies(s.ForKana, kana.Text):
		case kind == keyEnglish && slices.ContainsFunc(s.Gloss, func(g string) bool { return slices.Contains(glossKeys(g), folded) }):
			asked = append(asked, s) // the meaning that was asked for comes first
		default:
			senses = append(senses, s)
		}
	}
	senses = append(asked, senses...)
	if len(senses) == 0 {
		senses = w.Senses
	}
	out.Romaji = Romaji(kana.Text)
	if topicMarker(kana.Text, senses) {
		out.Romaji = strings.TrimSuffix(out.Romaji, "ha") + "wa"
	}
	out.UsuallyKana = kanji.Text != "" && len(senses) > 0 && slices.Contains(senses[0].Usage, "uk")
	for _, s := range senses[:min(len(senses), maxSenses)] {
		out.Senses = append(out.Senses, api.JapaneseSense{
			PartsOfSpeech: labels(s.Pos, partOfSpeech),
			Meanings:      s.Gloss[:min(len(s.Gloss), maxMeanings)],
			Notes:         append(labels(s.Usage, func(t string) string { return usage[t] }), s.Info...),
		})
	}
	return out
}

// pick returns the form that was looked up, or else the best one to show.
func pick(forms []form, matches, allowed func(form) bool) form {
	best, bestCost := form{}, 1<<30
	for i, f := range forms {
		if !allowed(f) {
			continue
		}
		cost := i
		if !matches(f) {
			cost += 1000
		}
		if f.Hidden {
			cost += 500
		}
		if f.Odd {
			cost += 200
		}
		if !f.Common {
			cost += 100
		}
		// １人 is listed before 一人, but isn't how the word is taught.
		if strings.ContainsFunc(f.Text, unicode.IsDigit) {
			cost += 50
		}
		if cost < bestCost {
			best, bestCost = f, cost
		}
	}
	return best
}

func labels(tags []string, label func(string) string) []string {
	out := []string{}
	for _, t := range tags {
		if l := label(t); l != "" && !slices.Contains(out, l) {
			out = append(out, l)
		}
	}
	return out
}

// topicMarker reports whether the final は is the particle, pronounced "wa",
// as in こんにちは and では. Laughter (ははは) and nouns (は, 葉) keep "ha".
func topicMarker(kana string, senses []sense) bool {
	if !strings.HasSuffix(kana, "は") || strings.HasSuffix(kana, "はは") || len(senses) == 0 {
		return false
	}
	return slices.ContainsFunc(senses[0].Pos, func(t string) bool {
		return t == "prt" || t == "conj" || t == "int" || t == "exp"
	})
}
