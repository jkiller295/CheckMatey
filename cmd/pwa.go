package main

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"net/http"
)

type staticAssets struct {
	version string
	files   http.Handler
}

func pwaAssets(files fs.FS) ([]byte, staticAssets, error) {
	hash := sha256.New()
	err := fs.WalkDir(files, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		content, err := fs.ReadFile(files, path)
		if err != nil {
			return err
		}
		fmt.Fprintf(hash, "%s\x00%d\x00", path, len(content))
		hash.Write(content)
		return nil
	})
	if err != nil {
		return nil, staticAssets{}, err
	}
	worker, err := fs.ReadFile(files, "service-worker.js")
	version := fmt.Sprintf("%x", hash.Sum(nil)[:12])
	assets := staticAssets{version, http.StripPrefix("/static/", http.FileServerFS(files))}
	return append([]byte(fmt.Sprintf("const VERSION = %q;\n", version)), worker...), assets, err
}

func (a staticAssets) url(path string) string {
	return path + "?v=" + a.version
}

func (a staticAssets) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery == "v="+a.version {
		w.Header().Set("X-Checklist-Assets", a.version)
	}
	a.files.ServeHTTP(w, r)
}
