package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
)

// stubTranslations are for the phrases of journeys and screenshots.
var stubTranslations = map[string]string{
	"the station is nearby.":         "駅は近くにあります。",
	"駅は近くにあります。":                     "The station is nearby.",
	"where is the nearest bakery":    "一番近いパン屋はどこですか？",
	"一番近いパン屋はどこですか？":                 "Where is the nearest bakery?",
	"my luggage has not arrived yet": "荷物がまだ届いていません。",
	"je voudrais deux billets":       "切符を二枚お願いします。",
	"どうぞお気軽にご覧下さい。":                  "Please feel free to look around.",
	"どうぞお気軽にご覧下さい":                   "Please feel free to look around.",
}

// translateStub speaks the DeepLX API, like MTranServer. Texts containing one
// of these words switch it into a failure mode:
//
//	zz-slow    no answer until POST /stub/release
//	zz-flaky   fails the first time
type translateStub struct {
	release <-chan struct{}
	mu      sync.Mutex
	failed  map[string]bool
}

func (s *translateStub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Text   string `json:"text"`
		Source string `json:"source_lang"`
		Target string `json:"target_lang"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if strings.Contains(in.Text, "zz-slow") {
		select {
		case <-s.release:
		case <-r.Context().Done():
			return
		}
	}
	if strings.Contains(in.Text, "zz-flaky") {
		s.mu.Lock()
		again := s.failed[in.Text]
		if s.failed == nil {
			s.failed = map[string]bool{}
		}
		s.failed[in.Text] = true
		s.mu.Unlock()
		if !again {
			http.Error(w, `{"error":"stub: failed"}`, http.StatusInternalServerError)
			return
		}
	}
	text, ok := stubTranslations[strings.ToLower(in.Text)]
	if !ok || in.Target != "JA" && (in.Source != "JA" || in.Target != "EN") {
		text = "[" + in.Target + "] " + in.Text
	}
	writeJSON(w, map[string]any{"code": http.StatusOK, "data": text, "source_lang": in.Source, "target_lang": in.Target})
}
