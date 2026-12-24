package translate

import "testing"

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
		{"translate guten morgen to english", "clear", "guten morgen", "auto", "en"},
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
		// Japanese text.
		{"猫 in english", "clear", "猫", "ja", "en"},
		{"明日は雨が降ると思います。 in english", "clear", "明日は雨が降ると思います。", "ja", "en"},
		{"猫 en français", "clear", "猫", "ja", "fr"},
		{"猫 in het nederlands", "clear", "猫", "ja", "nl"},
		{"猫 auf deutsch", "clear", "猫", "ja", "de"},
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

		// One dictionary entry away from clear.
		{"cat in japanese", "word", "cat", "en", "ja"},
		{"what is love in japanese", "word", "love", "en", "ja"},
		{"japanese word for cat", "word", "cat", "en", "ja"},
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
		"best books in japanese", "subtitles in french", "hotels in french polynesia",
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
		"translate to english extension",
	} {
		if r, _ := Recognize(q); r.Clear {
			t.Errorf("%q is held back: %+v", q, r)
		}
	}
}

func TestStartsWithVerb(t *testing.T) {
	for q, want := range map[string]bool{
		"translate ": true, " Translate good": true, "please translate x": true, "traduire b": true,
		"traduis ": true, "vertaal g": true, "vertalen ": true, "übersetze g": true, "Übersetzen ": true, "ubersetzen x": true,
		"translate": false, "translated books": false, "translation of x": false, "google translate x": false, "": false,
	} {
		if got := StartsWithVerb(q); got != want {
			t.Errorf("StartsWithVerb(%q) = %v", q, got)
		}
	}
}
