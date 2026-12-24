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
	"regexp"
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

// Keys start with what they are, so all kinds share one sorted list.
const (
	keyJapanese = "j"
	keyEnglish  = "e"
	keyRomaji   = "r" // only for romaji that doesn't read back as its kana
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
	raw, err := io.ReadAll(io.LimitReader(flate.NewReader(io.NewSectionReader(ix.file, at, size)), maxBlock+1))
	if err != nil {
		return nil, errors.Join(errCorrupt, err)
	}
	if len(raw) > maxBlock {
		return nil, errCorrupt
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
			out = append(out, w.entry(ix, key))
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
	var out []api.JapaneseEntry
	for _, kana := range romajiReadings(text) {
		found, err := ix.lookupIf(keyJapanese+foldJapanese(kana), wanted)
		if err != nil {
			return nil, err
		}
		if len(found) > 0 {
			out = found
			break
		}
	}
	for _, long := range longVowels {
		found, err := ix.lookupIf(keyRomaji+foldRomaji(long.Replace(normalRomaji(text))), wanted)
		if err != nil {
			return nil, err
		}
		if len(found) > 0 {
			// A word can be under both keys: こんにちは and the misspelt こんにちわ.
			for _, e := range found {
				if !slices.ContainsFunc(out, func(o api.JapaneseEntry) bool { return o.Kanji == e.Kanji && o.Kana == e.Kana }) {
					out = append(out, e)
				}
			}
			break
		}
	}
	return out[:min(len(out), maxEntries)], nil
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
		if r.Whole != "" { // "what's up" is a phrase; "what's cat" is a question
			if out, err := ix.lookupText(r.Whole); err != nil || len(out) > 0 {
				return out, err
			}
		}
		out, err := ix.lookupText(r.Text)
		if err != nil || len(out) > 0 || HasJapanese(r.Text) {
			return out, err
		}
		return ix.lookupRomaji(r.Text, anyWord)
	case RomajiWord, ToEnglish:
		if HasJapanese(r.Text) {
			return ix.lookupText(r.Text)
		}
		// "potato" could be romaji too, but nobody means that. An explicit "in
		// english" only needs a well-known word: "dewa" is also a place name.
		english, err := ix.find(keyEnglish + foldEnglish(r.Text))
		if err != nil || len(english) > 0 && r.Kind == RomajiWord {
			return nil, err
		}
		if len(english) == 0 && r.Kind == ToEnglish {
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

// entry renders a word for the form or the meaning that was looked up.
func (w word) entry(ix *Index, key string) api.JapaneseEntry {
	kind, folded := key[:1], key[1:]
	isAsked := func(s sense) bool {
		return kind == keyEnglish && slices.ContainsFunc(s.Gloss, func(g string) bool { return slices.Contains(glossKeys(g), folded) })
	}
	// Some meanings belong to some forms only: この間 is "meanwhile" as このかん
	// and "the other day" as このあいだ.
	var asked sense
	if i := slices.IndexFunc(w.Senses, isAsked); i >= 0 {
		asked = w.Senses[i]
	}
	writes := func(f form) bool { return kind == keyJapanese && foldJapanese(f.Text) == folded }
	// A misspelt reading leads to the right one: こんにちわ to こんにちは.
	reads := func(f form) bool {
		return !f.Odd && (writes(f) || kind == keyRomaji && foldRomaji(w.romaji(f)) == folded)
	}
	kanji, kana := w.bestForms(asked, writes, reads)

	out := api.JapaneseEntry{Kanji: kanji.Text, Kana: kana.Text, OtherReadings: []string{}, Senses: []api.JapaneseSense{}}
	seen := []string{foldJapanese(kana.Text)}
	for _, f := range w.Kana {
		if f.Hidden || f.Odd || kanji.Text == "" || !applies(f.For, kanji.Text) || slices.Contains(seen, foldJapanese(f.Text)) || len(out.OtherReadings) == maxReadings {
			continue
		}
		seen = append(seen, foldJapanese(f.Text))
		out.OtherReadings = append(out.OtherReadings, f.Text)
	}

	var senses, first []sense
	for _, s := range w.Senses {
		switch {
		case kanji.Text != "" && !applies(s.ForKanji, kanji.Text), !applies(s.ForKana, kana.Text):
		case isAsked(s):
			first = append(first, s)
		default:
			senses = append(senses, s)
		}
	}
	senses = append(first, senses...)
	if len(senses) == 0 {
		senses = w.Senses
	}
	out.Romaji = w.romaji(kana)
	out.UsuallyKana = kanji.Text != "" && len(senses) > 0 && slices.Contains(senses[0].Usage, "uk")
	if out.Kanji != "" && !out.UsuallyKana {
		out.Ruby = ix.ruby(out.Kanji, out.Kana)
	} else {
		out.Ruby = []api.RubyText{{Text: out.Kana}}
	}
	for _, s := range senses[:min(len(senses), maxSenses)] {
		out.Senses = append(out.Senses, api.JapaneseSense{
			PartsOfSpeech: labels(s.Pos, partOfSpeech),
			Meanings:      s.Gloss[:min(len(s.Gloss), maxMeanings)],
			Notes:         append(labels(s.Usage, func(t string) string { return usage[t] }), s.Info...),
		})
	}
	return out
}

// bestForms picks a spelling and a reading that belong together: the ones that
// were looked up, or else the best to show for the meaning that was asked for.
func (w word) bestForms(asked sense, writes, reads func(form) bool) (kanji, kana form) {
	cost := func(i int, f form, wanted bool) int {
		if !wanted {
			i += 1000
		}
		if f.Odd {
			i += 200
		}
		if !f.Common {
			i += 100
		}
		// １人 is listed before 一人, but isn't how the word is taught.
		if strings.ContainsFunc(f.Text, unicode.IsDigit) {
			i += 50
		}
		return i
	}
	kana = w.Kana[0]
	best := 1 << 30
	for i, r := range w.Kana {
		if r.Hidden || !applies(asked.ForKana, r.Text) {
			continue
		}
		// A common reading matters more than how common its kanji are: ちょっと
		// with the rare 一寸 comes before チョット.
		reading := 4 * cost(i, r, reads(r))
		// Readings without kanji to show: カラオケ has 空オケ as a rare spelling
		// of からオケ only.
		if !slices.ContainsFunc(w.Kanji, func(k form) bool { return !k.Hidden && applies(r.For, k.Text) }) {
			if c := reading + 1350; c < best {
				best, kanji, kana = c, form{}, r
			}
		}
		for j, k := range w.Kanji {
			if k.Hidden || !applies(asked.ForKanji, k.Text) || !applies(r.For, k.Text) {
				continue
			}
			if c := reading + cost(j, k, writes(k)); c < best {
				best, kanji, kana = c, k, r
			}
		}
	}
	return kanji, kana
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

// verbInHa matches 入る, 嵌まる, 嵌める, 離す and 憚る written in kana.
var verbInHa = regexp.MustCompile(`^は(?:い[るりっ]|ま[るりっ]|め[るてた]|な[すれ]|ばか)`)

// romaji spells a reading of this word. In greetings, phrases and the like the
// particle は is pronounced "wa": こんにちは, ではまた, とはいえ. Laughter (ははは),
// nouns (葉) and verbs (手に入る, 型にはまる) keep "ha".
func (w word) romaji(f form) string {
	phrase := slices.ContainsFunc(w.Senses[0].Pos, func(t string) bool {
		return t == "prt" || t == "conj" || t == "int" || t == "exp"
	})
	if !phrase || !strings.Contains(f.Text, "は") {
		return Romaji(f.Text)
	}
	rs := []rune(f.Text)
	for i, r := range rs {
		if r != 'は' {
			continue
		}
		last := i == len(rs)-1 && (i == 0 || rs[i-1] != 'は')
		// Within a phrase, only after these and where kanji forms have it too.
		inside := i > 0 && i < len(rs)-1 && strings.ContainsRune("でとにて", rs[i-1]) && !verbInHa.MatchString(string(rs[i:])) &&
			(len(w.Kanji) == 0 || strings.Contains(w.Kanji[0].Text, string(rs[i-1:i+1])))
		if last || inside {
			rs[i] = 'わ'
		}
	}
	return Romaji(string(rs))
}
