// Command bangs-update refreshes the embedded bang list from Kagi's
// MIT-licensed repository (https://github.com/kagisearch/bangs).
//
//	go run ./tools/bangs-update
package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

const (
	source  = "https://raw.githubusercontent.com/kagisearch/bangs/main/data/bangs.json"
	license = "https://raw.githubusercontent.com/kagisearch/bangs/main/LICENSE"
	outDir  = "internal/bangs/data"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "bangs-update:", err)
		os.Exit(1)
	}
}

func run() error {
	data, err := get(source)
	if err != nil {
		return err
	}
	// Validate shape before replacing the embedded copy.
	var entries []struct {
		T string `json:"t"`
		U string `json:"u"`
	}
	if err := json.Unmarshal(data, &entries); err != nil {
		return fmt.Errorf("invalid bangs.json: %w", err)
	}
	if len(entries) < 1000 {
		return fmt.Errorf("suspiciously few bangs (%d)", len(entries))
	}
	// Re-encode compactly to keep the binary small.
	var compact bytes.Buffer
	if err := json.Compact(&compact, data); err != nil {
		return err
	}
	var gz bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&gz, gzip.BestCompression)
	zw.ModTime = time.Time{}
	zw.Write(compact.Bytes())
	zw.Close()

	lic, err := get(license)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(outDir, "kagi-bangs.json.gz"), gz.Bytes(), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(outDir, "LICENSE.kagi-bangs"), lic, 0o644); err != nil {
		return err
	}
	fmt.Printf("updated %d bangs (%d KB gzipped)\n", len(entries), gz.Len()/1024)
	return nil
}

func get(url string) ([]byte, error) {
	c := &http.Client{Timeout: 30 * time.Second}
	res, err := c.Get(url)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", url, res.Status)
	}
	return io.ReadAll(io.LimitReader(res.Body, 32<<20))
}
