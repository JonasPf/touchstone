//go:build e2e

package e2e

import (
	"encoding/json"
	"html"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// siteDir is the output of mise run site:build, which mise run e2e runs first.
const siteDir = "../bin/site"

// guides are the guide pages, relative to the site root.
var guides = []string{"docs/getting-started.html", "docs/authentication.html", "docs/writing-cases.html", "docs/mcp-servers.html", "docs/ci.html", "docs/skill.html"}

// sitePages returns every HTML page of the built site, as slash paths relative to its root.
func sitePages(t *testing.T) map[string]string {
	t.Helper()
	pages := map[string]string{}
	err := filepath.WalkDir(siteDir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(p, ".html") {
			rel, _ := filepath.Rel(siteDir, p)
			pages[filepath.ToSlash(rel)] = readFile(t, p)
		}
		return err
	})
	if err != nil {
		t.Fatalf("site not built (run mise run site:build): %v", err)
	}
	return pages
}

// AC-SITE-1: the landing page, the six guides, and the spec's index are at their paths.
func TestSitePages(t *testing.T) {
	pages := sitePages(t)
	for _, p := range append([]string{"index.html", "spec/index.html"}, guides...) {
		if _, ok := pages[p]; !ok {
			t.Errorf("%s is missing from the built site", p)
		}
	}
}

var (
	linkAttr = regexp.MustCompile(`\b(?:href|src)="([^"]*)"`)
	idAttr   = regexp.MustCompile(`\bid="([^"]+)"`)
)

// AC-SITE-2: every link from one site page to another resolves. Links must be relative,
// since GitHub Pages serves the site under /touchstone/.
func TestSiteLinks(t *testing.T) {
	pages := sitePages(t)
	ids := map[string][]string{}
	for p, body := range pages {
		for _, m := range idAttr.FindAllStringSubmatch(body, -1) {
			ids[p] = append(ids[p], m[1])
		}
	}
	for p, body := range pages {
		for _, m := range linkAttr.FindAllStringSubmatch(body, -1) {
			link := html.UnescapeString(m[1])
			if link == "" || link == "#" || regexp.MustCompile(`^[a-z]+:`).MatchString(link) {
				continue // external (https:, mailto:, ...) or a placeholder
			}
			if strings.HasPrefix(link, "/") {
				t.Errorf("%s: link %q is not relative", p, link)
				continue
			}
			target, frag, _ := strings.Cut(link, "#")
			resolved := p
			if target != "" {
				resolved = path.Join(path.Dir(p), target)
				if strings.HasSuffix(target, "/") {
					resolved = path.Join(resolved, "index.html")
				}
			}
			if strings.HasPrefix(resolved, "..") {
				t.Errorf("%s: link %q leaves the site", p, link)
				continue
			}
			if _, err := os.Stat(filepath.Join(siteDir, filepath.FromSlash(resolved))); err != nil {
				t.Errorf("%s: link %q: %s does not exist", p, link, resolved)
				continue
			}
			if frag != "" && strings.HasSuffix(resolved, ".html") && !slices.Contains(ids[resolved], frag) {
				t.Errorf("%s: link %q: %s has no id %q", p, link, resolved, frag)
			}
		}
	}
}

var installLine = regexp.MustCompile(`releases/latest/download/([A-Za-z0-9_.-]+)`)

// AC-SITE-3: every install line names an archive the snapshot build produces. The landing
// page and Getting started each show the line for every archive.
func TestSiteInstallLines(t *testing.T) {
	snapshot(t)
	pages := sitePages(t)
	for p, body := range pages {
		for _, m := range installLine.FindAllStringSubmatch(body, -1) {
			if _, err := os.Stat(filepath.Join(snapshotDir, m[1])); err != nil {
				t.Errorf("%s: install line names %s, which the release build does not produce", p, m[1])
			}
		}
	}
	for _, p := range []string{"index.html", "docs/getting-started.html"} {
		for _, name := range releaseArchives {
			if !strings.Contains(pages[p], "releases/latest/download/"+name) {
				t.Errorf("%s has no install line for %s", p, name)
			}
		}
	}
}

// AC-SITE-9: Getting started has Prerequisites before the install step, and links to the
// Authentication guide and the touchstone skill guide.
func TestSiteGettingStarted(t *testing.T) {
	body := sitePages(t)["docs/getting-started.html"]
	pre, inst := strings.Index(body, `<h2 id="prerequisites">`), strings.Index(body, `<h2 id="install">`)
	if pre < 0 || inst < 0 || pre > inst {
		t.Errorf("Getting started needs a Prerequisites section before Install (at %d and %d)", pre, inst)
	}
	for _, l := range []string{`href="authentication.html`, `href="skill.html`} {
		if !strings.Contains(body, l) {
			t.Errorf("Getting started does not link to %s", l)
		}
	}
}

// AC-SITE-10: the CI guide verifies the archive against checksums.txt of the same release
// before extracting it, and never pipes a download into tar.
func TestSiteCIVerifiesChecksum(t *testing.T) {
	snapshot(t)
	body := html.UnescapeString(sitePages(t)["docs/ci.html"])
	if _, err := os.Stat(filepath.Join(snapshotDir, "checksums.txt")); err != nil {
		t.Fatalf("the release build has no checksums.txt: %v", err)
	}
	for _, want := range []string{"checksums.txt", "sha256sum --check"} {
		if !strings.Contains(body, want) {
			t.Errorf("ci.html does not contain %q", want)
		}
	}
	if regexp.MustCompile(`curl[^\n]*\|[^\n]*tar`).MatchString(body) {
		t.Error("ci.html pipes a download into tar, which skips the checksum")
	}
	if i, j := strings.Index(body, "sha256sum --check"), strings.Index(body, "tar -xzf"); j >= 0 && i > j {
		t.Error("ci.html extracts the archive before it verifies it")
	}
	archive := regexp.MustCompile(`touchstone_linux_amd64\.tar\.gz`)
	if !archive.MatchString(body) {
		t.Error("ci.html does not name the linux_amd64 archive")
	}
}

var sectionHeading = regexp.MustCompile(`(?s)<h[23]\b.*?</h[23]>`)

// AC-SITE-12: every section heading in a guide links to itself, by an id unique on the page.
func TestSiteHeadingAnchors(t *testing.T) {
	pages := sitePages(t)
	anchored := regexp.MustCompile(`^<h[23] id="([^"]+)"><a href="#([^"]+)">[^<]`)
	for _, p := range guides {
		headings := sectionHeading.FindAllString(pages[p], -1)
		if len(headings) == 0 {
			t.Errorf("%s has no section headings", p)
		}
		for _, h := range headings {
			m := anchored.FindStringSubmatch(h)
			if m == nil || m[1] != m[2] {
				t.Errorf("%s: %s does not link to its own id", p, h)
			} else if n := strings.Count(pages[p], `id="`+m[1]+`"`); n != 1 {
				t.Errorf("%s: id %q is used %d times", p, m[1], n)
			}
		}
	}
}

var githubURL = regexp.MustCompile(`(?:https://)?github\.com/[^\s"'<>]*`)

// AC-SITE-11: every GitHub link and download URL names the repo, not a placeholder.
func TestSiteGitHubRepo(t *testing.T) {
	const repo = "github.com/JonasPf/touchstone"
	for p, body := range sitePages(t) {
		for _, u := range githubURL.FindAllString(html.UnescapeString(body), -1) {
			rest, ok := strings.CutPrefix(strings.TrimPrefix(u, "https://"), repo)
			if !ok || (rest != "" && rest[0] != '/') {
				t.Errorf("%s: %q does not name %s", p, u, repo)
			}
		}
	}
}

// suiteExample marks a touchstone.yaml example on the site: <pre class="suite">.
var suiteExample = regexp.MustCompile(`(?s)<pre class="suite">(.*?)</pre>`)

// AC-SITE-4: every touchstone.yaml example passes touchstone validate once the folders it
// names exist. A skill folder gets a SKILL.md named after the folder.
func TestSiteSuiteExamples(t *testing.T) {
	n := 0
	for p, body := range sitePages(t) {
		if strings.HasPrefix(p, "spec/") {
			continue // the spec's examples are part of the spec, not the website
		}
		for _, m := range suiteExample.FindAllStringSubmatch(body, -1) {
			n++
			yml := html.UnescapeString(regexp.MustCompile(`<[^>]+>`).ReplaceAllString(m[1], ""))
			dir := t.TempDir()
			writeFile(t, filepath.Join(dir, "touchstone.yaml"), yml, 0o644)
			var s struct {
				Skills     []string `yaml:"skills"`
				Dockerfile string   `yaml:"dockerfile"`
				Cases      []struct {
					Workspace string `yaml:"workspace"`
				} `yaml:"cases"`
			}
			if err := yaml.Unmarshal([]byte(yml), &s); err != nil {
				t.Errorf("%s: example is not YAML: %v\n%s", p, err, yml)
				continue
			}
			for _, sk := range s.Skills {
				writeFile(t, filepath.Join(dir, sk, "SKILL.md"), "---\nname: "+filepath.Base(sk)+"\ndescription: Example skill.\n---\n", 0o644)
			}
			for _, c := range s.Cases {
				if c.Workspace != "" {
					writeFile(t, filepath.Join(dir, c.Workspace, ".keep"), "", 0o644)
				}
			}
			if s.Dockerfile != "" {
				writeFile(t, filepath.Join(dir, s.Dockerfile), "ARG BASE\nFROM $BASE\n", 0o644)
			}
			if r := touchstone(t, dir, env(t, ""), "validate"); r.code != 0 {
				t.Errorf("%s: example fails validation:\n%s\n%s", p, yml, r.stderr)
			}
		}
	}
	if n < 3 {
		t.Errorf("found %d suite examples, want the landing page's and the guides' (at least 3)", n)
	}
}

// AC-SITE-5, AC-SITE-6: Playwright opens every page from a local server under /touchstone/,
// as GitHub Pages serves it (see playwright/site.spec.mjs).
func TestSiteInBrowser(t *testing.T) {
	pages := sitePages(t)
	var all []string
	for p := range pages {
		all = append(all, p)
	}
	slices.Sort(all)
	srv := httptest.NewServer(http.StripPrefix("/touchstone", http.FileServer(http.Dir(siteDir))))
	defer srv.Close()
	list, _ := json.Marshal(all)
	narrow, _ := json.Marshal(append([]string{"index.html"}, guides...))
	cmd := exec.Command("npx", "playwright", "test", "--config", "playwright.config.mjs", "site.spec.mjs")
	cmd.Dir = "playwright"
	cmd.Env = append(os.Environ(), "SITE_URL="+srv.URL+"/touchstone/", "SITE_PAGES="+string(list), "SITE_NARROW_PAGES="+string(narrow))
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatalf("playwright: %v", err)
	}
}
