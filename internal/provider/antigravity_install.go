package provider

import (
	"archive/zip"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"lever/internal/model"
)

// Official ACP Registry manifest for the managed antigravity-acp runtime.
// Resolved only when the user explicitly clicks Install or Update; never
// fetched or upgraded automatically in the background.
const (
	antigravityRegistryURL       = "https://cdn.agentclientprotocol.com/registry/v1/latest/registry.json"
	antigravityReleaseURLPrefix  = "https://dl.google.com/agy-extensions/releases/"
	antigravityInstallRecordFile = ".install-complete.json"
	antigravityRegistryAgentID   = "antigravity-acp"

	maxAntigravityRegistryBytes = 4 << 20    // 4 MiB
	maxAntigravityInstallRecordBytes   = 8 << 10    // 8 KiB
	maxAntigravityArchiveBytes  = 1024 << 20 // 1 GiB
	maxAntigravityBinaryBytes   = 2 << 30    // 2 GiB (Linux agy_acp_server.par can exceed 700 MiB)
)

var (
	antigravitySemverRE = regexp.MustCompile(`^(\d+)\.(\d+)\.(\d+)$`)
	antigravitySHA256RE = regexp.MustCompile(`^[a-fA-F0-9]{64}$`)
)

type antigravitySemver struct {
	major, minor, patch int
}

func parseAntigravitySemver(raw string) (antigravitySemver, bool) {
	m := antigravitySemverRE.FindStringSubmatch(raw)
	if len(m) != 4 {
		return antigravitySemver{}, false
	}
	major, err1 := strconv.Atoi(m[1])
	minor, err2 := strconv.Atoi(m[2])
	patch, err3 := strconv.Atoi(m[3])
	if err1 != nil || err2 != nil || err3 != nil {
		return antigravitySemver{}, false
	}
	return antigravitySemver{major: major, minor: minor, patch: patch}, true
}

func compareAntigravitySemver(a, b antigravitySemver) int {
	if c := cmp.Compare(a.major, b.major); c != 0 {
		return c
	}
	if c := cmp.Compare(a.minor, b.minor); c != 0 {
		return c
	}
	return cmp.Compare(a.patch, b.patch)
}

type antigravityRelease struct {
	Version string
	URL     string
	SHA256  string
}

type antigravityInstallRecord struct {
	Version         string `json:"version"`
	SHA256          string `json:"sha256"`
	ArchiveBytes    int64  `json:"archiveBytes"`
	ExecutableBytes int64  `json:"executableBytes"`
	HarnessBytes    int64  `json:"harnessBytes"`
}

func antigravityTarget(goos, goarch string) (registryKey, osFolder, archLabel string, ok bool) {
	switch goos + "-" + goarch {
	case "darwin-arm64":
		return "darwin-aarch64", "macos", "arm64", true
	case "darwin-amd64":
		return "darwin-x86_64", "macos", "x86_64", true
	case "linux-amd64":
		return "linux-x86_64", "linux", "x86_64", true
	case "linux-arm64":
		return "linux-aarch64", "linux", "arm64", true
	case "windows-amd64":
		return "windows-x86_64", "windows", "x86_64", true
	case "windows-arm64":
		return "windows-aarch64", "windows", "arm64", true
	default:
		return "", "", "", false
	}
}

func parseAntigravityRelease(data []byte, goos, goarch string) (antigravityRelease, error) {
	registryKey, osFolder, archLabel, ok := antigravityTarget(goos, goarch)
	if !ok {
		return antigravityRelease{}, errors.New("No managed Antigravity runtime is available for this platform")
	}
	var registry struct {
		Agents []struct {
			ID           string `json:"id"`
			Version      string `json:"version"`
			Distribution struct {
				Binary map[string]struct {
					Archive string `json:"archive"`
					SHA256  string `json:"sha256"`
				} `json:"binary"`
			} `json:"distribution"`
		} `json:"agents"`
	}
	if err := json.Unmarshal(data, &registry); err != nil {
		return antigravityRelease{}, fmt.Errorf("Parse Antigravity release registry: %w", err)
	}
	for _, agent := range registry.Agents {
		if agent.ID != antigravityRegistryAgentID {
			continue
		}
		if _, ok := parseAntigravitySemver(agent.Version); !ok {
			return antigravityRelease{}, errors.New("Antigravity release registry returned an invalid version")
		}
		entry, ok := agent.Distribution.Binary[registryKey]
		if !ok {
			return antigravityRelease{}, errors.New("No managed Antigravity runtime is available for this platform")
		}
		if !antigravitySHA256RE.MatchString(entry.SHA256) {
			return antigravityRelease{}, errors.New("Antigravity release registry returned an invalid SHA-256 digest")
		}
		expectedURL := fmt.Sprintf("%s%s/agy-acp-server-%s-%s-%s.zip",
			antigravityReleaseURLPrefix, osFolder, agent.Version, goos, archLabel)
		if entry.Archive != expectedURL {
			return antigravityRelease{}, errors.New("Antigravity release registry returned an untrusted download URL")
		}
		return antigravityRelease{
			Version: agent.Version,
			URL:     entry.Archive,
			SHA256:  strings.ToLower(entry.SHA256),
		}, nil
	}
	return antigravityRelease{}, errors.New("Antigravity release was not found in the official ACP registry")
}

func fetchAntigravityRelease(ctx context.Context, registryURL, goos, goarch string, env map[string]string) (antigravityRelease, error) {
	if _, _, _, ok := antigravityTarget(goos, goarch); !ok {
		return antigravityRelease{}, errors.New("No managed Antigravity runtime is available for this platform")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, registryURL, nil)
	if err != nil {
		return antigravityRelease{}, err
	}
	req.Header.Set("Accept", "application/json")
	response, err := httpClientForEnv(env).Do(req)
	if err != nil {
		return antigravityRelease{}, fmt.Errorf("Check Antigravity release: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return antigravityRelease{}, fmt.Errorf("Check Antigravity release: HTTP %d", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxAntigravityRegistryBytes+1))
	if err != nil {
		return antigravityRelease{}, fmt.Errorf("Read Antigravity release registry: %w", err)
	}
	if int64(len(data)) > maxAntigravityRegistryBytes {
		return antigravityRelease{}, errors.New("Antigravity release registry response is too large")
	}
	return parseAntigravityRelease(data, goos, goarch)
}

// InstallAntigravity resolves the latest official antigravity-acp release from
// the ACP registry and installs it atomically if not already up to date.
// Returns (activeVersion, updated, err).
func InstallAntigravity(ctx context.Context, config model.Provider) (string, bool, error) {
	release, err := fetchAntigravityRelease(ctx, antigravityRegistryURL, runtime.GOOS, runtime.GOARCH, config.Env)
	if err != nil {
		return "", false, err
	}
	return installAntigravity(ctx, release, config.Env)
}

func isRegularExecutable(path string, exactSize int64) bool {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
		return false
	}
	if exactSize > 0 && info.Size() != exactSize {
		return false
	}
	return runtime.GOOS == "windows" || info.Mode()&0111 != 0
}

func readAntigravityInstallRecord(dir string) (antigravityInstallRecord, bool, error) {
	file, err := os.Open(filepath.Join(dir, antigravityInstallRecordFile))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return antigravityInstallRecord{}, false, nil
		}
		return antigravityInstallRecord{}, false, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxAntigravityInstallRecordBytes+1))
	if err != nil || int64(len(data)) > maxAntigravityInstallRecordBytes {
		return antigravityInstallRecord{}, true, errors.New("invalid install record")
	}
	var rec antigravityInstallRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		return antigravityInstallRecord{}, true, err
	}
	return rec, true, nil
}

func antigravityInstalled(dir string, release antigravityRelease) bool {
	rec, exists, err := readAntigravityInstallRecord(dir)
	if err != nil || !exists {
		return false
	}
	if rec.Version != release.Version || !strings.EqualFold(rec.SHA256, release.SHA256) || rec.ExecutableBytes <= 0 || rec.HarnessBytes <= 0 {
		return false
	}
	name, harness := antigravityNames()
	return isRegularExecutable(filepath.Join(dir, name), rec.ExecutableBytes) &&
		isRegularExecutable(filepath.Join(dir, harness), rec.HarnessBytes)
}

func antigravityDirReady(dir string) bool {
	version := filepath.Base(dir)
	if _, ok := parseAntigravitySemver(version); !ok {
		return false
	}
	name, harness := antigravityNames()
	rec, exists, err := readAntigravityInstallRecord(dir)
	if err != nil {
		return false
	}
	if exists {
		if rec.Version != version || !antigravitySHA256RE.MatchString(rec.SHA256) || rec.ExecutableBytes <= 0 || rec.HarnessBytes <= 0 {
			return false
		}
		return isRegularExecutable(filepath.Join(dir, name), rec.ExecutableBytes) &&
			isRegularExecutable(filepath.Join(dir, harness), rec.HarnessBytes)
	}
	// Legacy installs created before .install-complete.json were published
	// atomically after full SHA-256 and exact-size verification; keep working
	// seamlessly without forcing an upgrade.
	return isRegularExecutable(filepath.Join(dir, name), 0) &&
		isRegularExecutable(filepath.Join(dir, harness), 0)
}

func findInstalledAntigravity(root string) (execPath, version string, ok bool) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", "", false
	}
	type candidate struct {
		name string
		ver  antigravitySemver
	}
	var versions []candidate
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if ver, valid := parseAntigravitySemver(entry.Name()); valid {
			versions = append(versions, candidate{name: entry.Name(), ver: ver})
		}
	}
	slices.SortFunc(versions, func(a, b candidate) int {
		return compareAntigravitySemver(b.ver, a.ver)
	})
	name, _ := antigravityNames()
	for _, c := range versions {
		dir := filepath.Join(root, c.name)
		if antigravityDirReady(dir) {
			return filepath.Join(dir, name), c.name, true
		}
	}
	return "", "", false
}

func installAntigravity(ctx context.Context, release antigravityRelease, env map[string]string) (string, bool, error) {
	targetVer, ok := parseAntigravitySemver(release.Version)
	if !ok {
		return "", false, errors.New("Invalid Antigravity release version")
	}
	release.SHA256 = strings.ToLower(strings.TrimSpace(release.SHA256))
	if !antigravitySHA256RE.MatchString(release.SHA256) {
		return "", false, errors.New("Invalid Antigravity SHA-256 digest")
	}
	root, err := antigravityToolsDir(ctx)
	if err != nil {
		return "", false, err
	}
	if _, existingVer, found := findInstalledAntigravity(root); found {
		if parsed, ok := parseAntigravitySemver(existingVer); ok && compareAntigravitySemver(parsed, targetVer) > 0 {
			return existingVer, false, nil
		}
	}
	dir := filepath.Join(root, release.Version)
	if antigravityInstalled(dir, release) {
		return release.Version, false, nil
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", false, err
	}
	stage, err := os.MkdirTemp(root, ".install-")
	if err != nil {
		return "", false, err
	}
	defer os.RemoveAll(stage)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, release.URL, nil)
	if err != nil {
		return "", false, err
	}
	response, err := httpClientForEnv(env).Do(req)
	if err != nil {
		return "", false, fmt.Errorf("Download Antigravity: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", false, fmt.Errorf("Download Antigravity: HTTP %d", response.StatusCode)
	}
	archive := filepath.Join(stage, "runtime.zip")
	out, err := os.OpenFile(archive, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", false, err
	}
	digest := sha256.New()
	size, copyErr := io.Copy(io.MultiWriter(out, digest), io.LimitReader(response.Body, maxAntigravityArchiveBytes+1))
	if err := errors.Join(copyErr, out.Close()); err != nil {
		return "", false, err
	}
	if size == 0 || size > maxAntigravityArchiveBytes || hex.EncodeToString(digest.Sum(nil)) != release.SHA256 {
		return "", false, errors.New("Antigravity download failed size or SHA-256 verification")
	}
	execBytes, harnessBytes, err := extractAntigravity(ctx, archive, stage, maxAntigravityBinaryBytes)
	if err != nil {
		return "", false, err
	}
	if err := os.Remove(archive); err != nil {
		return "", false, err
	}
	recordBytes, err := json.Marshal(antigravityInstallRecord{
		Version:         release.Version,
		SHA256:          release.SHA256,
		ArchiveBytes:    size,
		ExecutableBytes: execBytes,
		HarnessBytes:    harnessBytes,
	})
	if err != nil {
		return "", false, err
	}
	if err := os.WriteFile(filepath.Join(stage, antigravityInstallRecordFile), recordBytes, 0600); err != nil {
		return "", false, err
	}
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	if _, err := os.Lstat(dir); err == nil {
		backup := stage + "-incomplete"
		if err := os.Rename(dir, backup); err != nil {
			return "", false, err
		}
		if err := os.Rename(stage, dir); err != nil {
			_ = os.Rename(backup, dir)
			return "", false, err
		}
		return release.Version, true, os.RemoveAll(backup)
	}
	return release.Version, true, os.Rename(stage, dir)
}

func extractAntigravity(ctx context.Context, archive, dir string, maxBytes int64) (execBytes, harnessBytes int64, err error) {
	z, err := zip.OpenReader(archive)
	if err != nil {
		return 0, 0, err
	}
	defer z.Close()
	name, harness := antigravityNames()
	wanted := map[string]bool{name: true, harness: true}
	sizes := map[string]int64{}
	for _, file := range z.File {
		// Extract only the two expected flat regular files, never archive paths or links.
		if !wanted[file.Name] {
			continue
		}
		if !file.Mode().IsRegular() || file.UncompressedSize64 == 0 || file.UncompressedSize64 > uint64(maxBytes) {
			return 0, 0, errors.New("Antigravity archive contains an invalid executable")
		}
		if err := ctx.Err(); err != nil {
			return 0, 0, err
		}
		input, err := file.Open()
		if err != nil {
			return 0, 0, err
		}
		output, err := os.OpenFile(filepath.Join(dir, file.Name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
		if err != nil {
			input.Close()
			return 0, 0, err
		}
		n, copyErr := io.Copy(output, io.LimitReader(input, maxBytes+1))
		err = errors.Join(copyErr, input.Close(), output.Close())
		if err != nil {
			return 0, 0, err
		}
		if n <= 0 || n > maxBytes || uint64(n) != file.UncompressedSize64 {
			return 0, 0, errors.New("Antigravity executable has an invalid size")
		}
		sizes[file.Name] = n
		delete(wanted, file.Name)
	}
	if len(wanted) != 0 {
		return 0, 0, errors.New("Antigravity archive is missing its ACP executable or harness")
	}
	return sizes[name], sizes[harness], nil
}
