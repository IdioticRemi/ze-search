package japanese

import "strings"

// partsOfSpeech words JMdict's tags for learners. Tags not listed (archaic verb
// classes and such) fall back to the prefixes in partOfSpeech.
var partsOfSpeech = map[string]string{
	"adj-i": "i-adjective", "adj-ix": "i-adjective", "adj-na": "na-adjective", "adj-no": "no-adjective",
	"adj-pn": "pre-noun adjective", "adj-t": "taru-adjective", "adj-f": "modifier",
	"adv": "adverb", "adv-to": "adverb", "aux": "auxiliary", "aux-adj": "auxiliary adjective", "aux-v": "auxiliary verb",
	"conj": "conjunction", "cop": "copula", "ctr": "counter", "exp": "expression", "int": "interjection",
	"num": "number", "pn": "pronoun", "pref": "prefix", "prt": "particle", "suf": "suffix",
	"vi": "intransitive", "vt": "transitive", "vk": "irregular verb", "vs": "suru verb", "vs-i": "irregular verb", "vs-s": "suru verb",
}

func partOfSpeech(tag string) string {
	if l, ok := partsOfSpeech[tag]; ok {
		return l
	}
	switch {
	case tag == "n" || strings.HasPrefix(tag, "n-"):
		return "noun"
	case strings.HasPrefix(tag, "v1") || tag == "vz":
		return "ru-verb"
	case strings.HasPrefix(tag, "v5"):
		return "u-verb"
	case strings.HasPrefix(tag, "v"):
		return "verb"
	case strings.HasPrefix(tag, "adj"):
		return "adjective"
	}
	return ""
}

// usage words the tags that tell a learner when to use a word. "uk" (usually
// kana) is a field of its own.
var usage = map[string]string{
	"abbr": "abbreviation", "arch": "archaic", "chn": "children's language", "col": "colloquial", "dated": "dated",
	"derog": "derogatory", "euph": "euphemistic", "fam": "familiar", "fem": "used by women", "form": "formal",
	"hist": "historical", "hon": "honorific", "hum": "humble", "id": "idiom", "joc": "humorous", "male": "used by men",
	"net-sl": "internet slang", "obs": "obsolete", "poet": "poetic", "pol": "polite", "proverb": "proverb",
	"rare": "rare", "sens": "sensitive", "sl": "slang", "m-sl": "slang", "vulg": "vulgar", "X": "vulgar",
	"hob": "Hokkaido dialect", "ksb": "Kansai dialect", "ktb": "Kanto dialect", "kyb": "Kyoto dialect", "kyu": "Kyushu dialect",
	"nab": "Nagano dialect", "osb": "Osaka dialect", "rkb": "Ryukyu dialect", "thb": "Tohoku dialect", "tsb": "Tosa dialect", "tsug": "Tsugaru dialect",
}

// preferred names the everyday answer to common English words and phrases where
// JMdict lists several and its data can't tell which one a learner needs. The
// entry itself still comes from JMdict; a missing one is skipped.
var preferred = map[string]string{
	"thanks":              "ありがとう",
	"goodnight":           "おやすみなさい",
	"i love you":          "大好き",
	"hi":                  "こんにちは",
	"please":              "お願いします",
	"yes":                 "はい",
	"no":                  "いいえ",
	"sorry":               "ごめんなさい",
	"im sorry":            "ごめんなさい",
	"how are you":         "お元気ですか",
	"youre welcome":       "どういたしまして",
	"happy new year":      "明けましておめでとうございます",
	"congratulations":     "おめでとうございます",
	"good luck":           "頑張って",
	"good job":            "お疲れ様",
	"lets eat":            "いただきます",
	"how much is it":      "幾ら",
	"see you later":       "またね",
	"pleased to meet you": "はじめまして",
	"i":                   "私",
	"you":                 "あなた",
	"right":               "右",
	"station":             "駅",
	"train station":       "駅",
	"friend":              "友達",
	"teacher":             "先生",
	"mother":              "お母さん",
	"father":              "お父さん",
	"eat":                 "食べる",
	"rice":                "ご飯",
	"beer":                "ビール",
	"delicious":           "美味しい",
	"big":                 "大きい",
	"small":               "小さい",
	"new":                 "新しい",
	"old":                 "古い",
	"cold":                "寒い",
	"run":                 "走る",
	"work":                "仕事",
}
