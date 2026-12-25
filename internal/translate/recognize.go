package translate

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Auto asks the service to detect the language of the text.
const Auto = "auto"

// Languages are the ones offered, like the results languages in Settings.
var Languages = []string{"en", "fr", "nl", "de", "es", "it", "pt", "ja"}

// MaxRecognized is in bytes. It is above the longest search, so that a request
// that is too long gets a fitting message.
const MaxRecognized = 16 << 10

// Request is a query that could ask for a translation.
type Request struct {
	Text     string
	From, To string // language codes; From can be Auto
	// Phrasing is the language of the words around Text: "fr" in "chat en japonais".
	Phrasing string
	// Clear means it can't reasonably be anything else, so the web search is
	// held back. When unsure, it isn't set.
	Clear bool
	// Word is set when finding Text in a dictionary would make it clear: "cat in
	// japanese", but not "books in japanese".
	Word bool
	// Whole is set when a question that was left out of Text could belong to it,
	// as in "what's up in japanese".
	Whole string
	// Unnamed is set when no target language is named, so that the profile's can
	// take the place of To.
	Unnamed bool
	// Bare is set when nothing asks for a translation: a sentence on its own.
	Bare bool
}

// phrasing is how one language asks for a translation. {to} stands for the name
// of the target language, {from} for that of the source.
type phrasing struct {
	code string
	// names of Languages, in that order, as patterns.
	names []string
	// from is the word before the source language: "translate X from english".
	from string
	// verb patterns are explicit: "translate X to japanese". ask patterns are
	// not: "best books in japanese". tail patterns put the text last, without
	// anything that separates it: "translate to japanese keyboard".
	verb, ask, tail []string
	// say starts an ask that is explicit after all: "how do you say cat in french".
	say *regexp.Regexp
	// words are common ones, to tell which language a text is in.
	words string
	// sentence matches a whole phrase or sentence. activity matches what people do
	// in a language, which makes it a search: "where can i watch it in japanese".
	// Both see folded text.
	sentence, activity *regexp.Regexp
}

const (
	enVerb = `(?:please |(?:can|could|would) you (?:please )?)?translate `
	enSay  = `(?:(?:how (?:do|would|can) (?:you|i|we) (?:say|write)|how to (?:say|write)|what is the word for|what is|what's|say) )?`
	frVerb = `(?:(?:peux-tu|pouvez-vous|tu peux|vous pouvez) (?:me )?)?(?:traduire|traduis|traduisez|traduit) `
	frSay  = `(?:(?:comment (?:dit[- ]on|on dit|dire|se dit)|dire) )?`
	nlAsk  = `(?:(?:kun|kan|wil) je |(?:kunt|kan|wilt) u )?`
	nlVerb = `(?:vertaal|vertalen) `
	nlSay  = `(?:(?:hoe (?:zeg|schrijf) (?:je|ik)|wat is) )?`
	deAsk  = `(?:(?:kannst du|k(?:ö|oe|o)nnen sie|k(?:ö|oe|o)nntest du) (?:bitte )?)?`
	deVerb = `(?:ü|ue|u)bersetz(?:en|e)? `
	deSay  = `(?:(?:wie (?:sagt man|sage ich|hei(?:ß|ss)t)|was (?:hei(?:ß|ss)t|ist)) )?`
	quoted = `["“”„«»‘「『]`
)

var phrasings = []phrasing{
	{
		code: "en", from: "from",
		names: []string{"english", "french", "dutch", "german", "spanish", "italian", "portuguese", "japanese"},
		verb:  []string{enVerb + `(?:(?:this|the following)(?: [a-z]+)? )?(?:from {from} )?(?:in|to|into) {to} ?: ?(.+)`, enVerb + `(.+?) (?:in|to|into) {to}`},
		tail:  []string{enVerb + `(?:from {from} )?(?:in|to|into) {to} (.+)`},
		ask:   []string{enSay + `(.+?) in {to}`, `{to} (?:word|phrase) for (.+)`},
		say:   regexp.MustCompile(`(?i)^(?:how (?:do|would|can) (?:you|i|we) say|how to say|what is the word for|\S+ (?:word|phrase) for)$`),
		words: "the a an is are am i you we he she they my your to of and it this that not do does have has with for please where what how me at will be as",
		sentence: regexp.MustCompile(`^(?:` + strings.Join([]string{
			`(?:(?:yes|no|hello|hi|hey|sorry|thanks|please|excuse me|but|and|so),? )?(?:i|you|we|he|she|they|it)(?:'(?:s|m|d|ll|ve|re)| (?:am|are|is|was|were|will|won't|would|can|can't|cannot|could|couldn't|have|haven't|has|had|do|don't|does|doesn't|did|didn't|need|want|like|love|feel|think|know|hope|must|should|may|might|got|lost|forgot|came|went|live|work|miss|wish|agree|understand)) \S.*`,
			`i \S+ (?:you|him|her|them|it|the|my|a|an|to|in|at|from) \S.*`,
			`(?:this|that|there)(?:'s| is| are| was| were) \S+ \S.*`,
			// Questions are open-ended, so only ones a phrasebook has.
			`(?:how are|how is|where is|where are|when is|what is|who is|who are|what time is|how much is|how much are|how far is) (?:you|he|she|they|it|this|that|these)(?: (?:doing|going|feeling|today|now|from here|per night))?`,
			`(?:are you|is (?:he|she)) \S.*`,
			`is (?:it|this|that) (?:far|near|close|open|closed|expensive|free|safe|spicy|possible|good|ok|okay|raining|cold|hot|true|yours|taken|correct|right)(?: \S+){0,3}`,
			`(?:is|are) there (?:a|an|any) \S.* (?:nearby|near here|around here)`,
			`(?:can|could|may) (?:i|we) (?:please )?(?:have|pay|see|use|sit|try|order|borrow|come|help|take a (?:photo|picture))\b.*`,
			`(?:can|could|will|would) you (?:please )?(?:help|tell|show|speak|repeat|give|wait|call|open|close|come|take me|write it|say that|marry)\b.*`,
			`(?:where|when) (?:can|do|does|should) (?:i|we|it|you) (?:pay|sit|park|start|open|close|live|work|meet|check (?:in|out)|get off)\b.*`,
			`(?:do|did) (?:you|they) (?:have|know|speak|like|want|need|understand|accept|love|remember|live|sleep|eat|see|hear)\b.*`,
			`how (?:much|long) does (?:it|this|that) (?:cost|take|take to (?:get|walk|go|drive) \S.*)`, `does (?:it|this) (?:hurt|contain \S.*|include \S.*|work)`,
			`how can i help you`,
			`(?:(?:excuse me|hello|hi|sorry),? )?where (?:is|are) (?:the|my|your) \S.*`,
			`(?:the|my|our|your|his|her) \S.* (?:is|are|was|were|isn't|aren't|has|hasn't|have|haven't) \S.*`,
			`(?:let's|please|don't) \S+ \S.*`, `let's \S+`,
			`(?:thank you|thanks|see you|nice to meet you|pleased to meet you|good (?:morning|night|evening|afternoon|luck)|goodbye|happy (?:birthday|new year)|merry christmas|excuse me|you're welcome|how are you|i love you|i miss you|congratulations|get well soon|have a (?:nice|good|great) (?:day|trip|weekend|evening)|no problem|of course)(?:,? (?:everyone|sir|madam|very much|so much|a lot|to you|to all|tomorrow|later|soon|too|for .+|my \S+))?`,
		}, "|") + `)$`),
		activity: words(`watch|watching|read|reading|write|writing|learn\w*|stud(?:y|ying)|play|playing|count|listen|sing|type|typing|spell|pronounce|express|introduce|search|find|buy|download|stream\w*|(?:you|they|we|people) call|call it|called|mean|means|available|dubbed|subbed|subtitles?|word|words|language|episodes?|seasons?|movies?|films?|anime|manga|books?|lyrics|best|top|free|online|pdf|app|website|keyboard|courses?|class(?:es)?|lessons?|version|fluent|fluently|exams?|tests?|jobs?|tutors?|teachers?|degree|certificate|licen[cs]e|homework|essays?|netflix|spotify|youtube|disney|audio|guides?|tours?|podcasts?|radio|news|filmed|improve|improving|practi[cs]e|practicing|speaking|vocabulary|grammar|chatgpt|i?phone|siri|singing|written|meetings?|native|say (?:it|this|that)|customer|support|need help|need some help|(?:do|does) (?:you|they|he|she) say`),
	},
	{
		code: "fr", from: "(?:de l['’]|du|de|depuis l['’]|depuis le)",
		names: []string{"anglais", "fran[cç]ais", "n[ée]erlandais", "allemand", "espagnol", "italien", "portugais", "japonais"},
		verb:  []string{frVerb + `(?:ceci |cette phrase |ce texte )?(?:en|vers le|au) {to} ?: ?(.+)`, frVerb + `(.+?) (?:en|vers le |vers l['’]|vers|au) ?{to}`},
		tail:  []string{frVerb + `(?:en|vers le|au) {to} (.+)`},
		ask:   []string{frSay + `(.+?) en {to}`},
		say:   regexp.MustCompile(`(?i)^comment (?:dit[- ]on|on dit|dire|se dit)$`),
		words: "le la les un une des je tu nous vous est et de du pas que qui mon ma mes dans pour avec ce sont il elle au j ai ou comment t aime a me te va es bonjour bonsoir merci bonne nuit salut",
		sentence: regexp.MustCompile(`^(?:` + strings.Join([]string{
			`(?:(?:oui|non|bonjour|salut|desolee?|pardon|merci|excusez-moi|mais|et),? )?(?:je |j'|tu |nous |vous |ils |elles |on |il (?:est|fait|faut|a|y a|pleut|va|n)\b|elle (?:est|a|va|n)\b|c'est |ce n'est |ca |est-ce que |qu'est-ce que )\S.*`,
			`(?:(?:ou|quand|combien|quelle heure|que|qui) )?\S+-(?:t-)?(?:vous|tu|je|il|elle|nous|on|ils|elles)(?: .*)?`,
			`ou (?:est|sont|se trouve|se trouvent) \S.*`,
			`(?:(?:le|la|les|mon|ma|mes|notre|votre|vos|nos) |l')\S.* (?:est|sont|etait|n'est|ne|a) \S.*`,
			`(?:bonjour|bonsoir|salut|bonne (?:nuit|journee|soiree|annee|chance)|merci(?: beaucoup| bien)?|s'il (?:vous|te) plait|au revoir|a (?:bientot|demain|plus tard)|joyeux (?:anniversaire|noel)|enchantee?|excusez-moi|comment (?:ca va|vas-tu|allez-vous)|bon (?:appetit|voyage|courage)|pas de probleme|de rien)(?:,? (?:a tous|madame|monsieur|pour .+|mon \S+|ma \S+))?`,
		}, "|") + `)$`),
		activity: words(`regard\w*|lire|lis|ecri\w*|appren\w*|etudi\w*|jouer|jouez|joue|compter|traduire|telecharg\w*|trouver|acheter|chercher|disponible|s'appelle|appelle-t-on|mots?|films?|series?|livres?|anime|manga|vostfr|sous-titres|episodes?|saisons?|meilleure?s?|gratuit\w*|paroles|langue|signifie|site|clavier|version|cours|progress\w*|amelior\w*|permis|passer|examens?|tests?|emploi|stage|formation|diplome|master|prof|professeurs?|bilingue|couramment|netflix|youtube|audio|guides?|visites?|aide|parle\w*|formations|travail\w*|recherche\w*|radio|podcasts?`),
	},
	{
		code: "nl", from: "(?:van het|uit het|van)",
		names: []string{"engels", "frans", "nederlands", "duits", "spaans", "italiaans", "portugees", "japans"},
		verb: []string{
			nlVerb + `(?:dit |deze zin |deze tekst )?(?:naar|in)(?: het)? {to} ?: ?(.+)`, nlVerb + `(.+?) (?:naar|in)(?: het)? {to}`,
			nlAsk + `(.+?) (?:naar|in)(?: het)? {to} vertalen`, nlAsk + `(.+?) vertalen (?:naar|in)(?: het)? {to}`,
		},
		tail:  []string{nlVerb + `(?:naar|in)(?: het)? {to} (.+)`},
		ask:   []string{nlSay + `(.+?) in het {to}`},
		say:   regexp.MustCompile(`(?i)^hoe zeg (?:je|ik)$`),
		words: "de het een ik jij je wij we en van niet dat dit met voor mijn naar zijn u waar hoe is ben hou goedemorgen goedenavond dank wel bedankt",
		sentence: regexp.MustCompile(`^(?:` + strings.Join([]string{
			`(?:(?:ja|nee|hallo|hoi|sorry|bedankt|maar|en),? )?(?:ik|jij|je|u|hij|zij|ze|wij|we|jullie|het is|dit is|dat is|er is|er zijn) \S+ \S.*`,
			`(?:(?:hoe|waar|wanneer|hoe laat|wat|hoeveel) )?(?:is|ben|bent|zijn|gaat|heb|hebt|heeft|kunt|mag|wil|wilt|kost|kosten|spreekt|spreek) (?:ik|jij|je|u|hij|zij|ze|wij|we|jullie|het|dit|dat|er|de|deze|mijn|jouw|onze|uw)\b.*`,
			`kan ik (?:u |je |met |hier )?(?:\S+ )*(?:hebben|betalen|krijgen|helpen|zien|proberen|bestellen|zitten)`,
			`(?:de|het|mijn|onze|uw|jouw) \S.* (?:is|zijn|was|waren|heeft|hebben) \S.*`,
			`(?:goede?(?:morgen|middag|navond|nacht)|goeiemorgen|dank (?:je|u)(?: wel)?|dankjewel|dankuwel|bedankt|alsjeblieft|alstublieft|tot (?:ziens|morgen|straks|later)|welterusten|slaap lekker|eet smakelijk|gefeliciteerd|hoe gaat het(?: met (?:je|u|jou))?|veel succes|geen probleem|graag gedaan)(?:,? (?:allemaal|mevrouw|meneer|voor .+|mijn \S+))?`,
		}, "|") + `)$`),
		activity: words(`kijken?|lezen|lees|schrijv\w*|leren|leer|spelen|speel|tellen|zoeken?|vinden|vind|kopen|downloaden|beschikbaar|heet het|woord(?:en)?|films?|series?|boek(?:en)?|anime|manga|ondertitel\w*|aflevering\w*|beste|gratis|cursus|liedjes?|betekent|versie|beter worden|verbeteren|vloeiend|examens?|rijexamen|rijbewijs|tests?|baan|vacatures?|lera(?:ar|res)|lessen|les|studeren|opleiding|netflix|youtube|audio|gids|hulp|werk|werken|zoek|radio|podcasts?`),
	},
	{
		code: "de", from: "(?:aus dem|vom|von)",
		names: []string{"englisch(?:en?)?", "franz(?:ö|oe|o)sisch(?:en?)?", "niederl(?:ä|ae|a)ndisch(?:en?)?", "deutsch(?:en?)?", "spanisch(?:en?)?", "italienisch(?:en?)?", "portugiesisch(?:en?)?", "japanisch(?:en?)?"},
		verb: []string{
			deVerb + `(?:das |dies |diesen satz |diesen text )?(?:ins|auf|nach|in) {to} ?: ?(.+)`, deVerb + `(.+?) (?:ins|auf|nach|in) {to}`,
			deAsk + `(.+?) (?:ins|auf|nach|in) {to} (?:ü|ue|u)bersetzen`, deAsk + `(.+?) (?:ü|ue|u)bersetzen (?:ins|auf|nach|in) {to}`,
		},
		tail:  []string{deVerb + `(?:ins|auf|nach|in) {to} (.+)`},
		ask:   []string{deSay + `(.+?) (?:auf|im) {to}`},
		say:   regexp.MustCompile(`(?i)^(?:wie (?:sagt man|sage ich)|was hei(?:ß|ss)t)$`),
		words: "der die das ein eine ich du wir sie ist und nicht mit fur mein zu den dem wo wie es bin habe liebe dich guten morgen abend danke",
		sentence: regexp.MustCompile(`^(?:` + strings.Join([]string{
			`(?:(?:ja|nein|hallo|entschuldigung|danke|aber|und),? )?(?:ich|du|wir|ihr|er ist|sie ist|sie sind|es ist|es gibt|das ist) \S+ \S.*`,
			`ich \S+ \S+`,
			`(?:(?:wie|wo|wann|was|wie spat|wie viel) )?(?:ist|bin|bist|sind|geht|haben|habe|hast|hat|kannst|konnen|darf|mochten|sprechen|sprichst|kostet) (?:ich|du|er|sie|wir|ihr|es|das|der|die|mein\w*|dein\w*|unser\w*|ihre?)\b.*`,
			`kann ich (?:\S+ )*(?:haben|bezahlen|zahlen|bekommen|sehen|helfen|probieren|bestellen|sitzen)`,
			`(?:der|die|das|mein|meine|unser|unsere|ihre?) \S.* (?:ist|sind|war|waren|hat|haben) \S.*`,
			`wie heiss(?:t du|en sie)`, `ich heisse \S+`, `wie geht's`,
			`(?:guten (?:morgen|tag|abend|appetit)|gute nacht|hallo|danke(?: schon| sehr)?|vielen dank|bitte(?: schon)?|auf wiedersehen|bis (?:morgen|bald|spater)|tschuss|entschuldigung|frohe weihnachten|alles gute(?: zum geburtstag)?|freut mich|kein problem|gern geschehen)(?:,? (?:zusammen|an alle|fur .+|mein \S+|meine \S+))?`,
		}, "|") + `)$`),
		activity: words(`schauen|gucken|ansehen|anschauen|lesen|schreib\w*|lernen|lerne|spielen|spiele|zahlen|suchen|finden|kaufen|herunterladen|verfugbar|heisst|wort|worter|filme?|serien?|bucher|buch|anime|manga|untertitel|folgen?|staffel|beste[nrs]?|kostenlos\w*|kurse?|bedeutet|version|fliessend|prufung\w*|tests?|fuhrerschein|jobs?|lehrer\w*|verbessern|besser werden|unterricht|ausbildung|studium|studieren|netflix|youtube|audio|hilfe|arbeit\w*|stellen?|suche|radio|podcasts?`),
	},
}

func words(pattern string) *regexp.Regexp {
	return regexp.MustCompile(`(?:^|[ ,])(?:` + pattern + `)(?:[ ,?]|$)`)
}

var (
	// tools are what people look for a translator for, rather than text to
	// translate: "translate pdf to english".
	tools = words(`apps?|websites?|web ?pages?|sites?|pages?|pdfs?|documents?|docx?|files?|videos?|subtitles?|srt|images?|photos?|pictures?|screenshots?|text|texts|audio|voice|speech|youtube|google|whatsapp|chrome|safari|firefox|extension|games?|manga|anime|names?|sentences?|words?|online|free|tool|` +
		`fichiers?|sous-titres|texte|gratuit|en ligne|nom|phrases?|` +
		`bestand(?:en)?|afbeelding(?:en)?|foto'?s?|ondertitels?|tekst|gratis|naam|zin|zinnen|website|pagina|` +
		`dokumente?|dateien?|datei|bilder|bild|untertitel|satze?|seite|webseite|kostenlos`)
	// media are looked for in a language far more often than as a word.
	media    = words(`books|movies|films|shows|series|episodes|news|subtitles|captions|music|songs|lyrics|anime|manga|comics|games|novels|magazines|newspapers|podcasts|radio|tv|television|audio|keyboards?|fonts?|wikipedia|websites?|apps?|lessons|courses?|classes|recipes|stories|poems|articles|jobs|videos|audiobooks|names|bible|dub|grammar|alphabet|numbers`)
	operator = regexp.MustCompile(`(?i)(?:^|\s)(?:!\S|-\S|(?:site|filetype|intitle|inurl|lang):)|https?://|www\.`)
	link     = regexp.MustCompile(`(?i)^(?:site:|https?://|www\.)\S+$`)
	courtesy = regexp.MustCompile(`(?i),? (?:please|pls|svp|stp|s['’]il (?:te|vous) pla[iî]t|alsjeblieft|alstublieft|aub|bitte)$`)
	opened   = regexp.MustCompile(`^` + quoted + `.+` + quoted[:len(quoted)-1] + `’」』]$`)
	// otherLanguage is a language and nothing else, in any phrasing: "translate
	// korean to english" is a search for a translator.
	otherLanguage = regexp.MustCompile(`(?i)^(?:(?:from|du|de|van|aus dem|von) (?:het )?|de l['’])?(?:` +
		`korean|chinese|mandarin|cantonese|russian|arabic|hindi|urdu|bengali|punjabi|tamil|persian|farsi|turkish|polish|latin|greek|hebrew|swedish|norwegian|danish|finnish|icelandic|irish|welsh|czech|slovak|hungarian|romanian|bulgarian|serbian|croatian|ukrainian|vietnamese|thai|indonesian|malay|tagalog|filipino|swahili|catalan|afrikaans|albanian|flemish|binary|braille|morse(?: code)?|` +
		`cor[ée]en|chinois|russe|arabe|turc|polonais|grec|h[ée]breu|su[ée]dois|norv[ée]gien|danois|finnois|tch[èe]que|hongrois|roumain|bulgare|serbe|croate|ukrainien|vietnamien|tha[iï]|indon[ée]sien|persan|catalan|flamand|` +
		`koreaans|chinees|russisch|arabisch|turks|pools|latijn|grieks|hebreeuws|zweeds|noors|deens|fins|tsjechisch|hongaars|roemeens|oekra[iï]ens|vietnamees|thais|indonesisch|perzisch|catalaans|vlaams|` +
		`koreanisch|chinesisch|t[üu]rkisch|polnisch|latein(?:isch)?|griechisch|hebr[äa]isch|schwedisch|norwegisch|d[äa]nisch|finnisch|tschechisch|ungarisch|rum[äa]nisch|ukrainisch|vietnamesisch|thail[äa]ndisch|persisch` +
		`)$`)
	anyName = func() *regexp.Regexp {
		var names []string
		for _, p := range phrasings {
			names = append(names, p.names...)
		}
		return regexp.MustCompile(`(?i)(?:` + strings.Join(names, "|") + "|" + languageNames + `|英訳)`)
	}()
	starts = func() *regexp.Regexp {
		verbs := []string{enVerb, frVerb, nlAsk + nlVerb, deAsk + deVerb}
		for i, verb := range verbs {
			verbs[i] = strings.TrimSuffix(verb, " ") + `[ :]`
		}
		return regexp.MustCompile(`(?i)^\s*(?:` + strings.Join(verbs, "|") + `)`)
	}()
)

type pattern struct {
	re   *regexp.Regexp
	to   int // group of the target language's name
	text int
	from int // 0 for none
	kind patternKind
}

type patternKind int

const (
	verbForm patternKind = iota
	tailForm
	askForm
)

type compiled struct {
	phrasing
	patterns  []pattern
	name      []*regexp.Regexp // per language, the whole text
	fromTail  *regexp.Regexp   // "hello from english"
	onlyNames *regexp.Regexp   // "english", "from english"
}

var compiledPhrasings []compiled

func init() { compiledPhrasings = compile() }

func compile() []compiled {
	var out []compiled
	for _, p := range phrasings {
		c := compiled{phrasing: p}
		names := `(?:` + strings.Join(p.names, "|") + `)`
		add := func(kind patternKind, sources []string) {
			for _, src := range sources {
				// Name the groups, because they come in either order.
				src = strings.Replace(src, "(.+", "(?P<text>.+", 1)
				src = strings.ReplaceAll(src, "{to}", "(?P<to>"+names+")")
				src = strings.ReplaceAll(src, "{from}", "(?P<from>"+names+")")
				re := regexp.MustCompile(`(?i)^` + src + `$`)
				c.patterns = append(c.patterns, pattern{re, re.SubexpIndex("to"), re.SubexpIndex("text"), max(0, re.SubexpIndex("from")), kind})
			}
		}
		add(verbForm, p.verb)
		add(tailForm, p.tail)
		add(askForm, p.ask)
		for _, n := range p.names {
			c.name = append(c.name, regexp.MustCompile(`(?i)^(?:`+n+`)$`))
		}
		c.fromTail = regexp.MustCompile(`(?i)^(.+?) ` + p.from + ` ?(` + names + `)$`)
		c.onlyNames = regexp.MustCompile(`(?i)^(?:` + p.from + ` ?)?` + names + `$`)
		out = append(out, c)
	}
	return out
}

func (c compiled) language(name string) string {
	for i, re := range c.name {
		if re.MatchString(name) {
			return Languages[i]
		}
	}
	return ""
}

// StartsWithVerb reports whether text being typed is going to ask for a
// translation: "translate " with the space, in any of the languages.
func StartsWithVerb(q string) bool {
	return starts.MatchString(unglue(strings.Join(strings.Fields(norm.NFC.String(q+"|")), " ")))
}

// MayAsk is for searches that are too long: it reports whether one starts like a
// request, or names a language near its end. The browser leaves those whole
// (clipQuery in web/src/lib/translate.ts), because the start of a request looks
// like any other search.
func MayAsk(q string) bool {
	end := []rune(norm.NFC.String(q[max(0, len(q)-400):]))
	return StartsWithVerb(q) || anyName.MatchString(string(end[max(0, len(end)-60):]))
}

// Recognize decides from its shape alone whether a query asks for a
// translation. It returns false for what is certainly something else.
func Recognize(q string) (Request, bool) {
	if len(q) > MaxRecognized || !utf8.ValidString(q) {
		return Request{}, false
	}
	typed := strings.Join(strings.Fields(norm.NFC.String(q)), " ")
	q = strings.TrimSpace(strings.TrimRight(typed, "?？!！。. "))
	r, kind, ok := recognize(q)
	// After a colon, "please" belongs to the text: "translate to french: yes
	// please". Anywhere else it is for us: "how do you say cat in french please".
	if short := courtesy.ReplaceAllString(q, ""); short != q && (!ok || kind != verbForm) {
		if polite, _, ok := recognize(strings.TrimRight(short, "?？!！。., ")); ok {
			return polite, true
		}
	}
	if !ok {
		r, ok = sentence(typed, q)
	}
	// Trimmed off above, but it tells a question from a statement.
	if end := strings.TrimSpace(typed[len(strings.TrimRight(typed, "?？!！。. ")):]); r.Unnamed && strings.ContainsAny(end, "?？!！") {
		r.Text += end
	}
	return r, ok
}

func recognize(q string) (Request, patternKind, bool) {
	q = unglue(q)
	for _, c := range compiledPhrasings {
		for _, p := range c.patterns {
			m := p.re.FindStringSubmatch(q)
			if m == nil {
				continue
			}
			before := q[:p.re.FindStringSubmatchIndex(q)[2*p.text]]
			r, ok := c.request(before, m[p.text], c.language(m[p.to]), c.language(m[p.from]), p.kind)
			return r, p.kind, ok
		}
	}
	if r, ok := inJapanese(q); ok {
		return r, verbForm, true
	}
	if r, ok := withoutLanguage(q); ok {
		return r, verbForm, true
	}
	return Request{}, 0, false
}

func (c compiled) request(before, raw, to, from string, kind patternKind) (Request, bool) {
	if kind == askForm && operator.MatchString(raw) || link.MatchString(unquote(raw)) {
		return Request{}, false
	}
	if kind != askForm {
		if otherLanguage.MatchString(raw) || slices.ContainsFunc(compiledPhrasings, func(o compiled) bool { return o.onlyNames.MatchString(raw) }) { // "translate english to japanese"
			return Request{}, false
		}
		if m := c.fromTail.FindStringSubmatch(raw); m != nil {
			raw, from = m[1], c.language(m[2])
		}
	}
	r := Request{Text: unquote(raw), From: from, To: to, Phrasing: c.code}
	if !strings.ContainsFunc(r.Text, unicode.IsLetter) {
		return Request{}, false
	}
	if r.From == "" {
		r.From = c.source(r.Text, to)
	}
	if r.From == to && to != "ja" {
		r.From = Auto // a wrong guess
	}
	folded := fold(r.Text)
	japanese := allJapanese(r.Text)
	switch kind {
	case verbForm:
		r.Clear = opened.MatchString(raw) || japanese || c.reads(folded, to) || !tools.MatchString(folded)
		r.Word = r.Clear
	case tailForm:
		r.Clear = c.reads(folded, to) && !vetoed(folded)
	case askForm:
		said := c.say.MatchString(strings.TrimSpace(before)) && !tools.MatchString(folded) && !media.MatchString(folded)
		r.Clear = said || japanese && to != "ja" || c.reads(folded, to) && !vetoed(folded)
		r.Word = !media.MatchString(folded) && !HasJapanese(r.Text)
		// "say goodbye" is not about saying, but "what's up" could be a phrase.
		if c.code == "en" && strings.HasPrefix(strings.ToLower(before), "what") {
			r.Whole = unquote(before + raw)
		}
	}
	return r, true
}

// reads reports whether text is a phrase or a sentence, in the language of the
// request or in another one: "je t'aime in english".
func (c compiled) reads(folded, to string) bool {
	if c.code != to && c.sentence.MatchString(folded) {
		return true
	}
	counts := count(folded)
	for _, other := range compiledPhrasings {
		if other.code != to && other.code != c.code && other.sentence.MatchString(folded) &&
			counts[other.code] > counts[c.code] {
			return true
		}
	}
	return false
}

func vetoed(folded string) bool {
	return slices.ContainsFunc(compiledPhrasings, func(c compiled) bool { return c.activity.MatchString(folded) })
}

// source is the language of a text, as far as it is evident.
func (c compiled) source(text, to string) string {
	if HasJapanese(text) {
		return "ja"
	}
	if c.code == to {
		return guess(fold(text), Auto)
	}
	return guess(fold(text), c.code)
}

// more has common words of languages that requests can't be phrased in.
var more = map[string]string{
	"es": "el la los las un una yo tu es y de no que mi me te para con por esta donde como a hola buenos buenas dias noches gracias quiero voy va hora casa",
	"it": "il lo la gli un una io tu e di non che mi ti per con sono dove come a al ciao buongiorno buonasera grazie voglio vado va casa ora",
	"pt": "o a os as um uma eu e de nao que meu me te para com onde como esta voce ola bom dia obrigado obrigada quero vou casa ao",
}

func count(folded string) map[string]int {
	counts := map[string]int{}
	for _, w := range strings.FieldsFunc(folded, func(r rune) bool { return !unicode.IsLetter(r) }) {
		for lang, set := range commonWords {
			if set[w] {
				counts[lang]++
			}
		}
	}
	return counts
}

var commonWords = func() map[string]map[string]bool {
	out := map[string]map[string]bool{}
	add := func(lang, list string) {
		out[lang] = map[string]bool{}
		for w := range strings.FieldsSeq(list) {
			out[lang][w] = true
		}
	}
	for _, p := range phrasings {
		add(p.code, p.words)
	}
	for lang, list := range more {
		add(lang, list)
	}
	return out
}()

// guess counts common words. A clear majority of two overrules the fallback.
// With less than that against it, the service had better detect the language.
func guess(folded, fallback string) string {
	counts := count(folded)
	best, tie := "", false
	for _, lang := range Languages {
		switch n := counts[lang]; {
		case n == 0:
		case best == "" || n > counts[best]:
			best, tie = lang, false
		case n == counts[best]:
			tie = true
		}
	}
	switch {
	case best == "" || counts[fallback] == counts[best]:
		return fallback
	// The lists of the other languages share words with French and English.
	case tie || counts[best] == 1 || counts[fallback] > 0 && more[best] != "":
		return Auto
	}
	return best
}

// fold drops case and accents, so patterns only need ASCII.
func fold(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) {
			return -1
		}
		return unicode.ToLower(r)
	}, norm.NFKD.String(s))
	return strings.NewReplacer("ß", "ss", "’", "'", "œ", "oe").Replace(s)
}

func unquote(s string) string {
	return strings.TrimSpace(strings.Trim(s, `"'“”„«»‘’「」『』`))
}

// HasJapanese reports whether s contains kana or kanji.
func HasJapanese(s string) bool {
	return strings.ContainsFunc(s, isJapanese)
}

func isJapanese(r rune) bool {
	return unicode.In(r, unicode.Hiragana, unicode.Katakana, unicode.Han)
}

// allJapanese is false for "進撃の巨人 manga". Tシャツ is a Japanese word.
func allJapanese(s string) bool {
	return HasJapanese(s) && !slices.ContainsFunc(strings.Fields(s), func(w string) bool {
		return !HasJapanese(w) && strings.ContainsFunc(w, unicode.IsLetter)
	})
}
