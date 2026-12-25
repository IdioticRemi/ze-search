package translate

import (
	"os"
	"regexp"
	"testing"
)

func TestRecognize(t *testing.T) {
	// clear: held back. word: held back if a dictionary has it. offer: searched,
	// with a Translate button. Anything else isn't a request at all.
	for _, tc := range []struct{ query, want, text, from, to string }{
		// Explicit, in every language.
		{"translate good morning to japanese", "clear", "good morning", "en", "ja"},
		{"Translate “cat” into Japanese?", "clear", "cat", "en", "ja"},
		{"please translate the train is late to dutch", "clear", "the train is late", "en", "nl"},
		{"translate hello from english to spanish", "clear", "hello", "en", "es"},
		{"translate to japanese: where is the exit", "clear", "where is the exit", "en", "ja"},
		{"translate from english to german: hello", "clear", "hello", "en", "de"},
		{"translate je voudrais un café to japanese", "clear", "je voudrais un café", "fr", "ja"},
		{"translate guten morgen to english", "clear", "guten morgen", "de", "en"},
		{"translate 駅はどこですか to french", "clear", "駅はどこですか", "ja", "fr"},
		{`translate "website" to french`, "clear", "website", "en", "fr"},
		{"translate i sent you the document yesterday to french", "clear", "i sent you the document yesterday", "en", "fr"},
		{"traduire chat en japonais", "clear", "chat", "fr", "ja"},
		{"Traduis « où est la gare » en néerlandais", "clear", "où est la gare", "fr", "nl"},
		{"traduisez bonjour vers l'anglais", "clear", "bonjour", "fr", "en"},
		{"vertaal goedemorgen naar het Japans", "clear", "goedemorgen", "nl", "ja"},
		{"goedemorgen vertalen naar frans", "clear", "goedemorgen", "nl", "fr"},
		{"übersetze Guten Morgen ins Japanische", "clear", "Guten Morgen", "de", "ja"},
		{"guten morgen auf japanisch übersetzen", "clear", "guten morgen", "de", "ja"},
		{"uebersetzen danke auf französisch", "clear", "danke", "de", "fr"},
		{"translate voy a ir a casa to english", "clear", "voy a ir a casa", "es", "en"},
		{"translate vado a casa a dormire to english", "clear", "vado a casa a dormire", "it", "en"},
		{"translate je t'aime to japanese", "clear", "je t'aime", "fr", "ja"},
		{"translate ich liebe dich to french", "clear", "ich liebe dich", "de", "fr"},
		{"translate buenos dias to japanese", "clear", "buenos dias", "es", "ja"},
		{"translate i am at https://example.com/map to french", "clear", "i am at https://example.com/map", "en", "fr"},
		{"translate this to french: see you soon", "clear", "see you soon", "en", "fr"},
		{"translate good morning to japanese please", "clear", "good morning", "en", "ja"},
		{"translate to japanese where is my passport", "clear", "where is my passport", "en", "ja"},
		{"pouvez-vous traduire où est la gare en japonais", "clear", "où est la gare", "fr", "ja"},
		{"kun je goedemorgen vertalen naar het engels", "clear", "goedemorgen", "nl", "en"},
		{"kannst du guten morgen auf japanisch übersetzen", "clear", "guten morgen", "de", "ja"},
		{"how do you say passport in french", "clear", "passport", "en", "fr"},
		{"hoe zeg je paspoort in het frans", "clear", "paspoort", "nl", "fr"},
		{"wie sagt man Reisepass auf englisch", "clear", "Reisepass", "de", "en"},
		{"translate to french my link is https://example.com/map", "clear", "my link is https://example.com/map", "en", "fr"},
		{"translate this to spanish: my kids speak in english", "clear", "my kids speak in english", "en", "es"},
		{"translate to french: yes please", "clear", "yes please", "en", "fr"},
		{"translate to french how are you please", "clear", "how are you", "en", "fr"},
		{"translate to japanese good morning please", "clear", "good morning", "en", "ja"},
		{"japanese word for cat please", "clear", "cat", "en", "ja"},
		{"translate me va a doler to english", "clear", "me va a doler", "auto", "en"},
		{"vertaal naar het japans waar is jouw paspoort", "clear", "waar is jouw paspoort", "nl", "ja"},
		{"translate to japanese: please", "clear", "please", "en", "ja"},
		{"traduis il a faim en anglais", "clear", "il a faim", "fr", "en"},
		{"traduis tu me manques en anglais", "clear", "tu me manques", "fr", "en"},
		{"translate as soon as possible to french", "clear", "as soon as possible", "en", "fr"},
		{"vertaal naar het japans waar is mijn paspoort", "clear", "waar is mijn paspoort", "nl", "ja"},
		{"übersetze ins japanische wo ist mein reisepass", "clear", "wo ist mein reisepass", "de", "ja"},
		{"how do you say you in french", "clear", "you", "en", "fr"},
		// Japanese text.
		{"猫 in english", "clear", "猫", "ja", "en"},
		{"明日は雨が降ると思います。 in english", "clear", "明日は雨が降ると思います。", "ja", "en"},
		{"猫 en français", "clear", "猫", "ja", "fr"},
		{"猫 in het nederlands", "clear", "猫", "ja", "nl"},
		{"猫 auf deutsch", "clear", "猫", "ja", "de"},
		// Typed without spaces, or without a language.
		{"translate どうぞお気軽にご覧下さい。in english", "clear", "どうぞお気軽にご覧下さい。", "ja", "en"},
		{"どうぞお気軽にご覧下さい。in english", "clear", "どうぞお気軽にご覧下さい。", "ja", "en"},
		{"translate どうぞお気軽にご覧下さいin english", "clear", "どうぞお気軽にご覧下さい", "ja", "en"},
		{"translate「どうぞ」to english", "clear", "どうぞ", "ja", "en"},
		{"猫in french", "clear", "猫", "ja", "fr"},
		{"translate どうぞお気軽にご覧下さい。", "clear", "どうぞお気軽にご覧下さい", "ja", "en"},
		{"translate 明日は学校に行く？", "clear", "明日は学校に行く？", "ja", "en"},
		{"ここにいて!in english", "clear", "ここにいて!", "ja", "en"},
		{"ここにいて。in english please", "clear", "ここにいて。", "ja", "en"},
		{"どうぞお気軽にご覧下さい。英語で", "clear", "どうぞお気軽にご覧下さい。", "ja", "en"},
		{"お疲れ様です英語で", "clear", "お疲れ様です", "ja", "en"},
		{"猫は英語で何ですか", "clear", "猫", "ja", "en"},
		{"translate 写真を撮ってもいいですか？", "clear", "写真を撮ってもいいですか？", "ja", "en"},
		{"写真を撮ってもいいですか？を英語に翻訳", "clear", "写真を撮ってもいいですか？", "ja", "en"},
		{"translate Google Mapsで見てください", "clear", "Google Mapsで見てください", "ja", "en"},
		{"translate 名前", "clear", "名前", "ja", "en"},
		{"translate 自動車", "clear", "自動車", "ja", "en"},
		{"translate メールを送った", "clear", "メールを送った", "ja", "en"},
		{"「メールを送った」を英語に翻訳", "clear", "メールを送った", "ja", "en"},
		{"translate 詳しくはhttps://example.comをご覧ください", "clear", "詳しくはhttps://example.comをご覧ください", "ja", "en"},
		{"何してるの英語で", "clear", "何してる", "ja", "en"},
		{"translate: 猫 to english", "clear", "猫", "ja", "en"},
		{"please translate「どうぞ」", "clear", "どうぞ", "ja", "en"},
		{"行こう！", "offer", "行こう！", "ja", "en"},
		// Tool words inside something said or quoted.
		{"「今なら無料」を英語に翻訳", "clear", "今なら無料", "ja", "en"},
		{"What's your name?を日本語に翻訳", "clear", "What's your name?", "auto", "ja"},
		// Links belong to a sentence, search operators don't.
		{"「詳しくはhttps://example.comをご覧ください」を英語に翻訳", "clear", "詳しくはhttps://example.comをご覧ください", "ja", "en"},
		{"translate こんにちは site:example.com", "", "", "", ""},
		{"translate https://ja.wikipedia.org/wiki/ねこ", "", "", "", ""},
		// A colon after the verb.
		{"translate: Tシャツ to french", "clear", "Tシャツ", "ja", "fr"},
		{"translate：どうぞ", "clear", "どうぞ", "ja", "en"},
		{"traduire: どうぞ en anglais", "clear", "どうぞ", "ja", "en"},
		{"traduire「どうぞ」", "clear", "どうぞ", "ja", "fr"},
		{"わかった", "offer", "わかった", "ja", "en"},
		// Searches for a translator, or for something translated.
		{"無料で英語に翻訳", "offer", "無料で", "ja", "en"},
		{"ブラウザで英語に翻訳", "offer", "ブラウザで", "ja", "en"},
		{"日本語 から 英語に翻訳", "", "", "", ""},
		{"ウクライナ語を英語に翻訳", "", "", "", ""},
		{"日本語から英語に翻訳", "", "", "", ""},
		{"韓国語を英語に翻訳", "", "", "", ""},
		{"文章を英語に翻訳", "offer", "文章", "ja", "en"},
		{"吾輩は猫であるの英訳", "offer", "吾輩は猫である", "ja", "en"},
		{"translate -犬 猫", "", "", "", ""},
		{"今日は暑い", "offer", "今日は暑い", "ja", "en"},
		{"どこに行くの?", "offer", "どこに行くの?", "ja", "en"},
		{"translate: どうぞ", "clear", "どうぞ", "ja", "en"},
		{"traduire 猫", "clear", "猫", "ja", "fr"},
		// Asked in Japanese.
		{"どうぞを英語に翻訳して", "clear", "どうぞ", "ja", "en"},
		{"猫を英訳", "clear", "猫", "ja", "en"},
		{"猫は英語で何と言う？", "clear", "猫", "ja", "en"},
		{"helloを日本語に翻訳", "clear", "hello", "auto", "ja"},
		{"お疲れ様です 英語で", "clear", "お疲れ様です", "ja", "en"},
		{"猫 英語で", "offer", "猫", "ja", "en"},
		{"PDFファイルを英語に翻訳", "offer", "PDFファイル", "ja", "en"},
		{"日本語を英語に翻訳", "", "", "", ""},
		// Sentences on their own.
		{"どうぞお気軽にご覧下さい", "offer", "どうぞお気軽にご覧下さい", "ja", "en"},
		{"明日は雨が降るらしい。", "offer", "明日は雨が降るらしい", "ja", "en"},
		{"東京 天気", "", "", "", ""},
		{"進撃の巨人", "", "", "", ""},
		{"translate pdf", "", "", "", ""},

		// Phrases and sentences.
		{"good morning in japanese", "clear", "good morning", "en", "ja"},
		{"how do you say thank you very much in french", "clear", "thank you very much", "en", "fr"},
		{"i am allergic to peanuts in japanese", "clear", "i am allergic to peanuts", "en", "ja"},
		{"where is the station in japanese?", "clear", "where is the station", "en", "ja"},
		{"how much does it cost in german", "clear", "how much does it cost", "en", "de"},
		{"can i have the bill in italian", "clear", "can i have the bill", "en", "it"},
		{"my name is Alex in japanese", "clear", "my name is Alex", "en", "ja"},
		{"comment dit-on je suis fatigué en japonais", "clear", "je suis fatigué", "fr", "ja"},
		{"où est la gare en japonais", "clear", "où est la gare", "fr", "ja"},
		{"j’ai faim en japonais", "clear", "j’ai faim", "fr", "ja"},
		{"parlez-vous anglais en japonais", "clear", "parlez-vous anglais", "fr", "ja"},
		{"hoe zeg je waar is het station in het japans", "clear", "waar is het station", "nl", "ja"},
		{"ik hou van je in het japans", "clear", "ik hou van je", "nl", "ja"},
		{"wie sagt man ich habe hunger auf japanisch", "clear", "ich habe hunger", "de", "ja"},
		{"wo ist der bahnhof auf japanisch", "clear", "wo ist der bahnhof", "de", "ja"},
		{"je voudrais un café in english", "clear", "je voudrais un café", "fr", "en"},

		{"je t'aime in english", "clear", "je t'aime", "fr", "en"},
		{"guten morgen in english", "clear", "guten morgen", "de", "en"},
		{"où est la gare in japanese", "clear", "où est la gare", "fr", "ja"},
		{"how long does it take to get there in french", "clear", "how long does it take to get there", "en", "fr"},
		{"do you have a table for two in french", "clear", "do you have a table for two", "en", "fr"},

		// One dictionary entry away from clear.
		{"cat in japanese", "word", "cat", "en", "ja"},
		{"what is love in japanese", "word", "love", "en", "ja"},
		{"japanese word for cat", "clear", "cat", "en", "ja"},
		{"red bicycle in japanese", "word", "red bicycle", "en", "ja"},
		{"chat en japonais", "word", "chat", "fr", "ja"},

		// Searches that happen to have the shape of a request.
		{"best books in japanese", "offer", "best books", "en", "ja"},
		{"subtitles in french", "offer", "subtitles", "en", "fr"},
		{"anime in japanese", "offer", "anime", "en", "ja"},
		{"translate pdf to english", "offer", "pdf", "auto", "en"},
		{"translate website to english", "offer", "website", "auto", "en"},
		{"translate this page to french", "offer", "this page", "en", "fr"},
		{"translate to japanese keyboard", "offer", "keyboard", "en", "ja"},
		{"traduire un document en anglais", "offer", "un document", "fr", "en"},
		{"進撃の巨人 manga in english", "offer", "進撃の巨人 manga", "ja", "en"},
		{"猫 in japanese", "offer", "猫", "ja", "ja"},

		// Not requests.
		{"hotels in french polynesia", "", "", "", ""},
		{"translate english to japanese", "", "", "", ""},
		{"translate from english to japanese", "", "", "", ""},
		{"google translate english to japanese", "", "", "", ""},
		{"traduire anglais en français", "", "", "", ""},
		{"how to translate a website", "", "", "", ""},
		{"japanese for beginners", "", "", "", ""},
		{"english breakfast", "", "", "", ""},
		{"in japanese", "", "", "", ""},
		{"translate https://example.com to french", "", "", "", ""},
		{"site:example.com manual in french", "", "", "", ""},
		{"!w cat in japanese", "", "", "", ""},
		{"cat in japanese !w", "", "", "", ""},
		{"100 in japanese", "", "", "", ""},
		{"cat\xff in japanese", "", "", "", ""},
	} {
		r, ok := Recognize(tc.query)
		got := ""
		switch {
		case !ok:
		case r.Clear:
			got = "clear"
		case r.Word:
			got = "word"
		default:
			got = "offer"
		}
		if got != tc.want || r.Text != tc.text || r.From != tc.from || r.To != tc.to {
			t.Errorf("%q = %q %+v, want %q %q %s>%s", tc.query, got, r, tc.want, tc.text, tc.from, tc.to)
		}
	}
}

// Ordinary searches must never be held back on their shape alone.
func TestOrdinarySearchesAreNotClear(t *testing.T) {
	for _, q := range []string{
		"where can i watch naruto in japanese", "how do i count in japanese", "how to write a letter in german",
		"what do you call a cat in japanese", "what is it called in french", "is it available in english",
		"how do you introduce yourself in japanese", "how can i improve in japanese", "is there a word for this in japanese",
		"can you play zelda in japanese", "what does it mean in japanese", "learn to read in japanese",
		"harry potter in french", "the little prince in french", "the office in german", "numbers in french",
		"what are the days of the week in japanese", "songs you know in french", "what you need to know about taxes in german",
		"why do they say moshi moshi in japanese", "attack on titan episode 1 in japanese", "wikipedia in dutch",
		"news in german", "the best anime is in japanese", "windows 11 iso in english", "tax form in english",
		"je regarde des films en japonais", "comment on appelle un chat en japonais", "du pain en japonais",
		"films en français", "harry potter en français", "les misérables en anglais", "cours en japonais",
		"boeken in het engels", "films in het nederlands", "waar kan ik films kijken in het engels",
		"bücher auf englisch", "filme auf deutsch", "die unendliche geschichte auf englisch",
		"how to write essays in english", "books in english", "contract template in english", "what we eat in english",
		"translate app to english", "translate google docs to french", "traduire un site en français",
		"vertaal website naar nederlands", "webseite auf deutsch übersetzen", "translate pdf from japanese to english",
		"translate to english extension", "translate korean to english", "translate from chinese to english", "translate latin to english",
		"traduire arabe en français", "vertaal turks naar nederlands", "türkisch auf deutsch übersetzen",
		"how long does it take to become fluent in french", "i am looking for a tutor in french", "i need help in french",
		"i have an exam in french", "can i get netflix in french", "does it have audio in japanese", "is there an audio guide in french",
		"was it filmed in french", "are there any jobs in german", "can i take the driving test in french", "how do you say numbers in french",
		"i have a meeting in french", "it is written in french", "ich suche arbeit auf englisch", "tu peux travailler en anglais",
		"je veux progresser en anglais", "est-ce que je peux passer le permis en anglais", "puis-je passer le permis en anglais",
		"ik wil beter worden in het engels", "kan ik rijexamen doen in het engels",
		"kann ich netflix auf englisch", "kann ich einen führerschein machen auf englisch",
	} {
		if r, _ := Recognize(q); r.Clear {
			t.Errorf("%q is held back: %+v", q, r)
		}
	}
}

func TestStartsWithVerb(t *testing.T) {
	for q, want := range map[string]bool{
		"translate ": true, " Translate good": true, "please translate x": true, "traduire b": true,
		"traduis ": true, "vertaal g": true, "vertalen ": true, "übersetze g": true, "translate\u00a0x": true, "U\u0308bersetze x": true, "kun je vertalen x": true, "please  translate x": true, "translate\u0085x": true, "Übersetzen ": true, "ubersetzen x": true,
		"translate: x": true, "translate:どうぞ": true, "translateどうぞ": true, "please translate「どうぞ": true,
		"translate": false, "translated books": false, "translation of x": false, "google translate x": false, "": false,
	} {
		if got := StartsWithVerb(q); got != want {
			t.Errorf("StartsWithVerb(%q) = %v", q, got)
		}
	}
}

// The browser must leave every long text whole that MayAsk could be about, so it
// needs all the names that requests can end with.
func TestBrowserKnowsTheLanguageNames(t *testing.T) {
	source, err := os.ReadFile("../../web/src/lib/translate.ts")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`const LANGUAGE_NAME =\s*/(.+)/i;`).FindSubmatch(source)
	if m == nil {
		t.Fatal("LANGUAGE_NAME not found")
	}
	browser := regexp.MustCompile("(?i)" + string(m[1]))
	for _, name := range []string{
		"english", "french", "dutch", "german", "spanish", "italian", "portuguese", "japanese",
		"anglais", "français", "francais", "néerlandais", "neerlandais", "allemand", "espagnol", "italien", "portugais", "japonais",
		"engels", "frans", "nederlands", "duits", "spaans", "italiaans", "portugees", "japans",
		"englisch", "französisch", "franzoesisch", "niederländisch", "deutsch", "spanisch", "italienisch", "portugiesisch", "japanisch",
		"英語", "フランス語", "オランダ語", "ドイツ語", "スペイン語", "イタリア語", "ポルトガル語", "日本語", "英訳",
	} {
		if !MayAsk("some text in "+name) || !browser.MatchString(name) {
			t.Errorf("%s: server %v, browser %v", name, MayAsk("some text in "+name), browser.MatchString(name))
		}
	}
}
