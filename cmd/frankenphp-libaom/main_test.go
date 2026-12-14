// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

// The craft.yml fixtures, each as one builder ships it: up to 1.13.6 with
// no custom-git key, in 1.14.0 with a custom-git list of the builder's
// own, and in 1.14.1, upstream's file unchanged, with libaom in that list.
const (
	craftNoKey  = "../../build/testdata/craft/1.13.6.yml"
	craftList   = "../../build/testdata/craft/1.14.0.yml"
	craftLibaom = "../../build/testdata/craft/1.14.1.yml"
)

const (
	floor = "v3.15.3"
	entry = `"libaom:` + floor + `:https://aomedia.googlesource.com/aom"`
	apcu  = `"ext-apcu:master:https://github.com/krakjoe/apcu.git"`
)

func TestRun(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, fixture string
		// edits rewrite the fixture before the run, each old string
		// occurring in it exactly once.
		edits [][2]string
		// args replaces the default -craft <file> -floor floor; the
		// string CRAFT in it stands for the file.
		args []string
		// added says a passing run adds the entry. With after set it adds
		// line just below the line after, and changes no other line but
		// blank ones; with after empty only YAML's reading of the result
		// is checked. A passing run that adds nothing leaves the file as
		// it was.
		added       bool
		after, line string
		// replaced says a passing run swaps the first string for the
		// second in the one line that holds it, and changes no other
		// line but blank ones.
		replaced   [2]string
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{
			name:       "1.13.6-no-key-added",
			added:      true,
			fixture:    craftNoKey,
			after:      "  custom-local: []",
			line:       "  custom-git: [" + entry + "]",
			wantStdout: floor + "\n",
		},
		{
			name:       "1.14.0-list-added",
			added:      true,
			fixture:    craftList,
			after:      `    - "ext-xlswriter:master:https://github.com/viest/php-ext-xlswriter.git"`,
			line:       "    - " + entry,
			wantStdout: floor + "\n",
		},
		{
			// Upstream's own entry at the floor, under a comment inside
			// the list: kept, and the file is left byte for byte.
			name:       "1.14.1-libaom-kept",
			fixture:    craftLibaom,
			wantStdout: floor + "\n",
		},
		{
			name:       "upstream-above-floor-kept",
			fixture:    craftLibaom,
			args:       []string{"-craft", "CRAFT", "-floor", "v3.9.0"},
			wantStdout: floor + "\n",
		},
		{
			// Compared as numbers: v3.15.10 is above v3.15.3.
			name:       "upstream-above-floor-numeric",
			fixture:    craftLibaom,
			edits:      [][2]string{{"libaom:v3.15.3:", "libaom:v3.15.10:"}},
			wantStdout: "v3.15.10\n",
		},
		{
			// The floor wins: an older release entry is replaced in
			// place, URL kept, and nothing else changes.
			name:       "upstream-below-floor-replaced",
			fixture:    craftLibaom,
			edits:      [][2]string{{"libaom:v3.15.3:", "libaom:v3.14.0:"}},
			replaced:   [2]string{"libaom:v3.14.0:", "libaom:v3.15.3:"},
			wantStdout: floor + "\n",
		},
		{
			// Compared as numbers: v3.9.9 is below v3.15.3.
			name:       "upstream-below-floor-numeric-replaced",
			fixture:    craftLibaom,
			edits:      [][2]string{{"libaom:v3.15.3:", "libaom:v3.9.9:"}},
			replaced:   [2]string{"libaom:v3.9.9:", "libaom:v3.15.3:"},
			wantStdout: floor + "\n",
		},
		{
			// A floor newer than upstream's entry replaces it.
			name:       "floor-newer-than-upstream-replaced",
			fixture:    craftLibaom,
			args:       []string{"-craft", "CRAFT", "-floor", "v3.15.4"},
			replaced:   [2]string{"libaom:v3.15.3:", "libaom:v3.15.4:"},
			wantStdout: "v3.15.4\n",
		},
		{
			name:    "flow-list-with-comments-added",
			added:   true,
			fixture: craftNoKey,
			edits: [][2]string{{"  retry: 5\n", "  retry: 5\n  custom-git: [\n" +
				"    # first\n    " + apcu + ", # trailing\n" +
				`    "ext-redis:develop:https://github.com/phpredis/phpredis.git"]` + "\n"}},
			wantStdout: floor + "\n",
		},
		{
			name:    "flow-list-with-comments-kept",
			fixture: craftNoKey,
			edits: [][2]string{{"  retry: 5\n", "  retry: 5\n  custom-git: [\n" +
				"    # first\n    " + apcu + ",\n    # pinned\n    " + entry + "]\n"}},
			wantStdout: floor + "\n",
		},
		{
			name:       "block-list-comment-above-first-added",
			added:      true,
			fixture:    craftList,
			edits:      [][2]string{{"  custom-git:\n", "  custom-git:\n    # first\n"}},
			after:      `    - "ext-xlswriter:master:https://github.com/viest/php-ext-xlswriter.git"`,
			line:       "    - " + entry,
			wantStdout: floor + "\n",
		},
		{
			name:       "libaom-at-a-branch",
			fixture:    craftLibaom,
			edits:      [][2]string{{"libaom:v3.15.3:", "libaom:main:"}},
			wantCode:   1,
			wantStderr: `upstream pins libaom at "main", not an AOM release tag`,
		},
		{
			name:       "libaom-twice",
			fixture:    craftLibaom,
			edits:      [][2]string{{"  # build-static.sh", "    - \"libaom:main:https://aomedia.googlesource.com/aom\"\n  # build-static.sh"}},
			wantCode:   1,
			wantStderr: "names libaom 2 times",
		},
		{
			name:       "libaom-entry-without-url",
			fixture:    craftLibaom,
			edits:      [][2]string{{"libaom:v3.15.3:https://aomedia.googlesource.com/aom", "libaom:v3.15.3"}},
			wantCode:   1,
			wantStderr: "not name:ref:url",
		},
		{
			name:       "entry-not-a-string",
			fixture:    craftList,
			edits:      [][2]string{{`    - "ext-apcu:master:https://github.com/krakjoe/apcu.git"`, "    - {ext-apcu: master}"}},
			wantCode:   1,
			wantStderr: "custom-git entry",
		},
		{
			name:       "custom-git-not-a-list",
			fixture:    craftNoKey,
			edits:      [][2]string{{"  retry: 5\n", "  retry: 5\n  custom-git: " + apcu + "\n"}},
			wantCode:   1,
			wantStderr: "custom-git is not a list",
		},
		{
			name:       "two-custom-git-keys",
			fixture:    craftList,
			edits:      [][2]string{{"  custom-local: []\n", "  custom-git:\n    - " + apcu + "\n  custom-local: []\n"}},
			wantCode:   1,
			wantStderr: "custom-git 2 times",
		},
		{
			name:       "two-download-options-keys",
			fixture:    craftNoKey,
			edits:      [][2]string{{"extra-env:\n", "download-options:\n  retry: 5\nextra-env:\n"}},
			wantCode:   1,
			wantStderr: "download-options 2 times",
		},
		{
			name:       "no-download-options",
			fixture:    craftNoKey,
			edits:      [][2]string{{"download-options:\n  parallel: 10\n  retry: 5\n  # build-static.sh points this at the working tree it runs from\n  custom-local: []\n", ""}},
			wantCode:   1,
			wantStderr: "no download-options",
		},
		{
			name:       "download-options-not-a-mapping",
			fixture:    craftNoKey,
			edits:      [][2]string{{"download-options:\n  parallel: 10\n  retry: 5\n  # build-static.sh points this at the working tree it runs from\n  custom-local: []\n", "download-options: []\n"}},
			wantCode:   1,
			wantStderr: "download-options is not a mapping",
		},
		{
			name:       "not-yaml",
			fixture:    craftNoKey,
			edits:      [][2]string{{"php-version: \"8.5\"\n", "php-version: [\n"}},
			wantCode:   1,
			wantStderr: "parse",
		},
		{
			name:       "no-craft",
			fixture:    craftNoKey,
			args:       []string{"-craft", "/nonexistent/craft.yml", "-floor", floor},
			wantCode:   1,
			wantStderr: "/nonexistent/craft.yml",
		},
		{
			name:       "floor-not-a-release",
			fixture:    craftNoKey,
			args:       []string{"-craft", "CRAFT", "-floor", "main"},
			wantCode:   2,
			wantStderr: "-floor",
		},
		{
			name:       "floor-missing",
			fixture:    craftNoKey,
			args:       []string{"-craft", "CRAFT"},
			wantCode:   2,
			wantStderr: "usage",
		},
		{
			name:       "craft-missing",
			fixture:    craftNoKey,
			args:       []string{"-floor", floor},
			wantCode:   2,
			wantStderr: "usage",
		},
		{
			name:       "extra-argument",
			fixture:    craftNoKey,
			args:       []string{"-craft", "CRAFT", "-floor", floor, "more"},
			wantCode:   2,
			wantStderr: "usage",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			before := read(t, tt.fixture)
			for _, e := range tt.edits {
				if n := strings.Count(before, e[0]); n != 1 {
					t.Fatalf("%s holds %q %d times, want once", tt.fixture, e[0], n)
				}
				before = strings.Replace(before, e[0], e[1], 1)
			}
			craft := filepath.Join(t.TempDir(), "craft.yml")
			if err := os.WriteFile(craft, []byte(before), 0o644); err != nil { //nolint:gosec // G306: a fixture, as readable as the builder's craft.yml
				t.Fatal(err)
			}
			args := []string{"-craft", craft, "-floor", floor}
			if tt.args != nil {
				args = slices.Clone(tt.args)
				for i, arg := range args {
					if arg == "CRAFT" {
						args[i] = craft
					}
				}
			}

			var stdout, stderr strings.Builder
			if code := run(args, &stdout, &stderr); code != tt.wantCode {
				t.Errorf("run(%q) = %d, want %d; stderr:\n%s", args, code, tt.wantCode, stderr.String())
			}
			if got := stdout.String(); got != tt.wantStdout {
				t.Errorf("stdout = %q, want %q", got, tt.wantStdout)
			}
			if tt.wantStderr != "" && !strings.Contains(stderr.String(), tt.wantStderr) {
				t.Errorf("stderr = %q, want it to say %q", stderr.String(), tt.wantStderr)
			}

			got := read(t, craft)
			switch {
			case tt.wantCode == 0 && tt.replaced[0] != "":
				want := nonBlank(strings.Replace(before, tt.replaced[0], tt.replaced[1], 1))
				if g := nonBlank(got); !slices.Equal(g, want) {
					t.Errorf("craft.yml's lines after the run:\n%s\nwant:\n%s", strings.Join(g, "\n"), strings.Join(want, "\n"))
				}
			case tt.wantCode != 0 || !tt.added:
				// A failure writes nothing, and a kept entry needs no
				// write.
				if got != before {
					t.Errorf("craft.yml changed:\n%s\nwant it as it was:\n%s", got, before)
				}
			case tt.after != "":
				want := nonBlank(before)
				i := slices.Index(want, tt.after)
				if i < 0 {
					t.Fatalf("%s has no line %q", tt.fixture, tt.after)
				}
				want = slices.Insert(want, i+1, tt.line)
				if g := nonBlank(got); !slices.Equal(g, want) {
					t.Errorf("craft.yml's lines after the run:\n%s\nwant:\n%s", strings.Join(g, "\n"), strings.Join(want, "\n"))
				}
			default:
				checkFlowAdded(t, before, got)
			}
			if tt.wantCode == 0 {
				checkEntries(t, got, strings.TrimSuffix(tt.wantStdout, "\n"))
			}
		})
	}
}

// checkFlowAdded holds a flow list's edit to what YAML says: every comment
// survives, and the list gains libaom's entry last.
func checkFlowAdded(t *testing.T, before, got string) {
	t.Helper()

	for line := range strings.Lines(before) {
		if _, comment, ok := strings.Cut(line, "#"); ok && !strings.Contains(got, "#"+comment) {
			t.Errorf("craft.yml lost the comment %q:\n%s", "#"+strings.TrimSpace(comment), got)
		}
	}
	var was, now struct {
		Options struct {
			CustomGit []string `yaml:"custom-git"`
		} `yaml:"download-options"`
	}
	if err := yaml.Load([]byte(before), &was); err != nil {
		t.Fatal(err)
	}
	if err := yaml.Load([]byte(got), &now); err != nil {
		t.Fatalf("craft.yml no longer parses: %v\n%s", err, got)
	}
	want := slices.Concat(was.Options.CustomGit, []string{strings.Trim(entry, `"`)})
	if !slices.Equal(now.Options.CustomGit, want) {
		t.Errorf("custom-git = %q, want %q", now.Options.CustomGit, want)
	}
}

// checkEntries holds a passing run's file to one libaom entry, at tag, as
// spc would read it.
func checkEntries(t *testing.T, craft, tag string) {
	t.Helper()

	var c struct {
		Options struct {
			CustomGit []string `yaml:"custom-git"`
		} `yaml:"download-options"`
	}
	if err := yaml.Load([]byte(craft), &c); err != nil {
		t.Fatalf("craft.yml no longer parses: %v\n%s", err, craft)
	}
	var libaom []string
	for _, e := range c.Options.CustomGit {
		if strings.HasPrefix(e, "libaom:") {
			libaom = append(libaom, e)
		}
	}
	if want := []string{"libaom:" + tag + ":https://aomedia.googlesource.com/aom"}; !slices.Equal(libaom, want) {
		t.Errorf("craft.yml's libaom entries = %q, want %q", libaom, want)
	}
}

// TestCraftLibaomIsUpstreams holds the 1.14.1 fixture to upstream's file,
// as the builder ships it at /go/src/app/craft.yml and php/frankenphp
// tags it at v1.14.1.
func TestCraftLibaomIsUpstreams(t *testing.T) {
	t.Parallel()

	if got := read(t, craftLibaom); !strings.Contains(got, "    # static-php-cli builds libaom from main, which does not always compile\n"+
		`    - "libaom:v3.15.3:https://aomedia.googlesource.com/aom"`+"\n") {
		t.Errorf("%s does not hold upstream's libaom entry under its comment", craftLibaom)
	}
}

func nonBlank(s string) []string {
	var lines []string
	for line := range strings.Lines(s) {
		if line = strings.TrimSuffix(line, "\n"); strings.TrimSpace(line) != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func read(t *testing.T, path string) string {
	t.Helper()

	data, err := os.ReadFile(path) //nolint:gosec // G304: a fixture or a file the test wrote
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
