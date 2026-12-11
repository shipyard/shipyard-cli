package selfupdate

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Method is how the running binary was installed, which decides how to upgrade it.
type Method int

const (
	// MethodDirect is a binary placed on disk by the install script, a
	// download from the releases page, or a previous self-upgrade.
	MethodDirect Method = iota
	// MethodHomebrew is a binary in Homebrew's Cellar. Overwriting it would
	// leave Homebrew recording the old version, so upgrades go through brew.
	MethodHomebrew
)

// Executable returns the running binary's path with symlinks resolved, which
// is where a direct install has to write the new binary.
func Executable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(exe)
}

// DetectMethod reports how the binary at the resolved path exe was installed.
func DetectMethod(exe string) Method {
	if strings.Contains(filepath.ToSlash(exe), "/Cellar/shipyard/") {
		return MethodHomebrew
	}
	return MethodDirect
}

// AssetName is the release file for this platform, as .goreleaser.yaml names it.
func AssetName(goos, goarch string) string {
	name := fmt.Sprintf("shipyard-%s-%s", goos, goarch)
	if goos == "windows" {
		name += ".exe"
	}
	return name
}

// Installer upgrades the running binary to a release.
type Installer struct {
	HTTP   *http.Client
	Out    io.Writer
	Exe    string
	Method Method
	// Current is the running version; a Homebrew upgrade that leaves it in
	// place is reported as a failure, not a success.
	Current string
	// Brew runs a brew subcommand; tests replace it.
	Brew func(ctx context.Context, out io.Writer, args ...string) error
	// BrewVersion returns the version of shipyard Homebrew has installed.
	BrewVersion func(ctx context.Context) (string, error)
	// runCheck tries the downloaded binary before it replaces the running one;
	// nil means checkRuns. Tests replace it where they can't build a real binary.
	runCheck func(ctx context.Context, path string) error
}

// runCheckTimeout bounds the trial run of a downloaded binary.
const runCheckTimeout = 30 * time.Second

// downloadTimeout bounds a whole binary download, so a stalled connection
// can't hang the command the user actually ran.
const downloadTimeout = 5 * time.Minute

// NewInstaller returns an installer for the running binary, at version current.
func NewInstaller(out io.Writer, current string) (*Installer, error) {
	exe, err := Executable()
	if err != nil {
		return nil, fmt.Errorf("could not find the running binary: %w", err)
	}
	in := &Installer{
		HTTP:    &http.Client{Timeout: downloadTimeout},
		Out:     out,
		Exe:     exe,
		Method:  DetectMethod(exe),
		Current: current,
	}
	brew := brewPath(exe)
	in.Brew = func(ctx context.Context, out io.Writer, args ...string) error {
		return runBrew(ctx, brew, out, args...)
	}
	in.BrewVersion = func(ctx context.Context) (string, error) { return brewVersion(ctx, brew) }
	return in, nil
}

// brewPath is the brew that owns the binary at exe: <prefix>/bin/brew for
// <prefix>/Cellar/shipyard/..., so the right Homebrew is used when there are
// two (Apple silicon and Intel) or brew isn't on PATH. Falls back to PATH.
func brewPath(exe string) string {
	slashed := filepath.ToSlash(exe)
	if i := strings.Index(slashed, "/Cellar/"); i >= 0 {
		brew := filepath.Join(filepath.FromSlash(slashed[:i]), "bin", "brew")
		if fi, err := os.Stat(brew); err == nil && !fi.IsDir() {
			return brew
		}
	}
	return "brew"
}

// Install replaces the running binary with the release's and returns the
// version now installed. Homebrew can install an older version than rel when
// its formula lags the GitHub release.
func (in *Installer) Install(ctx context.Context, rel *Release) (string, error) {
	if in.Method == MethodHomebrew {
		return in.installHomebrew(ctx, rel)
	}
	if err := in.installDirect(ctx, rel); err != nil {
		return "", err
	}
	return rel.Version(), nil
}

func (in *Installer) installHomebrew(ctx context.Context, rel *Release) (string, error) {
	if rel.Prerelease {
		return "", errors.New("pre-releases aren't published to Homebrew; install this one from " + rel.HTMLURL)
	}
	// brew only refreshes taps once a day on its own, so a release from
	// this morning is invisible to `brew upgrade` without an update first.
	// A failure here is often an unrelated broken tap, so upgrade anyway;
	// the version check below catches an upgrade that did nothing.
	_, _ = fmt.Fprintln(in.Out, "Updating Homebrew...")
	if err := in.Brew(ctx, in.Out, "update", "--quiet"); err != nil {
		_, _ = fmt.Fprintf(in.Out, "warning: brew update failed (%v); upgrading with what Homebrew already knows\n", err)
	}
	_, _ = fmt.Fprintln(in.Out, "Upgrading with Homebrew...")
	if err := in.Brew(ctx, in.Out, "upgrade", "shipyard"); err != nil {
		return "", fmt.Errorf("brew upgrade shipyard failed: %w", err)
	}
	// brew exits 0 when there's nothing to upgrade, which happens when
	// GitHub has the release before the formula in the tap is updated.
	installed, err := in.BrewVersion(ctx)
	if err != nil {
		return "", fmt.Errorf("could not read the version Homebrew installed: %w", err)
	}
	if !IsNewer(in.Current, installed) {
		return "", fmt.Errorf("the Homebrew formula doesn't have %s yet (it has %s); try again later", rel.Version(), installed)
	}
	return installed, nil
}

func (in *Installer) installDirect(ctx context.Context, rel *Release) error {
	name := AssetName(runtime.GOOS, runtime.GOARCH)
	asset, ok := rel.Asset(name)
	if !ok {
		return fmt.Errorf("release %s has no %s binary", rel.TagName, name)
	}
	sums, ok := rel.Asset("checksums.txt")
	if !ok {
		return fmt.Errorf("release %s has no checksums.txt, so the download can't be verified", rel.TagName)
	}
	want, err := in.checksum(ctx, sums.BrowserDownloadURL, name)
	if err != nil {
		return err
	}

	// Download next to the binary so the final step is a rename within one
	// filesystem. Rewriting the running file in place fails on Linux ("text
	// file busy") and can get the next launch killed on macOS, whose kernel
	// caches the old code signature.
	dir := filepath.Dir(in.Exe)
	// Windows only runs files with an executable extension.
	pattern := ".shipyard-upgrade-*"
	if runtime.GOOS == "windows" {
		pattern += ".exe"
	}
	tmp, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return permissionHint(fmt.Errorf("could not write to %s: %w", dir, err))
	}
	defer func() { _ = os.Remove(tmp.Name()) }()

	_, _ = fmt.Fprintf(in.Out, "Downloading %s...\n", name)
	got, err := in.download(ctx, asset.BrowserDownloadURL, tmp)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("download failed: %w", err)
	}
	if got != want {
		return fmt.Errorf("checksum mismatch for %s: expected %s, got %s", name, want, got)
	}
	if err := os.Chmod(tmp.Name(), 0o755); err != nil {
		return err
	}
	// A verified download can still fail to start here, e.g. a release built
	// with a Go that needs a newer OS. Replacing the binary anyway would leave
	// a CLI that can't run, not even to upgrade or downgrade itself.
	check := in.runCheck
	if check == nil {
		check = checkRuns
	}
	if err := check(ctx, tmp.Name()); err != nil {
		// A cancelled or timed-out run says nothing about the OS version.
		if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("the %s binary's trial run didn't finish, so the current one was left in place: %w", rel.TagName, err)
		}
		msg := fmt.Sprintf("the %s binary doesn't run on this system, so the current one was left in place: %v", rel.TagName, err)
		if runtime.GOOS == "darwin" {
			msg += "\nShipyard releases built with Go 1.27 or later need macOS 13 Ventura or later."
		}
		return errors.New(msg)
	}
	return permissionHint(replace(in.Exe, tmp.Name()))
}

// checkRuns runs the binary at path with --version, which prints the version
// and exits before the CLI reads its config, checks for updates or touches the
// network.
func checkRuns(ctx context.Context, path string) error {
	ctx, cancel := context.WithTimeout(ctx, runCheckTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "--version").CombinedOutput()
	if err == nil {
		return nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return fmt.Errorf("%s --version didn't finish: %w", filepath.Base(path), ctxErr)
	}
	if detail := strings.TrimSpace(string(out)); detail != "" {
		if len(detail) > 500 {
			detail = detail[:500] + "..."
		}
		return fmt.Errorf("%w: %s", err, detail)
	}
	return err
}

// checksum finds name's SHA-256 in the release's checksums.txt.
func (in *Installer) checksum(ctx context.Context, url, name string) (string, error) {
	body, err := in.fetch(ctx, url)
	if err != nil {
		return "", fmt.Errorf("could not download checksums.txt: %w", err)
	}
	defer func() { _ = body.Close() }()
	sc := bufio.NewScanner(body)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) == 2 && fields[1] == name {
			return strings.ToLower(fields[0]), nil
		}
	}
	if err := sc.Err(); err != nil {
		return "", err
	}
	return "", fmt.Errorf("checksums.txt has no entry for %s", name)
}

// download writes url's body to w and returns its SHA-256.
func (in *Installer) download(ctx context.Context, url string, w io.Writer) (string, error) {
	body, err := in.fetch(ctx, url)
	if err != nil {
		return "", err
	}
	defer func() { _ = body.Close() }()
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(w, h), body); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (in *Installer) fetch(ctx context.Context, url string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := in.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("GET %s returned status %d", url, resp.StatusCode)
	}
	return resp.Body, nil
}

// replace moves the new binary over the old one.
func replace(exe, newPath string) error {
	if runtime.GOOS != "windows" {
		return os.Rename(newPath, exe)
	}
	return replaceRenamingOld(exe, newPath)
}

// replaceRenamingOld is how Windows replaces a running executable: it can't
// overwrite one, but it can rename it. The old binary is removed on a later
// run by CleanupOld. An .old left by an earlier upgrade can itself still be
// running, e.g. a long-lived `shipyard mcp serve`, so it may not be removable;
// then the binary is moved aside under a unique name.
func replaceRenamingOld(exe, newPath string) error {
	old := exe + ".old"
	if err := os.Remove(old); err != nil && !errors.Is(err, fs.ErrNotExist) {
		old = fmt.Sprintf("%s.old-%d", exe, time.Now().UnixNano())
	}
	if err := os.Rename(exe, old); err != nil {
		return err
	}
	if err := os.Rename(newPath, exe); err != nil {
		_ = os.Rename(old, exe)
		return err
	}
	return nil
}

// CleanupOld removes what an earlier upgrade left next to the binary: the
// binary a Windows upgrade renamed out of the way, and downloads abandoned by
// Ctrl-C, which skips the deferred removal. Downloads under an hour old may
// belong to an upgrade running in another shell, so they're kept.
func CleanupOld() {
	exe, err := Executable()
	if err != nil {
		return
	}
	if runtime.GOOS == "windows" {
		entries, _ := os.ReadDir(filepath.Dir(exe))
		for _, e := range entries {
			if isOldBinary(filepath.Base(exe), e.Name()) {
				_ = os.Remove(filepath.Join(filepath.Dir(exe), e.Name())) // fails while it's still running
			}
		}
	}
	matches, _ := filepath.Glob(filepath.Join(filepath.Dir(exe), ".shipyard-upgrade-*"))
	for _, m := range matches {
		if fi, err := os.Stat(m); err == nil && time.Since(fi.ModTime()) > time.Hour {
			_ = os.Remove(m)
		}
	}
}

// isOldBinary reports whether name is one replaceRenamingOld made for the
// binary named exe: exe.old or exe.old-<n>, and nothing else a user may keep.
func isOldBinary(exe, name string) bool {
	rest, ok := strings.CutPrefix(name, exe+".old")
	if !ok {
		return false
	}
	if rest == "" {
		return true
	}
	digits, ok := strings.CutPrefix(rest, "-")
	return ok && digits != "" && strings.Trim(digits, "0123456789") == ""
}

func permissionHint(err error) error {
	if err == nil || !errors.Is(err, fs.ErrPermission) {
		return err
	}
	if runtime.GOOS == "windows" {
		return fmt.Errorf("%w\nRun the terminal as Administrator and try again", err)
	}
	return fmt.Errorf("%w\nThe binary's directory isn't writable by you. Try: sudo shipyard upgrade", err)
}

func brewVersion(ctx context.Context, brew string) (string, error) {
	out, err := exec.CommandContext(ctx, brew, "list", "--versions", "shipyard").Output()
	if err != nil {
		return "", err
	}
	return parseBrewVersions(string(out))
}

// parseBrewVersions returns the newest version in `brew list --versions`
// output such as "shipyard 1.10.0 1.9.0_1". Several are listed, in no set
// order, when old kegs haven't been cleaned up; "_1" is a formula revision.
func parseBrewVersions(out string) (string, error) {
	var newest string
	fields := strings.Fields(out)
	for _, f := range fields[min(1, len(fields)):] {
		v, _, _ := strings.Cut(f, "_")
		if _, err := ParseVersion(v); err == nil && (newest == "" || IsNewer(newest, v)) {
			newest = v
		}
	}
	if newest == "" {
		return "", fmt.Errorf("unexpected output %q", strings.TrimSpace(out))
	}
	return newest, nil
}

func runBrew(ctx context.Context, brew string, out io.Writer, args ...string) error {
	cmd := exec.CommandContext(ctx, brew, args...)
	cmd.Stdout, cmd.Stderr = out, out
	return cmd.Run()
}
