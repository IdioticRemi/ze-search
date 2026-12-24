package japanese

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/ikawaha/kagome/v2/tokenizer"
	"golang.org/x/text/unicode/norm"

	"github.com/IdioticRemi/ze-search/internal/api"
)

// token is a word as kagome cuts the text. The parts of speech are those of
// IPADIC, like 名詞 (noun) and 数 (number).
type token struct {
	text, base string
	reading    string // hiragana, or empty when it isn't known
	pos, sub   string
	given      bool // a given name
	unknown    bool // not in kagome's dictionary
	sure       bool // reading comes from correct
}

func (t token) noun() bool { return t.pos == "名詞" || t.pos == "接頭詞" }
func (t token) number() bool {
	return t.text != "" && strings.Trim(norm.NFKC.String(t.text), numerals) == ""
}

// inflects reports whether t belongs to the verb or adjective before it: ました
// in 食べました.
func (t token) inflects() bool {
	return t.pos == "助動詞" || t.pos == "動詞" && (t.sub == "接尾" || t.sub == "非自立") ||
		t.pos == "助詞" && t.sub == "接続助詞" && slices.Contains([]string{"て", "で", "ちゃ", "じゃ"}, t.text)
}

var kanjiDigits = strings.NewReplacer("〇", "0", "一", "1", "二", "2", "三", "3", "四", "4", "五", "5", "六", "6", "七", "7", "八", "8", "九", "9")

// digitByDigit matches numbers written like 二〇二六, whose digits aren't read
// one by one.
var digitByDigit = regexp.MustCompile(`[〇一二三四五六七八九]{2}`)

const numerals = "0123456789〇一二三四五六七八九十百千万億兆"

func tokenize(t *tokenizer.Tokenizer, text string) []token {
	var out []token
	for _, k := range t.Tokenize(text) {
		if k.Class == tokenizer.DUMMY || k.Surface == "" {
			continue
		}
		n := token{text: k.Surface, base: k.Surface}
		if pos := k.POS(); len(pos) > 1 {
			n.pos, n.sub = pos[0], pos[1]
			n.given = pos[len(pos)-1] == "名"
		}
		if k.Class == tokenizer.KNOWN {
			if b, ok := k.BaseForm(); ok && b != "*" {
				n.base = b
			}
			if r, ok := k.Reading(); ok && r != "*" {
				n.reading = hiragana(r)
			}
		} else {
			n.unknown = true
		}
		out = append(out, n)
	}
	return out
}

// analyze cuts text into words and finds how they are read. Kagome reads every
// word by itself, and 一人 as いちにん. So words that the dictionary has as a
// whole get their reading from there. ix may be nil.
//
// The texts of the result always add up to text.
func analyze(t *tokenizer.Tokenizer, ix *Index, text string) ([]api.ReadingsWord, error) {
	a := analysis{ix: ix, tokens: correct(tokenize(t, text)), known: map[string][][]string{}}
	for i := 0; i < len(a.tokens); {
		n, err := a.next(i)
		if err != nil {
			return nil, err
		}
		i += n
	}
	return a.out, nil
}

type analysis struct {
	ix     *Index
	tokens []token
	known  map[string][][]string // from the dictionary, for this text only
	out    []api.ReadingsWord
}

func (a *analysis) add(lookup string, ruby ...api.RubyText) {
	if last := len(a.out) - 1; lookup == "" && last >= 0 && a.out[last].Lookup == "" {
		r := a.out[last].Ruby
		if end := len(r) - 1; r[end].Reading == "" && ruby[0].Reading == "" {
			r[end].Text += ruby[0].Text
			ruby = ruby[1:]
		}
		a.out[last].Ruby = append(r, ruby...)
		return
	}
	a.out = append(a.out, api.ReadingsWord{Lookup: lookup, Ruby: ruby})
}

// next adds the word that starts at token i and returns how many tokens it has.
func (a *analysis) next(i int) (int, error) {
	t := a.tokens[i]
	if t.number() {
		return a.number(i)
	}
	if t.noun() {
		n, reading, err := a.compound(i)
		if n > 1 || err != nil {
			word := a.text(i, i+n)
			a.add(word, a.ix.ruby(word, reading)...)
			return n, err
		}
	}
	reading, err := a.reading(i)
	if err != nil {
		return 0, err
	}
	word := a.ix.ruby(t.text, reading)
	n := 1
	if t.pos == "動詞" || t.pos == "形容詞" {
		for ; i+n < len(a.tokens) && a.tokens[i+n].inflects(); n++ {
			word = append(word, a.ix.ruby(a.tokens[i+n].text, a.tokens[i+n].reading)...)
		}
	}
	lookup := ""
	if HasJapanese(t.text) && !slices.Contains([]string{"助詞", "助動詞", "記号", "フィラー", ""}, t.pos) {
		lookup = t.base
	}
	a.add(lookup, joinPlain(word)...)
	return n, nil
}

func joinPlain(ruby []api.RubyText) []api.RubyText {
	out := ruby[:1]
	for _, r := range ruby[1:] {
		if last := &out[len(out)-1]; last.Reading == "" && r.Reading == "" {
			last.Text += r.Text
		} else {
			out = append(out, r)
		}
	}
	return out
}

func (a *analysis) text(from, to int) string {
	var s strings.Builder
	for _, t := range a.tokens[from:to] {
		s.WriteString(t.text)
	}
	return s.String()
}

// reading returns how a single token is read.
func (a *analysis) reading(i int) (string, error) {
	t := a.tokens[i]
	switch {
	case !hasKanji(t.text):
		return "", nil
	case t.sure:
		return t.reading, nil
	// Kagome cuts text around characters that it doesn't know at random.
	case t.noun() && !t.unknown && (a.strange(i-1) || a.strange(i+1)):
		return "", nil
	// Names that it doesn't know become several: 翔平 is 翔 and 平.
	case a.brokenName(i) || a.brokenName(i-1):
		return "", nil
	case t.unknown && utf8.RuneCountInString(t.text) == 1:
		return "", nil
	case !t.unknown && (!t.noun() || t.sub == "接尾" || t.sub == "非自立"):
		return t.reading, nil
	}
	known, err := a.dictionary(t.text)
	if err != nil || len(known) == 0 {
		return t.reading, err
	}
	if t.unknown {
		if len(known) > 1 {
			return "", nil
		}
		return known[0][0], nil
	}
	if best := bestReading(known, t.reading); best != "" {
		return best, nil
	}
	// Names have readings that no dictionary lists. For other words kagome has
	// a few that nobody uses: いりくち for 入り口.
	if t.sub == "固有名詞" {
		return t.reading, nil
	}
	return known[0][0], nil
}

func (a *analysis) strange(i int) bool {
	return i >= 0 && i < len(a.tokens) && a.tokens[i].unknown && hasKanji(a.tokens[i].text)
}

// brokenName reports whether token i is a given name of one kanji with another
// kanji or given name after it, like 進 and 次郎. In 林修 it is the last one.
func (a *analysis) brokenName(i int) bool {
	if i < 0 || i+1 >= len(a.tokens) || !a.tokens[i].given {
		return false
	}
	next := a.tokens[i+1]
	return utf8.RuneCountInString(a.tokens[i].text) == 1 && (next.given || utf8.RuneCountInString(next.text) == 1) &&
		hasKanji(next.text) && next.noun() && next.sub != "接尾" && !next.number()
}

// bestReading finds the word that reading belongs to, and returns the reading
// that is usual for it: にほん for にっぽん.
func bestReading(known [][]string, reading string) string {
	for _, word := range known {
		if slices.Contains(word, reading) {
			return word[0]
		}
	}
	return ""
}

// correct fixes words that kagome reads wrong and that the words next to them
// tell apart. It is for a few very common ones only.
func correct(tokens []token) []token {
	near := func(i int) token {
		if i < 0 || i >= len(tokens) {
			return token{}
		}
		return tokens[i]
	}
	for i := range tokens {
		t := &tokens[i]
		before, next := near(i-1), near(i+1)
		reading := ""
		switch {
		case t.base == "辛い" && food(tokens, i):
			reading = strings.Replace(t.reading, "つら", "から", 1)
		case t.text == "何" && slices.Contains([]string{"です", "でし", "だ", "だっ", "で", "でも", "と", "という", "の", "な", "なの", "って"}, next.text):
			reading = "なん"
		case t.text == "他" && slices.Contains([]string{"の", "に", "にも"}, next.text):
			reading = "ほか"
		case t.text == "十分" && slices.Contains([]string{"前", "後"}, next.text):
			reading = "じゅっぷん" // ten minutes, and otherwise enough
		case t.text == "大勢" && next.text == "に":
			t.reading, t.sure = "", true // a crowd or the trend
		case t.text == "大勢" && next.text != "は": // 大勢は決した is たいせい
			reading = "おおぜい"
		case t.text == "後" && slices.Contains([]string{"の", "た", "だ", "この", "その"}, before.text):
			reading = "あと"
		case t.base == "降りる" && t.text == "降り" && weather(tokens, i):
			t.base, reading = "降る", "ふり"
		}
		if reading != "" {
			t.reading, t.sure = reading, true
		}
	}
	return tokens
}

const sentenceEnd = "。！？.!?\n"

// weather reports whether rain or snow is what falls at token i. 降ります could
// be おります (to get off) as well.
func weather(tokens []token, i int) bool {
	for j := i - 1; j >= max(0, i-4) && tokens[j].text != "を" && !strings.ContainsAny(tokens[j].text, sentenceEnd); j-- {
		if (strings.HasSuffix(tokens[j].text, "雨") || strings.HasSuffix(tokens[j].text, "雪")) && slices.Contains([]string{"が", "は", "も"}, tokens[j+1].text) {
			return true
		}
	}
	return false
}

// food reports whether the sentence around token i is about eating: 辛い is
// からい (spicy) there, and つらい (hard to bear) elsewhere. They are written the
// same and kagome only knows how common each is.
func food(tokens []token, i int) bool {
	is := func(j int) bool {
		// 料理の仕事は辛い is about the work.
		return slices.Contains([]string{"食べる", "食う", "食べ物", "料理", "味", "カレー", "ラーメン", "スープ", "ソース", "キムチ", "唐辛子", "わさび", "胡椒", "味噌", "鍋", "麺", "甘い"}, tokens[j].base) &&
			(j > i || j+2 == i || tokens[j+1].text != "の")
	}
	for _, step := range []int{-1, 1} {
		for j := i + step; j >= 0 && j < len(tokens) && j >= i-4 && j <= i+3 && !strings.ContainsAny(tokens[j].text, sentenceEnd); j += step {
			if is(j) {
				return true
			}
			// 辛い時は料理をする: something else is said from here.
			if step > 0 && slices.Contains([]string{"は", "が", "も", "、"}, tokens[j].text) {
				break
			}
		}
	}
	return false
}

const (
	maxCompound      = 6
	maxCompoundRunes = 12
)

// compound finds the longest dictionary word made of the nouns from token i.
func (a *analysis) compound(i int) (n int, reading string, err error) {
	end, runes := i, 0
	for end < len(a.tokens) && end < i+maxCompound && a.tokens[end].noun() {
		// 十月十日 is a date, and とつきとおか only when expecting a baby.
		if end > i && a.tokens[end].number() && strings.HasSuffix(a.tokens[end-1].text, "月") {
			break
		}
		if runes += utf8.RuneCountInString(a.tokens[end].text); runes > maxCompoundRunes {
			break
		}
		end++
	}
	for ; end > i+1; end-- {
		word := a.text(i, end)
		if !hasKanji(word) {
			continue
		}
		known, err := a.dictionary(word)
		if err != nil {
			return 0, "", err
		}
		if len(known) == 0 {
			continue
		}
		// 大人気 is だいにんき or おとなげ: kagome tells which.
		joined := ""
		for _, t := range a.tokens[i:end] {
			joined += t.reading
		}
		if best := bestReading(known, joined); best != "" {
			return end - i, best, nil
		}
		return end - i, known[0][0], nil
	}
	return 1, "", nil
}

// number adds a number and what it counts, which can change how both are read:
// 三 and 日 are みっか.
func (a *analysis) number(i int) (int, error) {
	end := i
	for end < len(a.tokens) && a.tokens[end].number() {
		end++
	}
	digits := a.text(i, end)
	digitwise := end-i > 1 && digitByDigit.MatchString(digits)
	if digitwise {
		digits = kanjiDigits.Replace(digits)
	}
	last := lastNumeral(digits)
	counter := token{}
	if end < len(a.tokens) {
		counter = a.tokens[end]
	}
	minutes := counter.text == "分" || counter.text == "分間"

	// Longest first: 一人前, then 一人.
	stop := end
	for stop < len(a.tokens) && stop < end+3 && a.tokens[stop].noun() && !a.tokens[stop].number() {
		stop++
	}
	for ; stop > end && !minutes; stop-- {
		counted := a.text(end, stop)
		if !hasKanji(counted) {
			continue
		}
		// 日間 adds to the reading of the days: 三日間 is みっかかん.
		days := counted == "日間"
		if days {
			counted = "日"
		}
		word, known, err := a.numbered(digits, counted)
		if err != nil {
			return 0, err
		}
		if len(known) == 0 {
			continue
		}
		reading := known[0][0]
		if regular, sure := a.regular(digits, end, stop, days); sure {
			reading = regular
		} else if best := bestReading(known, regular); best != "" {
			reading = best
		}
		if counted == "日" && kanjiNumber(digits) == "一" {
			// The first of the month, or else a day long.
			reading = "いちにち"
			if !days && i > 0 && strings.HasSuffix(a.tokens[i-1].text, "月") {
				reading = "ついたち"
			}
		}
		if days {
			reading += "かん"
		}
		a.add(word, a.ix.ruby(a.text(i, stop), reading)...)
		return stop - i, nil
	}

	// Not a word of its own, like 二十四人. Digits have no reading to show.
	number, count, sure := "", counter.reading, true
	if counter.sub == "接尾" {
		number, count, sure = countSound(last, counter.text, counter.reading)
		if next := end + 1; counter.text == "分" && next+1 < len(a.tokens) && a.tokens[next].text == "の" && a.tokens[next+1].number() {
			number, count, sure = "", "ぶん", true // 三分の一 is a third
		}
	}
	for j := i; j < end; j++ {
		t := a.tokens[j]
		reading := t.reading
		if j > i {
			reading = afterNumber(a.tokens[j-1].text, t.text, reading)
		}
		switch {
		case j+1 < end:
			reading = beforeNumber(t.text, a.tokens[j+1].text, reading)
		case !sure:
			reading = ""
		case number != "":
			reading = joinSounds(reading, number)
		}
		if digitwise {
			reading = ""
		}
		a.add("", a.ix.ruby(t.text, reading)...)
	}
	if counter.sub != "接尾" {
		return end - i, nil
	}
	if !sure {
		count = ""
	}
	a.add(counter.base, a.ix.ruby(counter.text, count)...)
	return end - i + 1, nil
}

// regular reads a number and what it counts by the rules. That is how words
// like 八頭 (eight animals, or a radical) are told apart. It is sure when the
// rules have no exceptions: 一人 is ひとり and not いちにん.
func (a *analysis) regular(digits string, end, stop int, days bool) (reading string, sure bool) {
	number := []rune(kanjiNumber(digits))
	if len(number) == 0 {
		return "", false
	}
	last, counter := string(number[len(number)-1]), a.tokens[end]
	count, before := "", ""
	switch {
	case days:
		count = "にち"
	case counter.text == "月":
		before, count, sure = map[string]string{"四": "し", "七": "しち", "九": "く"}[last], "がつ", true
	default:
		var known bool
		before, count, known = countSound(last, counter.text, counter.reading)
		rules := slices.Concat(countersK, countersS, countersB, countersP, []string{"位", "年", "点"})
		sure = known && stop == end+1 && slices.Contains(rules, counter.text) &&
			!(string(number) == "二十" && (counter.text == "歳" || counter.text == "才")) // はたち
	}
	for i, r := range number {
		read, ok := numeralReadings[r]
		if !ok {
			return "", false // 一〇月
		}
		if i > 0 {
			read = afterNumber(string(number[i-1]), string(r), read)
		}
		switch {
		case i+1 < len(number):
			read = beforeNumber(string(r), string(number[i+1]), read)
		case before != "":
			read = joinSounds(read, before)
		}
		reading += read
	}
	reading += count
	for _, t := range a.tokens[end+1 : stop] {
		reading += t.reading
	}
	return reading, sure
}

var numeralReadings = map[rune]string{
	'一': "いち", '二': "に", '三': "さん", '四': "よん", '五': "ご", '六': "ろく", '七': "なな", '八': "はち", '九': "きゅう",
	'十': "じゅう", '百': "ひゃく", '千': "せん", '万': "まん",
}

// numbered looks up a number with what it counts, also when the number is in
// digits: 3日 is 三日.
func (a *analysis) numbered(digits, counted string) (word string, known [][]string, err error) {
	for _, d := range []string{kanjiNumber(digits), digits} {
		if d == "" {
			continue
		}
		if known, err = a.dictionary(d + counted); err != nil || len(known) > 0 {
			return d + counted, known, err
		}
	}
	return "", nil, nil
}

// kanjiNumber writes digits up to 99 in kanji. It returns "" for higher ones
// and leaves kanji alone.
func kanjiNumber(digits string) string {
	n, err := strconv.Atoi(norm.NFKC.String(digits))
	if err != nil {
		return digits
	}
	if n < 1 || n > 99 {
		return ""
	}
	ones := []rune(" 一二三四五六七八九")
	out := ""
	if n >= 20 {
		out = string(ones[n/10])
	}
	if n >= 10 {
		out += "十"
	}
	if n%10 > 0 {
		out += string(ones[n%10])
	}
	return out
}

// lastNumeral is the last part of a number that is spoken: 百 for 300.
func lastNumeral(digits string) string {
	digits = norm.NFKC.String(digits)
	r, _ := utf8.DecodeLastRuneInString(digits)
	if r > '9' {
		return string(r)
	}
	zeros := len(digits) - len(strings.TrimRight(digits, "0"))
	if zeros == 0 {
		return string([]rune("一二三四五六七八九")[r-'1'])
	}
	if zeros == len(digits) {
		return "〇"
	}
	return []string{"十", "百", "千"}[min(zeros, 3)-1]
}

// Counters that follow the rules for sounds that change after a number, by the
// sound they start with. 一 and 冊 are いっさつ, 一 and 本 いっぽん.
var (
	countersK = []string{"回", "回目", "個", "ヶ月", "ヵ月", "カ月", "か月", "ヶ所", "ヵ所", "カ所", "か所", "ヶ国", "カ国", "か国"}
	countersS = []string{"冊", "歳", "才", "週", "週間", "世紀", "種類", "章", "節", "隻", "点", "着", "通", "頭", "体", "丁目"}
	countersB = []string{"本", "匹", "杯"}            // さんぼん
	countersP = []string{"分", "分間", "泊", "歩", "発"} // さんぷん
)

// countSound returns how the last numeral and a counter are read together. An
// empty number is read as usual. It isn't sure about counters it doesn't know
// after numbers that often change them: better no reading than a wrong one.
func countSound(last, counter, reading string) (number, count string, sure bool) {
	h := slices.Contains(countersB, counter) || slices.Contains(countersP, counter)
	k, s := slices.Contains(countersK, counter), slices.Contains(countersS, counter)
	short := map[string]string{"一": "いっ", "六": "ろっ", "八": "はっ", "十": "じゅっ", "百": "ひゃっ"}[last]
	r, size := utf8.DecodeRuneInString(reading)
	if h && size > 0 {
		reading = "ふ" + strings.TrimPrefix(strings.TrimPrefix(reading, "ふ"), "ぷ")
		if counter != "分" && counter != "分間" {
			reading = map[string]string{"本": "ほん", "匹": "ひき", "杯": "はい", "泊": "はく", "歩": "ほ", "発": "はつ"}[counter]
		}
		r, size = utf8.DecodeRuneInString(reading)
	}
	switch {
	case size == 0:
		return "", "", true
	case strings.Contains("四年 四年生 四年間 四時 四時間 四時半 四人", last+counter):
		return "よ", reading, true
	case last+counter == "九時" || last+counter == "九時半":
		return "く", reading, true
	case last+counter == "七時" || last+counter == "七時半":
		return "しち", reading, true
	case h && short != "":
		return short, string(r+2) + reading[size:], true // ひ, び, ぴ
	case h && strings.Contains("三千万", last):
		if slices.Contains(countersB, counter) {
			return "", string(r+1) + reading[size:], true
		}
		return "", string(r+2) + reading[size:], true
	case h && last == "四" && strings.HasPrefix(counter, "分"):
		return "", string(r+2) + reading[size:], true
	case k && short != "", s && short != "" && last != "六" && last != "百":
		return short, reading, true
	case h || k || s:
		return "", reading, true
	}
	return "", reading, !strings.Contains("一三六八十百千", last) || !strings.ContainsRune("かきくけこさしすせそたちつてとはひふへほ", r)
}

// joinSounds keeps the start of a 百 that changed after the number before it, and
// takes its end from the counter after it: 三百本 is さんびゃっぽん.
func joinSounds(afterNumber, beforeCounter string) string {
	if r, size := utf8.DecodeRuneInString(afterNumber); r == 'び' || r == 'ぴ' {
		return afterNumber[:size] + strings.TrimPrefix(beforeCounter, "ひ")
	}
	return beforeCounter
}

// afterNumber and beforeNumber join the parts of a number: 三百 is さんびゃく and
// 八百 はっぴゃく.
func afterNumber(before, unit, reading string) string {
	switch before + unit {
	case "三百":
		return "びゃく"
	case "六百", "八百":
		return "ぴゃく"
	case "三千":
		return "ぜん"
	}
	return reading
}

func beforeNumber(number, unit, reading string) string {
	switch number + unit {
	case "一千", "一兆":
		return "いっ"
	case "六百":
		return "ろっ"
	case "八百", "八千", "八兆":
		return "はっ"
	case "十兆":
		return "じゅっ"
	}
	return reading
}

// dictionary returns the words that are written like this, best first, each
// with its readings, best first.
func (a *analysis) dictionary(word string) ([][]string, error) {
	if a.ix == nil {
		return nil, nil
	}
	if known, ok := a.known[word]; ok {
		return known, nil
	}
	entries, err := a.ix.lookup(keyJapanese + foldJapanese(word))
	if err != nil {
		return nil, err
	}
	var out [][]string
	for _, e := range entries {
		if foldJapanese(e.Kanji) != foldJapanese(word) {
			continue
		}
		var readings []string
		for _, r := range append([]string{e.Kana}, e.OtherReadings...) {
			readings = append(readings, hiragana(r))
		}
		out = append(out, readings)
	}
	a.known[word] = out
	return out, nil
}
