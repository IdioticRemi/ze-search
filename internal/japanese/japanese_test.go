package japanese

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/japanese/japanesetest"
)

func sample(t testing.TB) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/jmdict-eng-sample.json")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func sampleIndex(t testing.TB) *Index {
	t.Helper()
	path := filepath.Join(t.TempDir(), "index")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	err = build(context.Background(), bytes.NewReader(japanesetest.Archive("x.json", sample(t))), f, "1", 1)
	if err := errors.Join(err, f.Close()); err != nil {
		t.Fatal(err)
	}
	ix, err := openIndex(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ix.Close() })
	return ix
}

func summary(entries []api.JapaneseEntry) string {
	var out []string
	for _, e := range entries {
		out = append(out, strings.Trim(e.Kanji+" "+e.Kana+" "+e.Romaji, " "))
	}
	return strings.Join(out, ", ")
}

func TestAnswer(t *testing.T) {
	ix := sampleIndex(t)
	for _, tc := range []struct{ query, want string }{
		// Kanji, with readings that aren't the sum of the characters.
		{"猫", "猫 ねこ neko, 猫 ねこま nekoma"},
		{"一人", "一人 ひとり hitori"},
		{"二人", "二人 ふたり futari"},
		{"七日", "七日 なのか nanoka"},
		{"食べる", "食べる たべる taberu"},
		// Several words, each with its own reading.
		{"辛い", "辛い からい karai, 辛い つらい tsurai, 辛い づらい zurai"},
		// Kana, whichever kind and width.
		{"ありがとう", "有難う ありがとう arigatou"},
		{"ネコ", "猫 ねこ neko"},
		{"ﾗｰﾒﾝ", "拉麺 ラーメン raamen"},
		{"はし", "橋 はし hashi, 箸 はし hashi, 端 はし hashi"},
		{"こんにちわ", "今日は こんにちは konnichiwa"}, // a common misspelling
		{"では", "では dewa"},
		{"「駅」", "駅 えき eki"},
		// Romaji.
		{"arigatou", "有難う ありがとう arigatou"},
		{"Ohayō", "お早う おはよう ohayou"},
		{"konnichiwa", "今日は こんにちは konnichiwa"},
		{"shimbun", "新聞 しんぶん shinbun"},
		{"kōhī in japanese", "珈琲 コーヒー koohii"},
		{"neko in english", "猫 ねこ neko"},
		{"tsuzuku", "続く つづく tsuzuku"},
		{"kiotsukete", "気を付けて きをつけて kiotsukete"},
		{"paatii", "パーティー paatii"},
		{"soredewa", "それでは soredewa"},
		{"dewa in english", "では dewa"},
		{"ohayou gozaimasu in english", "お早うございます おはようございます ohayougozaimasu"},
		{"dewamata", "ではまた dewamata"},
		// English and set phrases.
		{"cat in japanese", "猫 ねこ neko, 猫 ねこま nekoma"},
		{"to eat in Japanese?", "食べる たべる taberu"},
		{"water in japanese", "水 みず mizu, 水分 すいぶん suibun, 水 すい sui"},
		{"station in japanese", "駅 えき eki, 停留所 ていりゅうじょ teiryuujo"},
		{"how do you say good morning in japanese", "お早う おはよう ohayou, お早うございます おはようございます ohayougozaimasu"},
		{"nice to meet you in japanese", "初めまして はじめまして hajimemashite"},
		{"translate see you tomorrow to japanese", "また明日 またあした mataashita"},
		{"japanese word for “thank you”", "有難う ありがとう arigatou, 頂きます いただきます itadakimasu, 乙 おつ otsu"},
		{"what's up in japanese", "最近どう さいきんどう saikindou"},
		{"what's cat in japanese", "猫 ねこ neko, 猫 ねこま nekoma"},
		{"say goodbye in japanese", "さよなら sayonara, ではまた dewamata, 乙 おつ otsu"},
		{"ちょっと", "一寸 ちょっと chotto"},
		{"ぐらい", "ぐらい gurai"},
		{"ではなしに", "ではなしに dewanashini"},
		{"karaoke in japanese", "カラオケ karaoke"},
		{"leaf fall in japanese", "落葉 らくよう rakuyou"},
		{"型にはまる", "型にはまる かたにはまる katanihamaru"},
		{"meanwhile in japanese", "この間 このかん konokan"},
		{"カラオケ", "カラオケ karaoke"}, // not a reading of 空オケ,
		{"猫 in english", "猫 ねこ neko, 猫 ねこま nekoma"},
		// Not in the dictionary, or not a request.
		{"未知語", ""},
		{"best books in japanese", ""},
		{"potato", ""},
		{"potato in english", ""},
		{"taken", ""},
		{"cat", ""},
		{"猫 カフェ", ""},
		{"", ""},
	} {
		got, err := ix.answer(Recognize(tc.query))
		if err != nil {
			t.Fatalf("%q: %v", tc.query, err)
		}
		if s := summary(got); s != tc.want {
			t.Errorf("%q = %q, want %q", tc.query, s, tc.want)
		}
	}
}

func TestEntryDetails(t *testing.T) {
	ix := sampleIndex(t)
	first := func(q string) api.JapaneseEntry {
		t.Helper()
		got, err := ix.lookupText(q)
		if err != nil || len(got) == 0 {
			t.Fatalf("%q = %v, %v", q, got, err)
		}
		return got[0]
	}
	morning := first("おはようございます")
	if s := morning.Senses[0]; !morning.UsuallyKana || !slices.Equal(s.PartsOfSpeech, []string{"interjection"}) || s.Notes[0] != "polite" || s.Meanings[0] != "good morning" {
		t.Errorf("good morning = %+v", morning)
	}
	if today := first("今日"); today.Kana != "きょう" || !slices.Contains(today.OtherReadings, "こんにち") || today.UsuallyKana {
		t.Errorf("today = %+v", today)
	}
	if eat := first("食べる").Senses; !slices.Contains(eat[0].PartsOfSpeech, "ru-verb") || !slices.Contains(eat[0].PartsOfSpeech, "transitive") {
		t.Errorf("eat = %+v", eat)
	}
	// The meaning that was asked for leads, whatever its place in the entry.
	if station := first("stop"); station.Kanji != "停留所" || !strings.Contains(station.Senses[0].Meanings[0], "stop") {
		t.Errorf("stop = %+v", station)
	}
	// What is shown can be typed back in.
	for n := range ix.foot.Words {
		w, err := ix.word(n)
		if err != nil {
			t.Fatal(err)
		}
		shown := w.entry(nil, keyJapanese+foldJapanese(w.Kana[0].Text))
		found, err := ix.lookupRomaji(shown.Romaji, anyWord)
		if err != nil || !slices.ContainsFunc(found, func(e api.JapaneseEntry) bool { return e.Kana == shown.Kana }) {
			t.Errorf("%s doesn't find %s: %s, %v", shown.Romaji, shown.Kana, summary(found), err)
		}
	}
	for _, q := range []string{"生", "橋", "水", "駅"} {
		if n := len(first(q).Senses); n == 0 || n > maxSenses {
			t.Errorf("%s has %d meanings", q, n)
		}
	}
}

func TestRecognize(t *testing.T) {
	for _, tc := range []struct {
		query string
		want  Request
	}{
		{"猫", Request{Kind: Word, Text: "猫"}},
		{" 猫？ ", Request{Kind: Word, Text: "猫"}},
		{"Tシャツ", Request{Kind: Word, Text: "Tシャツ"}},
		{"人々", Request{Kind: Word, Text: "人々"}},
		{"arigatou", Request{Kind: RomajiWord, Text: "arigatou"}},
		{"good morning in japanese", Request{Kind: ToJapanese, Text: "good morning"}},
		{"Good Morning In Japanese?", Request{Kind: ToJapanese, Text: "Good Morning"}},
		{"what is cat in japanese", Request{Kind: ToJapanese, Text: "cat", Whole: "what is cat"}},
		{"how to say thank you in japanese", Request{Kind: ToJapanese, Text: "thank you"}},
		{"translate \"good night\" into japanese", Request{Kind: ToJapanese, Text: "good night"}},
		{"japanese for cat", Request{Kind: ToJapanese, Text: "cat"}},
		// Shaped like a request; only the dictionary can tell.
		{"best books in japanese", Request{Kind: ToJapanese, Text: "best books"}},
		{"translate 猫 to english", Request{Kind: ToEnglish, Text: "猫"}},

		{"in japanese", Request{}},
		{"japanese food", Request{}},
		{"books in english", Request{}},
		{"cats into japanese", Request{}},
		{"neko", Request{}}, // too short to tell from English
		{"東京 天気", Request{}},
		{"site:例え.jp", Request{}},
		{"!w 猫", Request{}},
		{"猫\xff", Request{}},
		{strings.Repeat("猫", MaxQuery+1), Request{}},
	} {
		if got := Recognize(tc.query); got != tc.want {
			t.Errorf("Recognize(%q) = %+v, want %+v", tc.query, got, tc.want)
		}
	}
}

func TestRomaji(t *testing.T) {
	for kana, want := range map[string]string{
		"しんぶん":    "shinbun",
		"きって":     "kitte",
		"マッチ":     "matchi",
		"きんえん":    "kin'en",
		"ほんや":     "hon'ya",
		"こんな":     "konna",
		"コーヒー":    "koohii",
		"パーティー":   "paatii",
		"ちゃわん":    "chawan",
		"りょこう":    "ryokou",
		"つづく":     "tsuzuku",
		"ヴァイオリン":  "vaiorin",
		"ジョン・スミス": "jon sumisu",
		"あっ":      "a",
	} {
		if got := Romaji(kana); got != want {
			t.Errorf("Romaji(%s) = %q, want %q", kana, got, want)
		}
	}
	// What is shown can be typed back in.
	for _, kana := range []string{"しんぶん", "きって", "まっち", "きんえん", "ほんや", "こんな", "ちゃわん", "りょこう", "じゅぎょう", "ふぁいる"} {
		if got := romajiReadings(Romaji(kana)); !slices.Contains(got, kana) {
			t.Errorf("%s: %q reads as %q", kana, Romaji(kana), got)
		}
	}
	for _, s := range []string{"", "cat", "hello", "exit", "'"} {
		if got := romajiReadings(s); len(got) > 0 {
			t.Errorf("%q reads as %q", s, got)
		}
	}
}

func TestBuildRejectsBadArchives(t *testing.T) {
	good := string(sample(t))
	huge := strings.Replace(good, `"text":"`, `"text":"`+strings.Repeat("x", 3*maxWordJSON), 1)
	// Each entry is within its limit, all together aren't.
	large := `{"kana":[{"text":"ねこ","appliesToKanji":["*"]}],"sense":[{"appliesToKanji":["*"],"appliesToKana":["*"],"gloss":[{"lang":"eng","text":"` + strings.Repeat("x", maxBlock/blockWords) + `"}]}]}`
	for name, archive := range map[string][]byte{
		"empty":              nil,
		"not an archive":     []byte("<html>rate limited</html>"),
		"no gzip trailer":    japanesetest.Archive("x.json", []byte(good))[:len(japanesetest.Archive("x.json", []byte(good)))-8],
		"truncated":          japanesetest.Archive("x.json", []byte(good))[:4000],
		"no JSON":            japanesetest.Archive("x.txt", []byte(good)),
		"cut off JSON":       japanesetest.Archive("x.json", []byte(good[:len(good)/2])),
		"unclosed JSON":      japanesetest.Archive("x.json", []byte(strings.TrimRight(good, "}\n"))),
		"another document":   japanesetest.Archive("x.json", []byte(`[1, 2]`)),
		"no words":           japanesetest.Archive("x.json", []byte(`{"words":[]}`)),
		"a block too large":  japanesetest.Archive("x.json", []byte(`{"words":[`+strings.Repeat(large+",", blockWords-1)+large+`]}`)),
		"an entry too large": japanesetest.Archive("x.json", []byte(huge)),
	} {
		var out bytes.Buffer
		if err := build(context.Background(), bytes.NewReader(archive), &out, "1", 1); !errors.Is(err, errInvalid) {
			t.Errorf("%s: err = %v, want errInvalid", name, err)
		}
	}
	if err := build(context.Background(), bytes.NewReader(japanesetest.Archive("x.json", []byte(good))), &bytes.Buffer{}, "1", 1000); !errors.Is(err, errInvalid) {
		t.Errorf("too few words: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := build(ctx, bytes.NewReader(japanesetest.Archive("x.json", []byte(good))), &bytes.Buffer{}, "1", 1); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}

// Meanings in other languages belong to other compilers.
func TestBuildKeepsEnglishOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "index")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	dictionary := `{"dictDate":"2026-01-01","words":[
		{"kanji":[],"kana":[{"text":"ねこ","common":true,"tags":[],"appliesToKanji":["*"]}],"sense":[{"partOfSpeech":["n"],"appliesToKanji":["*"],"appliesToKana":["*"],"misc":[],"dialect":[],"info":[],"gloss":[{"lang":"fre","text":"chat"},{"lang":"eng","text":"cat"}]}]},
		{"kanji":[],"kana":[{"text":"いぬ","common":true,"tags":[],"appliesToKanji":["*"]}],"sense":[{"partOfSpeech":["n"],"appliesToKanji":["*"],"appliesToKana":["*"],"misc":[],"dialect":[],"info":[],"gloss":[{"lang":"fre","text":"chien"}]}]}
	]}`
	err = build(context.Background(), bytes.NewReader(japanesetest.Archive("x.json", []byte(dictionary))), f, "1", 1)
	if err := errors.Join(err, f.Close()); err != nil {
		t.Fatal(err)
	}
	ix, err := openIndex(path)
	if err != nil {
		t.Fatal(err)
	}
	defer ix.Close()
	cat, _ := ix.lookupText("ねこ")
	if ix.foot.Words != 1 || len(cat) != 1 || !slices.Equal(cat[0].Senses[0].Meanings, []string{"cat"}) {
		t.Errorf("%d words, cat = %+v", ix.foot.Words, cat)
	}
}
