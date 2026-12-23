// Package japanesetest imitates a jmdict-simplified release, for tests and the
// offline dev stack.
package japanesetest

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"fmt"
)

// ArchiveURL is where the description says the dictionary is.
func ArchiveURL(tag string) string {
	return "https://github.com/scriptin/jmdict-simplified/releases/download/" + tag + "/jmdict-eng-" + tag + ".json.tgz"
}

// Release packs a dictionary's JSON and describes it as GitHub does.
func Release(tag string, dictionary []byte) (description, archive []byte) {
	archive = Archive("jmdict-eng.json", dictionary)
	asset := func(name, url string, content []byte) map[string]any {
		return map[string]any{"name": name, "browser_download_url": url, "digest": fmt.Sprintf("sha256:%x", sha256.Sum256(content))}
	}
	description, err := json.Marshal(map[string]any{
		"tag_name": tag,
		"assets": []any{
			asset("jmdict-all-"+tag+".json.tgz", "https://github.com/wrong", nil),
			asset("jmdict-eng-common-"+tag+".json.tgz", "https://github.com/wrong", nil),
			asset("jmdict-eng-"+tag+".json.tgz", ArchiveURL(tag), archive),
		},
	})
	if err != nil {
		panic(err)
	}
	return description, archive
}

// Archive is a .tgz with one file.
func Archive(name string, content []byte) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	files := tar.NewWriter(gz)
	// Writes to a buffer can't fail.
	_ = files.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(content)), Typeflag: tar.TypeReg})
	_, _ = files.Write(content)
	_ = files.Close()
	_ = gz.Close()
	return buf.Bytes()
}
