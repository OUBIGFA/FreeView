package update

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var installer = []byte("installer bytes")

func digestOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// server answers as GitHub does for the latest release: tag, asset name and digest.
func server(t *testing.T, tag, asset, digest string, body []byte) Client {
	t.Helper()
	mux := http.NewServeMux()
	var base string
	mux.HandleFunc("/repos/"+Repository+"/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"tag_name":%q,"body":"notes","assets":[{"name":%q,"browser_download_url":%q,"digest":%q,"size":%d}]}`,
			tag, asset, base+"/download", digest, len(body))
	})
	mux.HandleFunc("/download", func(w http.ResponseWriter, r *http.Request) { w.Write(body) })
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	base = srv.URL
	return Client{API: srv.URL}
}

func TestFindsANewerRelease(t *testing.T) {
	c := server(t, "v0.2.0", "FreeView-0.2.0.exe", "sha256:"+digestOf(installer), installer)
	rel, ok, err := c.Latest(context.Background(), "0.1.2")
	if err != nil || !ok {
		t.Fatalf("Latest = %+v, %v, %v", rel, ok, err)
	}
	if rel.Version != "0.2.0" || rel.Notes != "notes" || rel.SHA256 != digestOf(installer) {
		t.Errorf("release = %+v", rel)
	}
}

func TestIgnoresReleasesThatAreNotNewerOrNotInstallable(t *testing.T) {
	good := "sha256:" + digestOf(installer)
	for name, c := range map[string]Client{
		"same version":       server(t, "v0.1.2", "FreeView-0.1.2.exe", good, installer),
		"older version":      server(t, "v0.1.0", "FreeView-0.1.0.exe", good, installer),
		"pre-release tag":    server(t, "v0.2.0-rc1", "FreeView-0.2.0-rc1.exe", good, installer),
		"other asset":        server(t, "v0.2.0", "appcast.xml", good, installer),
		"no digest":          server(t, "v0.2.0", "FreeView-0.2.0.exe", "", installer),
		"missing tag prefix": server(t, "0.2.0", "FreeView-0.2.0.exe", good, installer),
		"invalid digest":     server(t, "v0.2.0", "FreeView-0.2.0.exe", "sha256:"+strings.Repeat("z", 64), installer),
	} {
		if rel, ok, err := c.Latest(context.Background(), "0.1.2"); ok || err != nil {
			t.Errorf("%s: Latest = %+v, %v, %v", name, rel, ok, err)
		}
	}
}

func TestDownloadEnforcesReleaseSize(t *testing.T) {
	c := server(t, "v0.2.0", "FreeView-0.2.0.exe", "sha256:"+digestOf(installer), installer)
	rel, _, _ := c.Latest(context.Background(), "0.1.2")
	rel.Size--
	if _, err := c.Download(context.Background(), rel, t.TempDir()); err == nil {
		t.Fatal("accepted an installer larger than the release size")
	}
}

func TestLatestReportsGitHubErrors(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	if _, ok, err := (Client{API: srv.URL}).Latest(context.Background(), "0.1.2"); ok || err == nil {
		t.Errorf("a 404 gave ok=%v err=%v", ok, err)
	}
}

func TestDownloadChecksTheDigest(t *testing.T) {
	dir := t.TempDir()
	c := server(t, "v0.2.0", "FreeView-0.2.0.exe", "sha256:"+digestOf(installer), installer)
	rel, _, _ := c.Latest(context.Background(), "0.1.2")
	path, err := c.Download(context.Background(), rel, dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); string(got) != string(installer) {
		t.Errorf("downloaded %q", got)
	}

	rel.SHA256 = digestOf([]byte("another"))
	if _, err := c.Download(context.Background(), rel, dir); err == nil {
		t.Error("a download that does not match its digest was accepted")
	}
	if got, err := os.ReadFile(filepath.Join(dir, "FreeView-0.2.0.exe")); err != nil || !bytes.Equal(got, installer) {
		t.Error("a failed download destroyed the previously verified installer")
	}
}

func TestCheckSchedule(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "update-check")
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	if !Due(path, now) {
		t.Error("no file: a check is due")
	}
	if err := Mark(path, now); err != nil {
		t.Fatal(err)
	}
	for at, want := range map[time.Duration]bool{time.Hour: false, 23 * time.Hour: false, Interval: true, -time.Hour: true} {
		if got := Due(path, now.Add(at)); got != want {
			t.Errorf("Due after %v = %v, want %v", at, got, want)
		}
	}
}

func TestDownloadReusesVerifiedAndResumesPartial(t *testing.T) {
	payload := bytes.Repeat([]byte("0123456789abcdef"), 1024)
	digest := digestOf(payload)
	var requests atomic.Int32
	var sawRange atomic.Bool
	mux := http.NewServeMux()
	var base string
	mux.HandleFunc("/repos/"+Repository+"/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"tag_name":"v0.2.0","assets":[{"name":"FreeView-0.2.0.exe","browser_download_url":%q,"digest":%q,"size":%d}]}`,
			base+"/download", "sha256:"+digest, len(payload))
	})
	mux.HandleFunc("/download", func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if rng := r.Header.Get("Range"); strings.HasPrefix(rng, "bytes=") {
			sawRange.Store(true)
			var start int
			fmt.Sscanf(rng, "bytes=%d-", &start)
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(payload)-1, len(payload)))
			w.WriteHeader(http.StatusPartialContent)
			w.Write(payload[start:])
			return
		}
		w.Write(payload)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	base = srv.URL
	client := Client{API: srv.URL, HTTP: srv.Client()}
	rel, ok, err := client.Latest(context.Background(), "0.1.0")
	if err != nil || !ok {
		t.Fatalf("Latest failed: %v %v", ok, err)
	}

	dir := t.TempDir()
	part := filepath.Join(dir, "FreeView-0.2.0.exe.part")
	if err := os.WriteFile(part, payload[:4096], 0o600); err != nil {
		t.Fatal(err)
	}
	var lastDownloaded, lastTotal int64
	path, err := client.DownloadProgress(context.Background(), rel, dir, func(d, tot int64) {
		lastDownloaded, lastTotal = d, tot
	})
	if err != nil {
		t.Fatal(err)
	}
	if !sawRange.Load() {
		t.Fatal("DownloadProgress did not send Range header to resume partial file")
	}
	if lastDownloaded != int64(len(payload)) || lastTotal != int64(len(payload)) {
		t.Fatalf("progress = %d/%d, want %d/%d", lastDownloaded, lastTotal, len(payload), len(payload))
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatal("resumed file content mismatch")
	}
	// Calling DownloadProgress again must reuse the verified file without downloading.
	before := requests.Load()
	if _, err := client.DownloadProgress(context.Background(), rel, dir, nil); err != nil {
		t.Fatal(err)
	}
	if requests.Load() != before {
		t.Fatal("verified installer was downloaded again")
	}
}

func TestDownloadRecoversFromCorruptPartial(t *testing.T) {
	payload := bytes.Repeat([]byte("abcdefgh"), 512)
	digest := digestOf(payload)
	client := server(t, "v0.2.0", "FreeView-0.2.0.exe", "sha256:"+digest, payload)
	rel, ok, err := client.Latest(context.Background(), "0.1.0")
	if err != nil || !ok {
		t.Fatalf("Latest failed: %v %v", ok, err)
	}
	dir := t.TempDir()
	part := filepath.Join(dir, "FreeView-0.2.0.exe.part")
	if err := os.WriteFile(part, bytes.Repeat([]byte("X"), 512), 0o600); err != nil {
		t.Fatal(err)
	}
	path, err := client.Download(context.Background(), rel, dir)
	if err != nil {
		t.Fatalf("failed to recover from corrupt partial: %v", err)
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, payload) {
		t.Fatal("recovered file content mismatch")
	}
}

func TestStageAndLoadLifecycle(t *testing.T) {
	dir := t.TempDir()
	oldFile := filepath.Join(dir, "FreeView-0.1.5.exe")
	if err := os.WriteFile(oldFile, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	client := server(t, "v0.2.0", "FreeView-0.2.0.exe", "sha256:"+digestOf(installer), installer)
	rel, _, _ := client.Latest(context.Background(), "0.1.2")
	path, err := client.Download(context.Background(), rel, dir)
	if err != nil {
		t.Fatal(err)
	}
	staged, err := Stage(dir, rel, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(oldFile); !os.IsNotExist(err) {
		t.Error("Stage did not clean up older installer")
	}
	loaded, ok := LoadStaged(dir, "0.1.2")
	if !ok || loaded.Version != "0.2.0" || loaded.Path != staged.Path {
		t.Fatalf("LoadStaged(0.1.2) = %+v, %v", loaded, ok)
	}
	// Once running the new version, LoadStaged cleans up the manifest and file.
	if _, ok := LoadStaged(dir, "0.2.0"); ok {
		t.Fatal("LoadStaged returned already-installed version")
	}
	if _, err := os.Stat(staged.Path); !os.IsNotExist(err) {
		t.Error("LoadStaged did not clean up applied installer")
	}
}

func TestWindowsProxyParsingAndBypass(t *testing.T) {
	if u, err := parseWindowsProxyList("127.0.0.1:3067", "https"); err != nil || u == nil || u.String() != "http://127.0.0.1:3067" {
		t.Fatalf("bare proxy = %v, %v", u, err)
	}
	if u, err := parseWindowsProxyList("http=10.0.0.1:8080;https=10.0.0.2:8443", "https"); err != nil || u == nil || u.String() != "http://10.0.0.2:8443" {
		t.Fatalf("per-scheme proxy = %v, %v", u, err)
	}
	if u, err := parseWinHTTPProxyInfo("PROXY 127.0.0.1:7890; DIRECT", "https"); err != nil || u == nil || u.String() != "http://127.0.0.1:7890" {
		t.Fatalf("winhttp proxy = %v, %v", u, err)
	}
	uLocal, _ := url.Parse("http://intranet/path")
	uGitHub, _ := url.Parse("https://api.github.com/repos")
	if !matchesProxyBypass("<local>;*.corp.example", uLocal) {
		t.Fatal("<local> should bypass single-label host")
	}
	if matchesProxyBypass("<local>;*.corp.example", uGitHub) {
		t.Fatal("api.github.com should not match bypass")
	}
}

func TestInstallerArgsIncludeSilentCloseAndDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "FreeView")
	args := InstallerArgs(dir, true)
	joined := strings.Join(args, " ")
	for _, want := range []string{"/VERYSILENT", "/SUPPRESSMSGBOXES", "/NORESTART", "/CLOSEAPPLICATIONS", "/FORCECLOSEAPPLICATIONS", "/RESTARTAPPLICATIONS", "/RELAUNCH", "/DIR=" + dir} {
		if !strings.Contains(joined, want) {
			t.Fatalf("InstallerArgs(relaunch=true) = %q, missing %q", joined, want)
		}
	}
	silent := strings.Join(InstallerArgs("", false), " ")
	if strings.Contains(silent, "/RELAUNCH") || strings.Contains(silent, "/RESTARTAPPLICATIONS") {
		t.Fatalf("InstallerArgs(relaunch=false) unexpectedly requested relaunch: %q", silent)
	}
}
