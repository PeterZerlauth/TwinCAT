// Package packaging_test guards the release and packaging
// contracts: the workflows, the Inno Setup installer, the
// AUR PKGBUILD and the service units must agree with each
// other and with the CLI flags the router implements.
package packaging

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// repoFile reads a repository file (paths relative to
// the repo root) and fails the test when it is missing.
func repoFile(t *testing.T, rel ...string) string {
	t.Helper()
	path := filepath.Join(append([]string{".."}, rel...)...)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

// repoExists reports whether a repo-root-relative path
// exists on disk.
func repoExists(rel ...string) bool {
	path := filepath.Join(append([]string{".."}, rel...)...)
	_, err := os.Stat(path)
	return err == nil
}

// TestReleaseWorkflowStructure: release.yml keeps its
// manual-trigger gate, the CI gate, the installer job and
// the checksummed GitHub release step.
func TestReleaseWorkflowStructure(t *testing.T) {
	wf := repoFile(t, ".github", "workflows", "release.yml")
	for _, want := range []string{
		"workflow_dispatch:",
		"required: true",
		"uses: ./.github/workflows/ci.yml",
		"windows-installer:",
		"release:",
		"needs: ci",
		"needs: [ci, windows-installer]",
		"runs-on: windows-latest",
		"ref: ${{ inputs.tag }}",
		"linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64",
		"sha256sum TwinCAT-* ads-router-setup-* > SHA256SUMS.txt",
		`gh release create "$TAG" dist/*`,
	} {
		if !strings.Contains(wf, want) {
			t.Errorf("release.yml missing %q", want)
		}
	}
	// The installer artifact name must appear in both the
	// upload step (windows-installer job) and the download
	// step (release job).
	if n := strings.Count(wf, "name: windows-installer"); n < 2 {
		t.Errorf("artifact 'windows-installer' used %d times, want >= 2", n)
	}
}

// TestCIWorkflowTriggers: ci.yml answers pull requests,
// manual runs and the release pipeline, and cancels
// superseded runs of the same ref.
func TestCIWorkflowTriggers(t *testing.T) {
	ci := repoFile(t, ".github", "workflows", "ci.yml")
	for _, want := range []string{
		"pull_request:",
		"workflow_dispatch:",
		"workflow_call:",
		"concurrency:",
		"cancel-in-progress: true",
	} {
		if !strings.Contains(ci, want) {
			t.Errorf("ci.yml missing %q", want)
		}
	}
}

// TestInstallerScriptContract: the Inno Setup script's
// output name, binary and service flags line up with the
// release workflow and the router CLI.
func TestInstallerScriptContract(t *testing.T) {
	iss := repoFile(t, "packaging", "windows", "ads-router.iss")
	wf := repoFile(t, ".github", "workflows", "release.yml")

	// OutputBaseFilename feeds the artifact the workflow
	// downloads and the SHA256SUMS glob covers.
	base := ""
	for _, line := range strings.Split(iss, "\n") {
		if v, ok := strings.CutPrefix(line, "OutputBaseFilename="); ok {
			base = strings.TrimSpace(v)
		}
	}
	if base == "" {
		t.Fatal("iss has no OutputBaseFilename")
	}
	// The workflow renames base.exe to the artifact file
	// and the checksum glob covers base-* assets.
	for _, want := range []string{
		base + ".exe",
		base + "-*",
	} {
		if !strings.Contains(wf, want) {
			t.Errorf("release.yml does not reference installer output %q", want)
		}
	}
	for _, want := range []string{
		`#define MyAppExeName "ads-router.exe"`,
		"AppVersion={#MyAppVersion}",
		"PrivilegesRequired=admin",
		`'-install'`,
		`'-start'`,
		`'-stop'`,
		`'-uninstall'`,
		`Source: "..\config.json"`,
		`Source: "..\..\LICENSE"`,
	} {
		if !strings.Contains(iss, want) {
			t.Errorf("ads-router.iss missing %q", want)
		}
	}
}

// TestPKGBUILDContract: the AUR package tracks main, its
// pkgver mirrors the VERSION file (dashes stripped, as
// pkgver() does) and every file it installs exists.
func TestPKGBUILDContract(t *testing.T) {
	pkg := repoFile(t, "packaging", "aur", "PKGBUILD")
	version := strings.TrimSpace(repoFile(t, "VERSION"))

	wantVer := strings.ReplaceAll(version, "-", "")
	if !strings.Contains(pkg, "pkgver="+wantVer+"\n") {
		t.Errorf("PKGBUILD pkgver missing %q (VERSION %q without dashes)", wantVer, version)
	}
	if !strings.Contains(pkg, "tr -d '-' < VERSION") {
		t.Error("PKGBUILD pkgver() does not derive from the VERSION file")
	}
	if !strings.Contains(pkg, `source=("git+$url.git#branch=main")`) {
		t.Error("PKGBUILD does not track the main branch")
	}
	if !strings.Contains(pkg, "url='https://github.com/PeterZerlauth/TwinCAT'") {
		t.Error("PKGBUILD url does not point at the repo")
	}
	for _, rel := range [][]string{
		{"packaging", "config.json"},
		{"packaging", "systemd", "ads-router.service"},
		{"LICENSE"},
	} {
		if !repoExists(rel...) {
			t.Errorf("PKGBUILD installs missing file %v", rel)
		}
	}
	// The unit's ExecStart paths must match the files the
	// package installs.
	unit := repoFile(t, "packaging", "systemd", "ads-router.service")
	for _, want := range []string{
		"/usr/bin/ads-router",
		"/etc/ads-router/config.json",
	} {
		if !strings.Contains(unit, want) {
			t.Errorf("systemd unit missing %q", want)
		}
		if !strings.Contains(pkg, want) {
			t.Errorf("PKGBUILD does not install to %q", want)
		}
	}
}

// TestServiceUnitFiles: the systemd user unit and the
// launchd agent carry the sections and restart behaviour
// the router needs.
func TestServiceUnitFiles(t *testing.T) {
	unit := repoFile(t, "packaging", "systemd", "ads-router.service")
	for _, want := range []string{
		"[Unit]",
		"[Service]",
		"[Install]",
		"Type=simple",
		"ExecStart=/usr/bin/ads-router -config /etc/ads-router/config.json",
		"Restart=on-failure",
		"WantedBy=default.target",
	} {
		if !strings.Contains(unit, want) {
			t.Errorf("ads-router.service missing %q", want)
		}
	}

	plist := repoFile(t, "packaging", "launchd", "com.peterzerlauth.ads-router.plist")
	for _, want := range []string{
		"com.peterzerlauth.ads-router",
		"/usr/local/bin/ads-router",
		"<key>RunAtLoad</key>",
		"<key>KeepAlive</key>",
	} {
		if !strings.Contains(plist, want) {
			t.Errorf("launchd plist missing %q", want)
		}
	}
}

// TestPackagingReadme: the packaging README points at
// every artifact the directory ships.
func TestPackagingReadme(t *testing.T) {
	readme := repoFile(t, "packaging", "README.md")
	for _, want := range []string{
		"ads-router.iss",
		"PKGBUILD",
		"ads-router.service",
		"com.peterzerlauth.ads-router.plist",
		"packaging.yml",
	} {
		if !strings.Contains(readme, want) {
			t.Errorf("packaging/README.md missing %q", want)
		}
	}
}

// TestPackagingWorkflowStructure: packaging.yml stays a
// manual, build-and-validate-only pipeline: all five package
// jobs present, artifacts uploaded, nothing published.
func TestPackagingWorkflowStructure(t *testing.T) {
	wf := repoFile(t, ".github", "workflows", "packaging.yml")
	for _, want := range []string{
		"name: Packaging test",
		"workflow_dispatch:",
		"permissions:",
		"contents: read",
		"deb:",
		"rpm:",
		"pacman:",
		"winget:",
		"macos:",
		"runs-on: ubuntu-latest",
		"runs-on: windows-latest",
		"runs-on: macos-latest",
		"fpm -s dir -t deb",
		"fpm -s dir -t rpm",
		"lintian",
		"dpkg -i",
		"rpm -ivh",
		"archlinux:latest",
		"packaging/ci/pacman-test.sh",
		`source=("TwinCAT.tar.gz")`,
		"PeterZerlauth.AdsRouter",
		"ManifestVersion: 1.28.0",
		"InstallerType: inno",
		"plutil -lint",
		// fpm needs both changelogs (it renames the Debian
		// one otherwise); overrides cover Go's static binary.
		"--deb-changelog debian-changelog",
		"--deb-upstream-changelog upstream-changelog",
		"usr/share/lintian/overrides",
		"statically-linked-binary",
		"--config-files /etc/ads-router/config.json",
		"48495545+PeterZerlauth@users.noreply.github.com",
		"ads-router-deb",
		"ads-router-rpm",
		"ads-router-pacman",
		"ads-router-winget",
		"ads-router-macos",
	} {
		if !strings.Contains(wf, want) {
			t.Errorf("packaging.yml missing %q", want)
		}
	}
	// The test pipeline must never publish: no release
	// creation, no AUR/winget pushes.
	if strings.Contains(wf, "gh release create") {
		t.Error("packaging.yml must not create GitHub releases")
	}
}

// TestPacmanTestScript: the Arch build script builds with
// makepkg, lints with namcap and smoke-installs the result.
func TestPacmanTestScript(t *testing.T) {
	script := repoFile(t, "packaging", "ci", "pacman-test.sh")
	for _, want := range []string{
		"makepkg --noconfirm",
		"namcap ads-router-",
		"pacman -U --noconfirm",
		"ads-router -h",
		"pacman -Q ads-router",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("pacman-test.sh missing %q", want)
		}
	}
}
