package japanese

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
	"weak"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/japanese/japanesetest"
)

func readFile(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// marked writes an answer like testdata/readings.txt does.
func marked(words []api.ReadingsWord) string {
	var s strings.Builder
	for _, w := range words {
		s.WriteString(markedRuby(w.Ruby))
	}
	return s.String()
}

func markedRuby(ruby []api.RubyText) string {
	var s strings.Builder
	for _, r := range ruby {
		if r.Reading == "" {
			s.WriteString(r.Text)
		} else {
			s.WriteString("{" + r.Text + "|" + r.Reading + "}")
		}
	}
	return s.String()
}

func (e *env) reads(text string) api.ReadingsAnswer {
	e.t.Helper()
	got, err := e.Readings(context.Background(), text)
	if err != nil {
		e.t.Fatalf("Readings(%q): %v", text, err)
	}
	return got
}

func TestReadings(t *testing.T) {
	e := newEnv(t)
	e.enable(true)
	for _, want := range japanesetest.Marked(readFile(t, "readings.txt")) {
		got := e.reads(japanesetest.Plain(want))
		if !got.Available || marked(got.Words) != want {
			t.Errorf("got  %s\nwant %s", marked(got.Words), want)
		}
	}
}

// Whatever the text, nothing of it is lost and kana gets no reading.
func FuzzReadings(f *testing.F) {
	for _, s := range []string{"", " \n　", "食べ", "三三三百百分間日", "1日1日日間", "\u3099か\u3099", "👨‍👩‍👧一人", "ヶヶ々々〆", "何何です他の", "辛い"} {
		f.Add(s)
	}
	tk, err := parseReadings(mustRead("testdata/ipadic-sample.dict"))
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, text string) {
		if !utf8.ValidString(text) || len(text) > 3000 {
			return
		}
		words, err := analyze(tk, nil, text)
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		for _, w := range words {
			for _, r := range w.Ruby {
				got += r.Text
				if r.Text == "" || r.Reading != "" && !hasKanji(r.Text) {
					t.Errorf("%q: %+v", text, r)
				}
			}
		}
		if got != text {
			t.Errorf("%q became %q", text, got)
		}
	})
}

func mustRead(path string) []byte {
	b, err := os.ReadFile(path)
	if err != nil {
		panic(err)
	}
	return b
}

func TestRubyGoesOverTheKanjiOnly(t *testing.T) {
	ix := sampleIndex(t)
	for _, tc := range []struct{ word, reading, want string }{
		{"食べる", "タベル", "{食|た}べる"},
		{"お母さん", "おかあさん", "お{母|かあ}さん"},
		{"入り口", "いりぐち", "{入|い}り{口|ぐち}"},
		{"消しゴム", "けしごむ", "{消|け}しゴム"},
		{"生ビール", "なまビール", "{生|なま}ビール"},
		{"時々", "ときどき", "{時々|ときどき}"},
		{"三ヶ月", "さんかげつ", "{三ヶ月|さんかげつ}"},
		{"1人", "ひとり", "{1人|ひとり}"},
		// More than one way to divide these.
		{"飼い犬", "かいいぬ", "{飼|か}い{犬|いぬ}"},
		{"好き嫌い", "すききらい", "{好|す}き{嫌|きら}い"},
		{"命の恩人", "いのちのおんじん", "{命|いのち}の{恩人|おんじん}"},
		{"追い越し車線", "おいこししゃせん", "{追|お}い{越|こ}し{車線|しゃせん}"},
		{"お願い致します", "おねがいいたします", "お{願|ねが}い{致|いた}します"},
		// None.
		{"大人", "おとな", "{大人|おとな}"},
		{"お間違い", "おかしい", "お{間違|かし}い"},
		{"百舌鳥", "もず", "{百舌鳥|もず}"},
		{"取り消し", "とけし", "{取り消|とけ}し"},
		// Nothing to read.
		{"ありがとう", "ありがとう", "ありがとう"},
		{"猫", "", "猫"},
	} {
		if got := markedRuby(ix.ruby(tc.word, tc.reading)); got != tc.want {
			t.Errorf("ruby(%s, %s) = %s, want %s", tc.word, tc.reading, got, tc.want)
		}
	}
}

func TestReadingsHaveTheWordToLookUp(t *testing.T) {
	e := newEnv(t)
	e.enable(true)
	var got []string
	for _, w := range e.reads("二人でカレーを食べました。3日間").Words {
		got = append(got, markedRuby(w.Ruby)+"="+w.Lookup)
	}
	want := "{二人|ふたり}=二人 で= カレー=カレー を= {食|た}べました=食べる 。= {3日間|みっかかん}=三日"
	if s := strings.Join(got, " "); s != want {
		t.Errorf("got  %s\nwant %s", s, want)
	}
}

func TestEntriesHaveRuby(t *testing.T) {
	e := newEnv(t)
	e.enable(true)
	for word, want := range map[string]string{"食べる": "{食|た}べる", "一人": "{一人|ひとり}", "ありがとう": "ありがとう"} {
		got, err := e.Lookup(word)
		if err != nil || len(got) == 0 || markedRuby(got[0].Ruby) != want {
			t.Errorf("%s = %+v, %v; want %s", word, got, err, want)
		}
	}
}

func (r *readings) loaded() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.tokenizer != nil
}

func TestReadingsAreInMemoryWhileInUseOnly(t *testing.T) {
	e := newEnv(t)
	e.readings.idle = time.Hour
	if got := e.reads("猫"); got.Available || got.Words == nil || len(got.Words) != 0 || e.up.count() != 0 {
		t.Errorf("while off: %+v, %d requests", got, e.up.count())
	}
	e.enable(true)
	e.finds("猫")
	e.Status()
	if e.readings.loaded() {
		t.Error("loaded without being asked for readings")
	}
	n := e.up.count()
	e.reads("猫")
	if !e.readings.loaded() || e.up.count() != n {
		t.Error("not loaded, or something was fetched")
	}

	// Unused for a while: Kagome's pools don't keep it either.
	e.readings.mu.Lock()
	kept := weak.Make(e.readings.tokenizer)
	e.readings.idle = 10 * time.Millisecond
	e.readings.mu.Unlock()
	e.reads("猫")
	for deadline := time.After(10 * time.Second); e.readings.loaded(); {
		select {
		case <-deadline:
			t.Fatal("still loaded")
		case <-time.After(time.Millisecond):
		}
	}
	runtime.GC()
	if kept.Value() != nil {
		t.Error("something still points at the dictionary")
	}
	if !e.reads("猫").Available {
		t.Error("not loaded again")
	}

	e.readings.mu.Lock()
	e.readings.idle = time.Hour
	e.readings.mu.Unlock()
	e.reads("猫")
	e.enable(false)
	if e.readings.loaded() || e.reads("猫").Available || e.files() != "" {
		t.Errorf("after turning off: files %q", e.files())
	}
}

// Without the words, readings like いちにん for 一人 would come back.
func TestReadingsNeedBothDictionaries(t *testing.T) {
	e := newEnv(t)
	var release []byte
	e.up.set(func() {
		release = e.up.responses[ReleaseURL]
		delete(e.up.responses, ReleaseURL)
	})
	e.enable(true)
	if s := e.Status(); s.Installed || !s.Readings {
		t.Fatalf("status = %+v", s)
	}
	if e.reads("一人").Available || e.readings.loaded() {
		t.Error("answered without the words, or loaded for nothing")
	}
	e.up.set(func() { e.up.responses[ReleaseURL] = release })
	e.enable(true)
	if got := marked(e.reads("一人").Words); got != "{一人|ひとり}" {
		t.Errorf("got %s", got)
	}
}

func TestReadingsRunFewAtOnce(t *testing.T) {
	e := newEnv(t)
	e.enable(true)
	for range maxAnalyses {
		e.readings.slots <- struct{}{}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := e.Readings(ctx, "猫"); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
	if e.readings.loaded() {
		t.Error("ran beside the others")
	}
	<-e.readings.slots
	for range 20 { // with a free slot too
		if _, err := e.Readings(ctx, "猫"); !errors.Is(err, context.Canceled) || e.readings.loaded() {
			t.Fatalf("err = %v", err)
		}
	}
	if !e.reads("猫").Available {
		t.Error("the next one doesn't run")
	}
}

// Installations with the dictionary on from before there were readings.
func TestReadingsForAnExistingInstallation(t *testing.T) {
	e := newEnv(t)
	e.enable(true)
	if err := os.Rename(e.path(e.readingsName()), e.path("japanese-readings-older.dict")); err != nil {
		t.Fatal(err)
	}
	n := e.up.count()
	e.restart()
	if !e.finds("猫") {
		t.Error("no lookups without the file for readings")
	}
	e.scheduled(n)
	if s := e.Status(); !s.Readings || !e.reads("猫").Available {
		t.Errorf("status = %+v", s)
	}
	if got := e.up.count(); got != n+1 {
		t.Errorf("%d requests, want the file for readings only", got-n)
	}
	if want := e.readingsName() + " " + indexName; e.files() != want {
		t.Errorf("files = %s, want %s", e.files(), want)
	}
}

func TestReadingsFailThenSucceed(t *testing.T) {
	good := readFile(t, "ipadic-sample.dict")
	for _, tc := range []struct {
		name string
		body []byte
		want api.JapaneseProblem
		wait time.Duration
	}{
		{"missing", nil, api.JapaneseProblemNetwork, firstRetryAfter},
		{"other contents", append(bytes.Clone(good), 0), api.JapaneseProblemInvalid, retryAfter},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			serve := func(b []byte) {
				e.up.set(func() {
					if e.up.responses[ReadingsURL] = b; b == nil {
						delete(e.up.responses, ReadingsURL)
					}
				})
			}
			serve(tc.body)
			e.enable(true)
			if s := e.Status(); !s.Installed || s.Problem != "" || s.Readings || s.ReadingsProblem != tc.want {
				t.Errorf("status = %+v", s)
			}
			if !e.finds("猫") || e.reads("猫").Available || e.files() != indexName {
				t.Errorf("lookups don't go on without readings: files %s", e.files())
			}
			serve(good)
			n := e.up.count()
			e.now = e.now.Add(tc.wait - time.Minute)
			e.restart()
			if e.update != nil || e.timer == nil {
				t.Error("retried too early, or never will")
			}
			e.now = e.now.Add(time.Minute)
			e.restart()
			e.scheduled(n)
			if s := e.Status(); !s.Readings || s.ReadingsProblem != "" || !e.reads("猫").Available {
				t.Errorf("after the retry: %+v", s)
			}
		})
	}
}

func TestDamagedReadingsAreDownloadedAgain(t *testing.T) {
	e := newEnv(t)
	e.enable(true)
	b := readFile(t, "ipadic-sample.dict")
	b[len(b)/2] ^= 1
	if err := os.WriteFile(e.path(e.readingsName()), b, 0o600); err != nil {
		t.Fatal(err)
	}
	n := e.up.count()
	if e.reads("猫").Available {
		t.Error("answered from a damaged file")
	}
	e.scheduled(n)
	if !e.reads("猫").Available {
		t.Error("not repaired")
	}
}
