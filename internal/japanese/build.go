package japanese

import (
	"archive/tar"
	"bufio"
	"bytes"
	"cmp"
	"compress/flate"
	"compress/gzip"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"hash/crc32"
	"io"
	"math"
	"path"
	"slices"
	"strings"
	"unicode/utf8"
)

// errInvalid means the download isn't the dictionary we expect.
var errInvalid = errors.New("japanese: invalid dictionary file")

const (
	// maxUnpacked bounds the archive's contents (119 MB in December 2026).
	maxUnpacked = 512 << 20
	// maxWordJSON bounds one entry, which the JSON decoder holds in memory. The
	// largest real one has 12 kB.
	maxWordJSON = 1 << 20

	maxKeyBytes    = 120
	maxGlossWords  = 6
	maxWordsPerKey = 12
	storedSenses   = 10
	storedGlosses  = 8
	storedInfoLen  = 160
)

// source is an entry of jmdict-simplified.
type source struct {
	Kanji []sourceForm  `json:"kanji"`
	Kana  []sourceForm  `json:"kana"`
	Sense []sourceSense `json:"sense"`
}

type sourceForm struct {
	Text           string   `json:"text"`
	Common         bool     `json:"common"`
	Tags           []string `json:"tags"`
	AppliesToKanji []string `json:"appliesToKanji"`
}

type sourceSense struct {
	PartOfSpeech   []string `json:"partOfSpeech"`
	AppliesToKanji []string `json:"appliesToKanji"`
	AppliesToKana  []string `json:"appliesToKana"`
	Misc           []string `json:"misc"`
	Dialect        []string `json:"dialect"`
	Info           []string `json:"info"`
	Gloss          []struct {
		Lang string `json:"lang"`
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"gloss"`
}

// budget fails once more than left bytes are read between resets, so a single
// huge value can't fill the memory.
type budget struct {
	r    io.Reader
	left int64
}

func (b *budget) Read(p []byte) (int, error) {
	if b.left <= 0 {
		return 0, fmt.Errorf("%w: value too large", errInvalid)
	}
	n, err := b.r.Read(p[:min(int64(len(p)), b.left)])
	b.left -= int64(n)
	return n, err
}

// build turns a jmdict-simplified .json.tgz into an index file. Entries are
// streamed; only the keys are held in memory, packed into one buffer. Nothing
// from the archive is unpacked to disk and its file names are not used.
func build(ctx context.Context, archive io.Reader, out io.Writer, version string, minWords int) error {
	err := buildIndex(ctx, archive, out, version, minWords)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// contextReader ends reading, however much there is, when ctx does.
type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (c contextReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

func buildIndex(ctx context.Context, archive io.Reader, out io.Writer, version string, minWords int) error {
	gz, err := gzip.NewReader(contextReader{ctx, archive})
	if err != nil {
		return fmt.Errorf("%w: %v", errInvalid, err)
	}
	unpacked := &io.LimitedReader{R: contextReader{ctx, gz}, N: maxUnpacked}
	files := tar.NewReader(unpacked)
	for {
		h, err := files.Next()
		if err != nil {
			return fmt.Errorf("%w: no JSON file in the archive: %v", errInvalid, err)
		}
		if h.Typeflag == tar.TypeReg && path.Ext(h.Name) == ".json" {
			break
		}
	}
	w := newIndexWriter(out)
	w.foot.Version = version
	in := &budget{r: files, left: maxWordJSON}
	if err := readDictionary(in, w); err != nil {
		return err
	}
	// gzip's own checksum comes last.
	if _, err := io.Copy(io.Discard, unpacked); err != nil || unpacked.N == 0 {
		return fmt.Errorf("%w: incomplete or oversized archive: %v", errInvalid, err)
	}
	if w.foot.Words < minWords {
		return fmt.Errorf("%w: only %d words", errInvalid, w.foot.Words)
	}
	return w.finish(ctx)
}

func readDictionary(in *budget, w *indexWriter) error {
	invalid := func(err error) error { return fmt.Errorf("%w: %v", errInvalid, err) }
	dec := json.NewDecoder(in)
	expect := func(d json.Delim) error {
		t, err := dec.Token()
		if err != nil {
			return invalid(err)
		}
		if t != d {
			return invalid(fmt.Errorf("got %v, want %v", t, d))
		}
		return nil
	}
	if err := expect('{'); err != nil {
		return err
	}
	for dec.More() {
		in.left = maxWordJSON
		field, err := dec.Token()
		if err != nil {
			return invalid(err)
		}
		switch field {
		case "dictDate":
			err = dec.Decode(&w.foot.Date)
		case "words":
			if err := expect('['); err != nil {
				return err
			}
			for dec.More() {
				in.left = maxWordJSON
				var s source
				if err := dec.Decode(&s); err != nil {
					return invalid(err)
				}
				if err := w.add(s); err != nil {
					return err
				}
			}
			if err := expect(']'); err != nil {
				return err
			}
		default:
			err = dec.Decode(new(json.RawMessage))
		}
		if err != nil {
			return invalid(err)
		}
	}
	return expect('}')
}

type indexWriter struct {
	out   *bufio.Writer
	sum   hash.Hash32
	foot  footer
	block []word
	// keys holds the text of every key; refs point into it. Sorting a few
	// million separate strings would take several times the memory.
	keys []byte
	refs []keyRef
}

type keyRef struct {
	at   uint32
	word uint32
	cost uint16 // order among the words with the same key
	size uint8
}

func newIndexWriter(out io.Writer) *indexWriter {
	w := &indexWriter{sum: crc32.NewIEEE()}
	w.out = bufio.NewWriterSize(io.MultiWriter(out, w.sum), 64<<10)
	w.out.WriteString(magic) // bufio keeps the first error for Flush
	return w
}

func (w *indexWriter) deflate(raw []byte) (int64, error) {
	if len(raw) > maxBlock {
		return 0, fmt.Errorf("%w: entries too large", errInvalid) // readers would refuse it
	}
	var buf bytes.Buffer
	fw, err := flate.NewWriter(&buf, flate.BestCompression)
	if err != nil {
		return 0, err
	}
	if _, err := fw.Write(raw); err != nil {
		return 0, err
	}
	if err := fw.Close(); err != nil {
		return 0, err
	}
	n, err := w.out.Write(buf.Bytes())
	return int64(n), err
}

func (w *indexWriter) key(kind, text string, cost int) error {
	if text == "" || len(kind)+len(text) > maxKeyBytes {
		return nil
	}
	if uint64(len(w.keys))+maxKeyBytes > math.MaxUint32 {
		return fmt.Errorf("%w: too many keys", errInvalid)
	}
	w.refs = append(w.refs, keyRef{at: uint32(len(w.keys)), size: uint8(len(kind) + len(text)), word: uint32(w.foot.Words), cost: uint16(cost)})
	w.keys = append(append(w.keys, kind...), text...)
	return nil
}

func (w *indexWriter) add(s source) error {
	e := convert(s)
	if len(e.Kana) == 0 || len(e.Senses) == 0 {
		return nil // nothing to read or no English meaning
	}
	if err := e.eachKey(w.key); err != nil {
		return err
	}
	w.foot.Words++
	w.block = append(w.block, e)
	if len(w.block) == blockWords {
		return w.flushWords()
	}
	return nil
}

func (w *indexWriter) flushWords() error {
	raw, err := json.Marshal(w.block)
	if err != nil {
		return err
	}
	w.block = w.block[:0]
	size, err := w.deflate(raw)
	w.foot.WordSizes = append(w.foot.WordSizes, size)
	return err
}

func (w *indexWriter) finish(ctx context.Context) error {
	if len(w.block) > 0 {
		if err := w.flushWords(); err != nil {
			return err
		}
	}
	text := func(r keyRef) []byte { return w.keys[r.at : r.at+uint32(r.size)] }
	slices.SortFunc(w.refs, func(a, b keyRef) int {
		return cmp.Or(bytes.Compare(text(a), text(b)), cmp.Compare(a.cost, b.cost), cmp.Compare(a.word, b.word))
	})
	var raw, previous []byte
	keys := 0
	flush := func() error {
		size, err := w.deflate(raw)
		w.foot.KeySizes = append(w.foot.KeySizes, size)
		raw, previous, keys = raw[:0], nil, 0
		return err
	}
	for i := 0; i < len(w.refs); {
		key := text(w.refs[i])
		var words []uint32
		for ; i < len(w.refs) && bytes.Equal(text(w.refs[i]), key); i++ {
			if n := w.refs[i].word; len(words) < maxWordsPerKey && !slices.Contains(words, n) {
				words = append(words, n)
			}
		}
		if keys == 0 {
			w.foot.FirstKeys = append(w.foot.FirstKeys, string(key))
		}
		shared := 0
		for shared < min(len(previous), len(key)) && previous[shared] == key[shared] {
			shared++
		}
		raw = binary.AppendUvarint(raw, uint64(shared))
		raw = binary.AppendUvarint(raw, uint64(len(key)-shared))
		raw = append(raw, key[shared:]...)
		raw = binary.AppendUvarint(raw, uint64(len(words)))
		for _, n := range words {
			raw = binary.AppendUvarint(raw, uint64(n))
		}
		previous = key
		if keys++; keys == blockKeys {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := flush(); err != nil {
				return err
			}
		}
	}
	if keys > 0 {
		if err := flush(); err != nil {
			return err
		}
	}
	foot, err := json.Marshal(w.foot)
	if err != nil {
		return err
	}
	size, err := w.deflate(foot)
	if err != nil {
		return err
	}
	if err := binary.Write(w.out, binary.BigEndian, uint32(size)); err != nil {
		return err
	}
	if err := w.out.Flush(); err != nil {
		return err
	}
	if err := binary.Write(w.out, binary.BigEndian, w.sum.Sum32()); err != nil {
		return err
	}
	return w.out.Flush()
}

func only(list []string) []string {
	if slices.Contains(list, "*") {
		return nil
	}
	return append([]string{}, list...) // empty means none, unlike nil
}

func convert(s source) word {
	var w word
	for _, f := range s.Kanji {
		w.Kanji = append(w.Kanji, convertForm(f, nil))
	}
	for _, f := range s.Kana {
		w.Kana = append(w.Kana, convertForm(f, only(f.AppliesToKanji)))
	}
	for _, s := range s.Sense {
		out := sense{Pos: s.PartOfSpeech, Usage: slices.Concat(s.Misc, s.Dialect), ForKanji: only(s.AppliesToKanji), ForKana: only(s.AppliesToKana)}
		for _, g := range s.Gloss {
			// Other languages have other copyright holders.
			if g.Lang == "eng" && len(out.Gloss) < storedGlosses {
				out.Gloss = append(out.Gloss, g.Text)
			}
		}
		for _, i := range s.Info {
			if len(i) <= storedInfoLen {
				out.Info = append(out.Info, i)
			}
		}
		if len(out.Gloss) > 0 && len(w.Senses) < storedSenses {
			w.Senses = append(w.Senses, out)
		}
	}
	return w
}

func convertForm(f sourceForm, appliesTo []string) form {
	out := form{Text: f.Text, Common: f.Common, For: appliesTo}
	for _, t := range f.Tags {
		switch t {
		case "sK", "sk":
			out.Hidden = true
		case "rK", "rk", "oK", "ok", "iK", "ik", "io":
			out.Odd = true
		}
	}
	return out
}

// eachKey lists what finds this word, with a cost that orders it among the
// other words found the same way: lowest first.
func (w word) eachKey(add func(kind, text string, cost int) error) error {
	common := slices.ContainsFunc(slices.Concat(w.Kanji, w.Kana), func(f form) bool { return f.Common })
	first := w.Senses[0].Usage
	old := 0
	for _, t := range []string{"arch", "obs", "rare", "dated", "hist"} {
		if slices.Contains(first, t) {
			old = 30
		}
	}
	formCost := func(i int, f form) int {
		cost := min(i, 9) + old
		if !f.Common {
			cost += 20
		}
		if f.Odd {
			cost += 20
		}
		if f.Hidden {
			cost += 60
		}
		return cost
	}
	for i, f := range w.Kanji {
		if err := add(keyJapanese, foldJapanese(f.Text), formCost(i, f)); err != nil {
			return err
		}
	}
	inKana := len(w.Kanji) == 0 || slices.Contains(first, "uk")
	for i, f := range w.Kana {
		cost := formCost(i, f)
		if !inKana {
			cost += 10
		}
		if err := add(keyJapanese, foldJapanese(f.Text), cost); err != nil {
			return err
		}
		// Shown romaji has to work as input. Most reads back as its kana; づ, を
		// and パーティー share a spelling with other kana and need their own key.
		if f.Hidden || f.Odd {
			continue
		}
		romaji := w.romaji(f)
		if !slices.Contains(romajiReadings(romaji), foldJapanese(f.Text)) {
			if err := add(keyRomaji, foldRomaji(romaji), cost); err != nil {
				return err
			}
		}
	}

	// JMdict has no finer frequency than common or not. Everyday words are
	// mostly shorter than their synonyms: 水 and 水分, 本 and 冊子.
	base := 2*min(utf8.RuneCountInString(w.Kana[0].Text), 10) + old
	if !common {
		base += 40
	}
	if len(w.Kanji) == 0 && strings.ContainsFunc(w.Kana[0].Text, func(r rune) bool { return r >= 'ァ' && r <= 'ヺ' }) {
		base += 15 // prefer おはよう to グッドモーニング
	}
	for i, s := range w.Senses {
		special := 0 // slang or honorific
		for _, t := range []string{"sl", "net-sl", "m-sl", "vulg", "derog", "col", "abbr", "chn", "fam", "arch", "joc", "hon", "hum", "form", "poet"} {
			if slices.Contains(s.Usage, t) {
				special = 20
			}
		}
		for j, g := range s.Gloss {
			narrow := 0
			switch at := strings.IndexByte(g, '('); {
			case at < 0 || strings.HasPrefix(g[at:], "(esp."):
			case at == 0:
				narrow = 8 // "(romantic) love"
			default:
				narrow = 4 // "thank you (for your hard work)"
			}
			for _, text := range glossKeys(g) {
				if err := add(keyEnglish, text, base+special+narrow+8*min(i, 5)+3*j); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// glossKeys lists the keys of a gloss: "cat (esp. the domestic cat)" is found
// by its full text and as "cat". Glosses that explain rather than translate
// have none.
func glossKeys(gloss string) []string {
	var out []string
	for _, s := range []string{withoutParentheses(gloss), gloss} {
		key := foldEnglish(s)
		if key != "" && strings.Count(key, " ") < maxGlossWords && !slices.Contains(out, key) {
			out = append(out, key)
		}
	}
	return out
}

func withoutParentheses(s string) string {
	depth := 0
	return strings.Map(func(r rune) rune {
		switch r {
		case '(':
			depth++
			return -1
		case ')':
			depth = max(depth-1, 0)
			return ' '
		}
		if depth > 0 {
			return -1
		}
		return r
	}, s)
}
