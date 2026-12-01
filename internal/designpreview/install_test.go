package designpreview

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestDownloadChecksBytesAndKeepsVerifiedCache(t *testing.T) {
	data := []byte("official fixture")
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests++; w.Write(data) }))
	defer server.Close()
	a := Artifact{Name: "installer.exe", URL: server.URL, Size: int64(len(data)), SHA256: fmt.Sprintf("%x", sha256.Sum256(data))}
	dir := t.TempDir()
	path, err := Download(context.Background(), server.Client(), a, dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Download(context.Background(), server.Client(), a, dir); err != nil || requests != 1 {
		t.Fatalf("cache not reused: %d %v", requests, err)
	}
	a.SHA256 = fmt.Sprintf("%064d", 0)
	if _, err = Download(context.Background(), server.Client(), a, dir); err == nil {
		t.Fatal("bad digest accepted")
	}
	saved, _ := os.ReadFile(path)
	if string(saved) != string(data) {
		t.Fatal("bad download replaced prior file")
	}
	files, _ := os.ReadDir(dir)
	if len(files) != 1 {
		t.Fatal("left partial files")
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = Download(canceled, server.Client(), a, dir); err == nil {
		t.Fatal("canceled download succeeded")
	}
}

func TestManifestAndWorkerValidation(t *testing.T) {
	if len(Components.Files) != 2 || Components.Version != "0.4.0" {
		t.Fatal("missing runtime manifest")
	}
	for _, a := range append(Components.Files, Components.MSI, Components.Ghostscript, Components.ChineseTransform) {
		if filepath.Base(a.Name) != a.Name || len(a.SHA256) != 64 || a.Size <= 0 {
			t.Fatalf("invalid artifact: %+v", a)
		}
	}
	if _, err := Decode(context.Background(), nil, 4096); err == nil {
		t.Fatal("empty preview accepted")
	}
	if _, err := Decode(context.Background(), []byte("x"), 4097); err == nil {
		t.Fatal("unbounded preview accepted")
	}
}
