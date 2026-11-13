//go:build e2e

package e2e

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
)

// snapshotDir is GoReleaser's dist folder, set by .goreleaser.yaml.
const snapshotDir = "../bin/dist"

var (
	snapshotOnce    sync.Once
	snapshotVersion string
	snapshotErr     error
)

// snapshot runs the release config once without publishing, and returns its version.
func snapshot(t *testing.T) string {
	t.Helper()
	snapshotOnce.Do(func() {
		cmd := exec.Command("goreleaser", "release", "--snapshot", "--clean")
		cmd.Dir = ".."
		out, err := cmd.CombinedOutput()
		if err != nil {
			snapshotErr = err
			t.Logf("goreleaser:\n%s", out)
			return
		}
		var meta struct {
			Version string `json:"version"`
		}
		data, err := os.ReadFile(filepath.Join(snapshotDir, "metadata.json"))
		if err == nil {
			err = json.Unmarshal(data, &meta)
		}
		snapshotVersion, snapshotErr = meta.Version, err
	})
	if snapshotErr != nil {
		t.Fatalf("snapshot build: %v", snapshotErr)
	}
	return snapshotVersion
}

// releaseArchives are the archive names the release must produce (AC-RELEASE-1).
var releaseArchives = []string{
	"touchstone_darwin_amd64.tar.gz",
	"touchstone_darwin_arm64.tar.gz",
	"touchstone_linux_amd64.tar.gz",
	"touchstone_linux_arm64.tar.gz",
}

// AC-RELEASE-1: a snapshot build produces exactly the four archives and checksums.txt.
func TestReleaseAssets(t *testing.T) {
	snapshot(t)
	var got []string
	for _, pattern := range []string{"*.tar.gz", "*.txt", "*.zip"} {
		m, _ := filepath.Glob(filepath.Join(snapshotDir, pattern))
		for _, f := range m {
			got = append(got, filepath.Base(f))
		}
	}
	want := append(slices.Clone(releaseArchives), "checksums.txt")
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("assets = %v, want %v", got, want)
	}
}

// AC-RELEASE-2: checksums.txt holds the correct SHA-256 of each archive.
func TestReleaseChecksums(t *testing.T) {
	snapshot(t)
	sums := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(readFile(t, filepath.Join(snapshotDir, "checksums.txt"))), "\n") {
		sum, name, _ := strings.Cut(line, "  ")
		sums[name] = sum
	}
	for _, name := range releaseArchives {
		data, err := os.ReadFile(filepath.Join(snapshotDir, name))
		if err != nil {
			t.Fatal(err)
		}
		h := sha256.Sum256(data)
		if sums[name] != hex.EncodeToString(h[:]) {
			t.Errorf("%s: checksum %q, want %q", name, sums[name], hex.EncodeToString(h[:]))
		}
	}
}

// AC-RELEASE-3: each archive holds touchstone, LICENSE, and README.md.
func TestReleaseArchiveContents(t *testing.T) {
	snapshot(t)
	for _, name := range releaseArchives {
		got := archiveFiles(t, filepath.Join(snapshotDir, name), "")
		slices.Sort(got)
		if want := []string{"LICENSE", "README.md", "touchstone"}; !slices.Equal(got, want) {
			t.Errorf("%s holds %v, want %v", name, got, want)
		}
	}
}

// AC-RELEASE-4: the snapshot binary for the host prints its version and exits 0.
func TestReleaseVersion(t *testing.T) {
	version := snapshot(t)
	dir := t.TempDir()
	archiveFiles(t, filepath.Join(snapshotDir, "touchstone_"+runtime.GOOS+"_"+runtime.GOARCH+".tar.gz"), dir)
	r := touchstoneBinary(t, filepath.Join(dir, "touchstone"), "--version")
	wantCode(t, r, 0)
	if want := "touchstone " + version + "\n"; r.stdout != want {
		t.Errorf("stdout = %q, want %q", r.stdout, want)
	}
}

// AC-RELEASE-5: a build from source prints touchstone dev.
func TestSourceBuildVersion(t *testing.T) {
	r := touchstoneBinary(t, binary, "--version")
	wantCode(t, r, 0)
	if r.stdout != "touchstone dev\n" {
		t.Errorf("stdout = %q, want %q", r.stdout, "touchstone dev\n")
	}
}

// archiveFiles lists the files in a .tar.gz, and extracts them into dir unless it is empty.
func archiveFiles(t *testing.T, path, dir string) []string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	var names []string
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return names
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, h.Name)
		if dir != "" {
			writeFile(t, filepath.Join(dir, h.Name), string(must(io.ReadAll(tr))), h.FileInfo().Mode().Perm())
		}
	}
}

// touchstoneBinary runs one touchstone binary with args and an empty env.
func touchstoneBinary(t *testing.T, bin string, args ...string) result {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Dir, cmd.Env = t.TempDir(), []string{}
	return runCmd(t, cmd)
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}
