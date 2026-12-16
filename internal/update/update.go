// Package update finds a newer FreeView on GitHub, downloads its installer
// and starts it. The release holds the installer alone: its version is the
// release's tag, and the SHA-256 the download is checked against is the one
// GitHub states for the asset in its release API.
package update

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Masterminds/semver/v3"
)

// Repository is the GitHub repository whose releases carry the installers.
const Repository = "OUBIGFA/FreeView"

// Interval is how long a background check leaves between its checks.
const Interval = 24 * time.Hour

// Release is a newer version and its installer.
type Release struct {
	Version string
	Notes   string
	URL     string
	SHA256  string
	Size    int64
}

// Client reads releases from API, GitHub's API address unless a test sets another.
type Client struct {
	HTTP *http.Client
	API  string
}

var sharedHTTPClient = sync.OnceValue(func() *http.Client {
	return NewHTTPClient()
})

func (c Client) client() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return sharedHTTPClient()
}

func (c Client) api() string {
	if c.API != "" {
		return strings.TrimRight(c.API, "/")
	}
	return "https://api.github.com"
}

type githubRelease struct {
	Tag    string `json:"tag_name"`
	Body   string `json:"body"`
	Assets []struct {
		Name   string `json:"name"`
		URL    string `json:"browser_download_url"`
		Digest string `json:"digest"`
		Size   int64  `json:"size"`
	} `json:"assets"`
}

// Latest reads the latest release, which GitHub keeps free of drafts and
// pre-releases. It reports false when that is not newer than current or has
// no installer named FreeView-<version>.exe with a SHA-256 digest.
func (c Client) Latest(ctx context.Context, current string) (Release, bool, error) {
	have, err := semver.NewVersion(current)
	if err != nil {
		return Release{}, false, fmt.Errorf("version %q: %w", current, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.api()+"/repos/"+Repository+"/releases/latest", nil)
	if err != nil {
		return Release{}, false, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "FreeView-Updater")
	resp, err := c.client().Do(req)
	if err != nil {
		return Release{}, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Release{}, false, fmt.Errorf("GitHub answered %s", resp.Status)
	}
	var rel githubRelease
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return Release{}, false, err
	}
	tag, hasPrefix := strings.CutPrefix(rel.Tag, "v")
	if !hasPrefix {
		return Release{}, false, nil
	}
	version, err := semver.StrictNewVersion(tag)
	if err != nil || version.Prerelease() != "" || version.Metadata() != "" {
		return Release{}, false, nil
	}
	if !version.GreaterThan(have) {
		return Release{}, false, nil
	}
	name := "FreeView-" + version.String() + ".exe"
	for _, a := range rel.Assets {
		digest, ok := strings.CutPrefix(a.Digest, "sha256:")
		decoded, digestErr := hex.DecodeString(digest)
		if a.Name == name && ok && digestErr == nil && len(decoded) == sha256.Size && a.Size > 0 {
			return Release{Version: version.String(), Notes: rel.Body, URL: a.URL, SHA256: digest, Size: a.Size}, true, nil
		}
	}
	return Release{}, false, nil
}

// Download saves and verifies a private temporary file before replacing
// the installer. Concurrent windows and failed downloads cannot truncate
// a previously verified installer.
func (c Client) Download(ctx context.Context, r Release, dir string) (string, error) {
	return c.DownloadProgress(ctx, r, dir, nil)
}

// DownloadProgress downloads r into dir, reusing an already-verified installer
// or resuming an interrupted partial download via HTTP Range when possible.
func (c Client) DownloadProgress(ctx context.Context, r Release, dir string, progress func(downloaded, total int64)) (string, error) {
	if r.Size <= 0 || r.Size == math.MaxInt64 {
		return "", errors.New("invalid installer size")
	}
	if r.Version == "" || strings.ContainsAny(r.Version, `/\`) {
		return "", errors.New("invalid release version")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	cleanupStaleTemps(dir, time.Now())
	path := filepath.Join(dir, "FreeView-"+r.Version+".exe")
	if verifyInstallerFile(path, r.Size, r.SHA256) == nil {
		if progress != nil {
			progress(r.Size, r.Size)
		}
		return path, nil
	}

	part := path + ".part"
	for attempt := 0; attempt < 2; attempt++ {
		var offset int64
		if attempt == 0 {
			if info, err := os.Stat(part); err == nil && info.Mode().IsRegular() {
				if info.Size() > 0 && info.Size() < r.Size {
					offset = info.Size()
				} else if info.Size() == r.Size && verifyInstallerFile(part, r.Size, r.SHA256) == nil {
					if err := os.Rename(part, path); err != nil {
						return "", err
					}
					if progress != nil {
						progress(r.Size, r.Size)
					}
					return path, nil
				} else {
					_ = os.Remove(part)
				}
			}
		}

		resumed, err := c.fetchToPart(ctx, r, part, offset, progress)
		if err != nil {
			if resumed && attempt == 0 && ctx.Err() == nil {
				_ = os.Remove(part)
				continue
			}
			return "", err
		}
		if err := verifyInstallerFile(part, r.Size, r.SHA256); err != nil {
			_ = os.Remove(part)
			if resumed && attempt == 0 && ctx.Err() == nil {
				continue
			}
			return "", err
		}
		if err := os.Rename(part, path); err != nil {
			return "", err
		}
		return path, nil
	}
	return "", errors.New("the installer download failed verification")
}

func (c Client) fetchToPart(ctx context.Context, r Release, part string, offset int64, progress func(downloaded, total int64)) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.URL, nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("User-Agent", "FreeView-Updater")
	if offset > 0 {
		req.Header.Set("Range", "bytes="+strconv.FormatInt(offset, 10)+"-")
	}
	resp, err := c.client().Do(req)
	if err != nil {
		return offset > 0, err
	}
	defer resp.Body.Close()

	resumed := false
	flags := os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	switch resp.StatusCode {
	case http.StatusOK:
		offset = 0
	case http.StatusPartialContent:
		if offset == 0 || !validContentRange(resp.Header.Get("Content-Range"), offset, r.Size) {
			return true, errors.New("unexpected partial response range")
		}
		resumed = true
		flags = os.O_CREATE | os.O_WRONLY | os.O_APPEND
	case http.StatusRequestedRangeNotSatisfiable:
		return true, fmt.Errorf("GitHub answered %s", resp.Status)
	default:
		return offset > 0, fmt.Errorf("GitHub answered %s", resp.Status)
	}

	file, err := os.OpenFile(part, flags, 0o600)
	if err != nil {
		return resumed, err
	}
	if progress != nil {
		progress(offset, r.Size)
	}

	written := offset
	buf := make([]byte, 64<<10)
	remaining := r.Size - offset + 1
	reader := io.LimitReader(resp.Body, remaining)
	lastReport := time.Now()
	for {
		n, readErr := reader.Read(buf)
		if n > 0 {
			if _, writeErr := file.Write(buf[:n]); writeErr != nil {
				_ = file.Close()
				return resumed, writeErr
			}
			written += int64(n)
			if progress != nil && (written >= r.Size || time.Since(lastReport) >= 100*time.Millisecond) {
				progress(min(written, r.Size), r.Size)
				lastReport = time.Now()
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			_ = file.Close()
			return resumed, readErr
		}
	}
	if err := file.Close(); err != nil {
		return resumed, err
	}
	if written != r.Size {
		return resumed, errors.New("the installer's size does not match the release")
	}
	if progress != nil {
		progress(r.Size, r.Size)
	}
	return resumed, nil
}

func validContentRange(header string, offset, total int64) bool {
	prefix := "bytes " + strconv.FormatInt(offset, 10) + "-"
	if !strings.HasPrefix(header, prefix) {
		return false
	}
	rest := header[len(prefix):]
	_, totalPart, ok := strings.Cut(rest, "/")
	if !ok {
		return false
	}
	return totalPart == strconv.FormatInt(total, 10)
}

func verifyInstallerFile(path string, size int64, expectedSHA256 string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() != size {
		return errors.New("the installer's size does not match the release")
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	sum := sha256.New()
	if _, err := io.Copy(sum, file); err != nil {
		return err
	}
	if !strings.EqualFold(hex.EncodeToString(sum.Sum(nil)), expectedSHA256) {
		return errors.New("the installer's SHA-256 does not match the release")
	}
	return nil
}

func cleanupStaleTemps(dir string, now time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasPrefix(name, ".freeview-download-") && strings.HasSuffix(name, ".tmp") {
			if info, err := entry.Info(); err == nil && now.Sub(info.ModTime()) > 5*time.Minute {
				_ = os.Remove(filepath.Join(dir, name))
			}
		}
	}
}

// Launch starts the installer silently. It quits the running FreeView,
// installs the new version and opens it again.
func Launch(path string) error {
	cmd := exec.Command(path, "/S", "/RELAUNCH")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	if err := cmd.Wait(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return fmt.Errorf("%w: %s", err, msg)
		}
		return err
	}
	return nil
}

// LaunchSilent starts the installer in silent mode without relaunching
// FreeView. Call this after the application exits so the update completes in
// the background and takes effect on the next startup.
func LaunchSilent(path string) error {
	cmd := exec.Command(path, "/S")
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// Due reports whether the last check, whose time is kept in the file at
// path, is a day old or more. A missing or unreadable file, or a time ahead
// of now, makes a check due.
func Due(path string, now time.Time) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return true
	}
	last, err := time.Parse(time.RFC3339, strings.TrimSpace(string(data)))
	if err != nil {
		return true
	}
	since := now.Sub(last)
	return since < 0 || since >= Interval
}

// Mark keeps now as the time of the last check in the file at path.
func Mark(path string, now time.Time) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(now.UTC().Format(time.RFC3339)+"\n"), 0o600)
}
