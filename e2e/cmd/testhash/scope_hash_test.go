package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var sampleRepository = map[string]string{
	"go.mod":                       "module example\n",
	"go.sum":                       "",
	"Makefile":                     "test:\n",
	"README.md":                    "readme\n",
	"LICENSE":                      "license\n",
	"docs/PRD.md":                  "prd\n",
	"cmd/sag/main.go":              "package main\n",
	"internal/core/core.go":        "package core\n",
	"internal/core/core_test.go":   "package core\n",
	"internal/core/testdata/a.txt": "a\n",
	"internal/assets/SKILL.md":     "skill\n",
	"deploy/Containerfile":         "FROM scratch\n",
	"deploy/embed.go":              "package deploy\n",
	"deploy/pins":                  "pins\n",
	"e2e/suite_test.go":            "package e2e\n",
	".github/workflows/ci.yml":     "name: ci\n",
	".github/workflows/image.yml":  "name: image\n",
}

func writeFile(t *testing.T, root, name, content string) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func newRepository(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range sampleRepository {
		writeFile(t, root, name, content)
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	return root
}

func scopeHashes(t *testing.T, root string) map[string]string {
	t.Helper()
	hashes := map[string]string{}
	for _, s := range scopes {
		h, err := hashScope(root, s)
		if err != nil {
			t.Fatalf("hash %s: %v", s.name, err)
		}
		hashes[s.name] = h
	}
	return hashes
}

func assertScopeChanges(t *testing.T, before, after map[string]string, changed []string) {
	t.Helper()
	for _, s := range scopes {
		want := slices.Contains(changed, s.name)
		got := before[s.name] != after[s.name]
		if got != want {
			t.Errorf("scope %s: hash changed=%v, want %v", s.name, got, want)
		}
	}
}

func TestEditChangesOnlyAffectedScopes(t *testing.T) {
	cases := []struct {
		file    string
		changed []string
	}{
		{"internal/core/core.go", []string{"unit", "build-macos", "devx-unit", "e2e", "image"}},
		{"internal/core/core_test.go", []string{"unit", "devx-unit", "e2e"}},
		{"internal/core/testdata/a.txt", []string{"unit", "devx-unit", "e2e"}},
		{"internal/assets/SKILL.md", []string{"unit", "build-macos", "devx-unit", "e2e", "image"}},
		{"Makefile", []string{"unit", "build-macos", "devx-unit", "e2e"}},
		{"e2e/suite_test.go", []string{"unit", "devx-unit", "e2e"}},
		{"deploy/Containerfile", []string{"unit", "build-macos", "devx-unit", "e2e", "image"}},
		{".github/workflows/ci.yml", []string{"unit", "build-macos", "devx-unit", "e2e", "image"}},
		{".github/workflows/image.yml", []string{"image"}},
		{"docs/PRD.md", nil},
		{"README.md", nil},
		{"LICENSE", nil},
	}
	for _, tc := range cases {
		t.Run(tc.file, func(t *testing.T) {
			root := newRepository(t)
			before := scopeHashes(t, root)
			writeFile(t, root, tc.file, sampleRepository[tc.file]+"changed\n")
			assertScopeChanges(t, before, scopeHashes(t, root), tc.changed)
		})
	}
}

func TestUntrackedFileKeepsHashes(t *testing.T) {
	root := newRepository(t)
	before := scopeHashes(t, root)
	writeFile(t, root, "internal/core/scratch.go", "package core\n")
	assertScopeChanges(t, before, scopeHashes(t, root), nil)
}

func TestDeletedTrackedFileChangesHash(t *testing.T) {
	root := newRepository(t)
	before := scopeHashes(t, root)
	if err := os.Remove(filepath.Join(root, "cmd/sag/main.go")); err != nil {
		t.Fatal(err)
	}
	assertScopeChanges(t, before, scopeHashes(t, root), []string{"unit", "build-macos", "devx-unit", "e2e", "image"})
}

func TestRunWritesOneLinePerScope(t *testing.T) {
	root := newRepository(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-root", root}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	lines := strings.Split(strings.TrimSuffix(stdout.String(), "\n"), "\n")
	line := regexp.MustCompile(`^([a-z0-9-]+)=[0-9a-f]{64}$`)
	var names []string
	for _, l := range lines {
		m := line.FindStringSubmatch(l)
		if m == nil {
			t.Fatalf("line %q does not match scope=hash", l)
		}
		names = append(names, m[1])
	}
	if want := []string{"unit", "build-macos", "devx-unit", "e2e", "image"}; !slices.Equal(names, want) {
		t.Fatalf("scopes %v, want %v", names, want)
	}
	var again bytes.Buffer
	run([]string{"-root", root}, &again, &stderr)
	if again.String() != stdout.String() {
		t.Fatal("second run gave other hashes")
	}
}

func TestRunWritesOutFile(t *testing.T) {
	root := newRepository(t)
	out := filepath.Join(t.TempDir(), "testhash.txt")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-root", root, "-out", out}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(data), "unit=") || stdout.Len() != 0 {
		t.Fatalf("out file %q, stdout %q", data, stdout.String())
	}
}

func TestRunRejectsArgument(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"extra"}, &stdout, &stderr); code != 2 {
		t.Fatalf("exit %d, want 2", code)
	}
}

func TestImageScopeCoversContainerfileCopies(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	files, err := trackedFiles(root, imageSpecs())
	if err != nil {
		t.Fatal(err)
	}
	containerfile, err := os.ReadFile(filepath.Join(root, "deploy", "Containerfile"))
	if err != nil {
		t.Fatal(err)
	}
	sources := []string{"deploy/Containerfile"}
	for _, l := range strings.Split(string(containerfile), "\n") {
		fields := strings.Fields(l)
		if len(fields) < 3 || fields[0] != "COPY" || strings.HasPrefix(fields[1], "--") {
			continue
		}
		sources = append(sources, fields[1:len(fields)-1]...)
	}
	if len(sources) < 4 {
		t.Fatalf("found only %v as COPY sources", sources)
	}
	for _, src := range sources {
		covered := slices.ContainsFunc(files, func(f string) bool {
			return f == src || strings.HasPrefix(f, strings.TrimSuffix(src, "/")+"/")
		})
		if !covered {
			t.Errorf("image scope misses COPY source %s", src)
		}
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || strings.Contains(f, "/testdata/") || f == "Makefile" {
			t.Errorf("image scope holds %s", f)
		}
	}
}
