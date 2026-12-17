// Package update checks GitHub Releases for a newer FreeView via
// github.com/creativeprojects/go-selfupdate, downloads and verifies the
// Inno Setup installer, and launches it cleanly without holding the target
// binary lock.
package update

import (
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
	selfupdate "github.com/creativeprojects/go-selfupdate"
)

// Repository is the GitHub repository whose releases carry the installers.
const Repository = "OUBIGFA/FreeView"

// Interval is how long a background check leaves between its checks.
const Interval = 24 * time.Hour

// Release is a newer version and its verified installer asset.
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

type githubReleaseJSON struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Tag        string `json:"tag_name"`
	HTMLURL    string `json:"html_url"`
	Body       string `json:"body"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
	Published  string `json:"published_at"`
	Assets     []struct {
		ID     int64  `json:"id"`
		Name   string `json:"name"`
		URL    string `json:"browser_download_url"`
		Digest string `json:"digest"`
		Size   int64  `json:"size"`
	} `json:"assets"`
}

// githubSource adapts FreeView's system-proxy HTTP client and GitHub's
// /releases/latest digest field to creativeprojects/go-selfupdate's Source
// interface so version selection, filtering, and tag validation come from
// go-selfupdate while preserving system proxy support and SHA-256 digests.
type githubSource struct {
	client  *http.Client
	apiBase string

	mu      sync.Mutex
	digests map[int64]string
	sizes   map[int64]int64
}

type sourceRelease struct {
	id         int64
	tag        string
	name       string
	url        string
	notes      string
	draft      bool
	prerelease bool
	published  time.Time
	assets     []selfupdate.SourceAsset
}

func (r *sourceRelease) GetID() int64                       { return r.id }
func (r *sourceRelease) GetTagName() string                 { return r.tag }
func (r *sourceRelease) GetDraft() bool                     { return r.draft }
func (r *sourceRelease) GetPrerelease() bool                { return r.prerelease }
func (r *sourceRelease) GetPublishedAt() time.Time          { return r.published }
func (r *sourceRelease) GetReleaseNotes() string            { return r.notes }
func (r *sourceRelease) GetName() string                    { return r.name }
func (r *sourceRelease) GetURL() string                     { return r.url }
func (r *sourceRelease) GetAssets() []selfupdate.SourceAsset { return r.assets }

type sourceAsset struct {
	id   int64
	name string
	size int
	url  string
}

func (a *sourceAsset) GetID() int64                 { return a.id }
func (a *sourceAsset) GetName() string              { return a.name }
func (a *sourceAsset) GetSize() int                 { return a.size }
func (a *sourceAsset) GetBrowserDownloadURL() string { return a.url }

func (s *githubSource) ListReleases(ctx context.Context, repository selfupdate.Repository) ([]selfupdate.SourceRelease, error) {
	owner, repo, err := repository.GetSlug()
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.apiBase+"/repos/"+owner+"/"+repo+"/releases/latest", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "FreeView-Updater")
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub answered %s", resp.Status)
	}
	var raw githubReleaseJSON
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, err
	}
	// Require strict vX.Y.Z tags with no prerelease or build metadata.
	tagNoV, hasPrefix := strings.CutPrefix(raw.Tag, "v")
	if !hasPrefix {
		return nil, nil
	}
	ver, err := semver.StrictNewVersion(tagNoV)
	if err != nil || ver.Prerelease() != "" || ver.Metadata() != "" {
		return nil, nil
	}
	wantName := "FreeView-" + ver.String() + ".exe"
	published, _ := time.Parse(time.RFC3339, raw.Published)
	var assets []selfupdate.SourceAsset
	s.mu.Lock()
	if s.digests == nil {
		s.digests = map[int64]string{}
		s.sizes = map[int64]int64{}
	}
	for i, a := range raw.Assets {
		digest, ok := strings.CutPrefix(a.Digest, "sha256:")
		decoded, digestErr := hex.DecodeString(digest)
		if a.Name != wantName || !ok || digestErr != nil || len(decoded) != sha256.Size || a.Size <= 0 {
			continue
		}
		id := a.ID
		if id == 0 {
			id = int64(i + 1)
		}
		s.digests[id] = strings.ToLower(digest)
		s.sizes[id] = a.Size
		assets = append(assets, &sourceAsset{
			id:   id,
			name: a.Name,
			size: int(min(a.Size, int64(math.MaxInt))),
			url:  a.URL,
		})
	}
	s.mu.Unlock()
	if len(assets) == 0 {
		return nil, nil
	}
	return []selfupdate.SourceRelease{&sourceRelease{
		id:         raw.ID,
		tag:        raw.Tag,
		name:       raw.Name,
		url:        raw.HTMLURL,
		notes:      raw.Body,
		draft:      raw.Draft,
		prerelease: raw.Prerelease,
		published:  published,
		assets:     assets,
	}}, nil
}

func (s *githubSource) DownloadReleaseAsset(ctx context.Context, rel *selfupdate.Release, assetID int64) (io.ReadCloser, error) {
	if rel == nil || rel.AssetURL == "" {
		return nil, selfupdate.ErrInvalidRelease
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rel.AssetURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "FreeView-Updater")
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("GitHub answered %s", resp.Status)
	}
	return resp.Body, nil
}

// Latest uses creativeprojects/go-selfupdate to detect the newest stable
// FreeView release whose FreeView-<version>.exe asset carries a valid SHA-256
// digest from GitHub.
func (c Client) Latest(ctx context.Context, current string) (Release, bool, error) {
	if _, err := semver.NewVersion(current); err != nil {
		return Release{}, false, fmt.Errorf("version %q: %w", current, err)
	}
	src := &githubSource{client: c.client(), apiBase: c.api()}
	updater, err := selfupdate.NewUpdater(selfupdate.Config{
		Source:  src,
		OS:      "windows",
		Arch:    "amd64",
		Filters: []string{`^freeview-[0-9]+\.[0-9]+\.[0-9]+\.exe$`},
	})
	if err != nil {
		return Release{}, false, err
	}
	latest, found, err := updater.DetectLatest(ctx, selfupdate.ParseSlug(Repository))
	if err != nil || !found || latest == nil {
		return Release{}, false, err
	}
	if latest.LessOrEqual(current) {
		return Release{}, false, nil
	}
	src.mu.Lock()
	digest := src.digests[latest.AssetID]
	size := src.sizes[latest.AssetID]
	src.mu.Unlock()
	if digest == "" || size <= 0 {
		return Release{}, false, nil
	}
	return Release{
		Version: latest.Version(),
		Notes:   latest.ReleaseNotes,
		URL:     latest.AssetURL,
		SHA256:  digest,
		Size:    size,
	}, true, nil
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

// InstallerArgs builds the silent Inno Setup command line for an in-place
// upgrade. Inno Setup's /VERYSILENT /SUPPRESSMSGBOXES /NORESTART /CLOSEAPPLICATIONS
// /FORCECLOSEAPPLICATIONS handles running instances (including through Windows
// directory junctions via Restart Manager) and /DIR pins the exact install root.
// Legacy /S /RELAUNCH is also accepted by our Inno Setup script for older
// FreeView versions upgrading directly to an Inno Setup release.
func InstallerArgs(installDir string, relaunch bool) []string {
	args := []string{
		"/VERYSILENT",
		"/SUPPRESSMSGBOXES",
		"/NORESTART",
		"/CLOSEAPPLICATIONS",
		"/FORCECLOSEAPPLICATIONS",
	}
	if relaunch {
		args = append(args, "/RESTARTAPPLICATIONS", "/RELAUNCH")
	}
	if dir := strings.TrimSpace(installDir); dir != "" {
		args = append(args, "/DIR="+dir)
	}
	return args
}

// Launch starts the installer detached so the caller can immediately quit
// FreeView and release FreeView.exe before the installer writes files.
// Never block on cmd.Wait() while FreeView.exe is still alive.
func Launch(path string) error {
	return launchInstaller(path, true)
}

// LaunchSilent starts the installer detached without relaunching FreeView,
// intended to be invoked as the last FreeView instance exits.
func LaunchSilent(path string) error {
	return launchInstaller(path, false)
}

func launchInstaller(path string, relaunch bool) error {
	installDir := ""
	if exe, err := os.Executable(); err == nil && exe != "" {
		dir := filepath.Dir(exe)
		if resolved, err := filepath.EvalSymlinks(dir); err == nil && resolved != "" {
			dir = resolved
		}
		installDir = dir
	}
	args := InstallerArgs(installDir, relaunch)
	cmd := exec.Command(path, args...)
	cmd.Dir = filepath.Dir(path)
	configureDetachedInstaller(cmd)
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
