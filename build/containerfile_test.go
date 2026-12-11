// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package build

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// TestContainerfilePkgRoot holds the Containerfile to the go-xcaddy package
// spc actually runs. spc unpacks it under PKG_ROOT_PATH, which the builder
// image sets, and runs `xcaddy build` from there; a path written out in full
// would keep pointing at the old place, and keep checking an xcaddy nothing
// ran, if the builder ever moved it.
func TestContainerfilePkgRoot(t *testing.T) {
	t.Parallel()

	containerfile := read(t, "../Containerfile")
	for i, line := range strings.Split(containerfile, "\n") {
		if strings.Contains(line, "/opt/spc-pkgroot") {
			t.Errorf("Containerfile:%d names spc's package root as a path, not as ${PKG_ROOT_PATH}: %s", i+1, strings.TrimSpace(line))
		}
	}
	for _, input := range []string{
		`GO_BIN="${PKG_ROOT_PATH}/go-xcaddy/bin/go"`,
		`XCADDY_BIN="${PKG_ROOT_PATH}/go-xcaddy/bin/xcaddy"`,
	} {
		// pinned-versions.sh and records.sh each read both.
		if n := strings.Count(containerfile, input); n != 2 {
			t.Errorf("Containerfile passes %s %d times, want 2: once to pinned-versions.sh, once to records.sh", input, n)
		}
	}
}

// TestContainerfileRecipeOnlyInRecords holds the recipe hash to the records
// stage. The build passes a new RECIPE_SHA256 on every edit to the
// Containerfile or the app's file, a comment among them, and a stage that
// declares an ARG puts its value in the cache key of every step after the
// declaration: declared in the build stage, any such edit would rebuild
// the binary from scratch, in a pull request's cached build too. In the
// records stage it reruns only records.sh.
func TestContainerfileRecipeOnlyInRecords(t *testing.T) {
	t.Parallel()

	stage := "(before any FROM)"
	var named []string
	for line := range strings.SplitSeq(read(t, "../Containerfile"), "\n") {
		fields := strings.Fields(line)
		switch {
		case len(fields) == 0 || strings.HasPrefix(fields[0], "#"):
		case strings.EqualFold(fields[0], "FROM"):
			stage = "(unnamed)"
			if n := len(fields); n >= 4 && strings.EqualFold(fields[n-2], "AS") {
				stage = fields[n-1]
			}
		case strings.Contains(line, "RECIPE_SHA256"):
			named = append(named, stage+": "+strings.TrimSpace(line))
		}
	}
	if want := []string{"records: ARG RECIPE_SHA256"}; !slices.Equal(named, want) {
		t.Errorf("the Containerfile names RECIPE_SHA256 in %q, want only %q", named, want)
	}
}

// TestContainerfileExpectationsAfterBuild holds EXPECTED_EXTENSIONS and
// REQUIRED_GD_FEATURES to the line between the build and the check that
// reads them. They are inputs of extensions.sh alone: declared before the
// build RUN, an edit to either would give the binary's build a new cache
// key and rebuild it, to rerun a check. Declared in the stage again after
// the RUN, they reach extensions.sh, which a build test in checks_test.go
// cannot see, since it passes the environment itself.
func TestContainerfileExpectationsAfterBuild(t *testing.T) {
	t.Parallel()

	lines := strings.Split(read(t, "../Containerfile"), "\n")
	at := func(prefix string) int {
		t.Helper()
		found := -1
		for i, line := range lines {
			if strings.HasPrefix(line, prefix) {
				if found >= 0 {
					t.Fatalf("Containerfile has %q at lines %d and %d, want once", prefix, found+1, i+1)
				}
				found = i
			}
		}
		if found < 0 {
			t.Fatalf("Containerfile has no line starting %q", prefix)
		}
		return found
	}

	built := at("    /go/src/app/build-static.sh")
	checked := at("RUN FRANKENPHP_BIN=/go/src/app/dist/frankenphp /tmp/extensions.sh")
	for _, arg := range []string{"ARG EXPECTED_EXTENSIONS", "ARG REQUIRED_GD_FEATURES"} {
		if i := at(arg); i <= built || i >= checked {
			t.Errorf("Containerfile:%d: %s must come after the build (line %d) and before extensions.sh runs (line %d)", i+1, arg, built+1, checked+1)
		}
	}
	// Anything before extensions.sh that names them reads an empty value.
	for i, line := range lines[:checked] {
		if strings.HasPrefix(strings.TrimSpace(line), "#") || strings.HasPrefix(line, "ARG ") {
			continue
		}
		if strings.Contains(line, "EXPECTED_EXTENSIONS") || strings.Contains(line, "REQUIRED_GD_FEATURES") {
			t.Errorf("Containerfile:%d reads an input declared later: %s", i+1, strings.TrimSpace(line))
		}
	}
}

// TestContainerfileLibaomFloor holds libaom's pin to where it acts:
// frankenphp-libaom edits the builder's craft.yml before build-static.sh
// renders it, with LIBAOM_TAG as the floor, and pinned-libaom.sh reads the
// craft.yml build-static.sh rendered, the one spc read, after the build.
// Run on any other file, either step would check or change nothing spc
// sees.
func TestContainerfileLibaomFloor(t *testing.T) {
	t.Parallel()

	lines := strings.Split(read(t, "../Containerfile"), "\n")
	at := func(line string) int {
		t.Helper()
		i := slices.Index(lines, line)
		if i < 0 {
			t.Fatalf("Containerfile has no line %q", line)
		}
		if j := slices.Index(lines[i+1:], line); j >= 0 {
			t.Fatalf("Containerfile has %q at lines %d and %d, want once", line, i+1, i+j+2)
		}
		return i
	}

	floor := at("ARG LIBAOM_TAG")
	edit := at(`RUN /tmp/frankenphp-libaom/frankenphp-libaom -craft /go/src/app/craft.yml -floor "${LIBAOM_TAG}"`)
	built := at("    /go/src/app/build-static.sh \\")
	checked := at("RUN SPC_CACHE=/go/src/app/dist/downloads/.cache.json \\")
	if floor > edit || edit > built || built > checked {
		t.Errorf("Containerfile orders ARG LIBAOM_TAG (line %d), frankenphp-libaom (line %d), build-static.sh (line %d) and pinned-libaom.sh (line %d); want them in that order",
			floor+1, edit+1, built+1, checked+1)
	}
	if want := []string{"    CRAFT=/go/src/app/dist/craft.yml \\", "    /tmp/pinned-libaom.sh"}; len(lines) < checked+3 || !slices.Equal(lines[checked+1:checked+3], want) {
		t.Errorf("Containerfile:%d does not run pinned-libaom.sh with the rendered craft.yml as CRAFT, as %q", checked+1, want)
	}
}

// TestContainerfileLibaomStage holds cmd/frankenphp-libaom to a Go pinned
// by tag and digest. The command is built in its own stage, from DHI's Go
// -dev image, as a static binary for the target's architecture, and the
// build stage copies that binary in; nothing builds it with the Go spc
// fetched, which no pin holds.
func TestContainerfileLibaomStage(t *testing.T) {
	t.Parallel()

	lines := strings.Split(read(t, "../Containerfile"), "\n")
	from := regexp.MustCompile(`^FROM --platform=\$\{BUILDPLATFORM\} dhi\.io/golang:\d+\.\d+\.\d+-debian\d+-dev@sha256:[0-9a-f]{64} AS libaom$`)
	stage, build := -1, -1
	for i, line := range lines {
		switch {
		case from.MatchString(line):
			stage = i
		case line == "FROM ${BUILDER_IMAGE} AS build":
			build = i
		}
	}
	if stage < 0 || build < 0 || stage > build {
		t.Fatalf("Containerfile has the libaom stage at line %d and the build stage at line %d; want a libaom stage FROM a digest-pinned dhi.io/golang -dev image on BUILDPLATFORM, before the build stage", stage+1, build+1)
	}
	body := strings.Join(lines[stage:build], "\n")
	for _, want := range []string{
		"ARG TARGETARCH",
		"CGO_ENABLED=0",
		`GOARCH="${TARGETARCH:?is unset: BuildKit sets it}"`,
		"GOTOOLCHAIN=local",
		"run_go build -trimpath -o /tmp/frankenphp-libaom/frankenphp-libaom ./cmd/frankenphp-libaom",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the libaom stage lacks %q", want)
		}
	}
	var code []string
	for _, line := range lines[build:] {
		if !strings.HasPrefix(strings.TrimSpace(line), "#") {
			code = append(code, line)
		}
	}
	rest := strings.Join(code, "\n")
	const copied = "COPY --from=libaom /tmp/frankenphp-libaom/frankenphp-libaom /tmp/frankenphp-libaom/frankenphp-libaom"
	if n := strings.Count(rest, copied); n != 1 {
		t.Errorf("the stages after libaom copy its binary %d times, want once: %q", n, copied)
	}
	for _, unwanted := range []string{"cmd/frankenphp-libaom", "go-xcaddy/bin/go\" build", "go-xcaddy/bin/go\" \"$@\""} {
		if strings.Contains(rest, unwanted) {
			t.Errorf("the stages after libaom still build the command: they name %q", unwanted)
		}
	}
}

// TestContainerfileGoAtLeastGoMod holds the libaom stage's Go to go.mod's
// go line. The stage builds with GOTOOLCHAIN=local, so a go.mod that asks
// for a newer Go than the image holds fails there, deep in a build; here it
// fails in the tests, before a go.mod bump lands ahead of the image's.
func TestContainerfileGoAtLeastGoMod(t *testing.T) {
	t.Parallel()

	image := regexp.MustCompile(`(?m)^FROM \S+ dhi\.io/golang:(\d+(?:\.\d+){1,2})-\S+ AS libaom$`).FindStringSubmatch(read(t, "../Containerfile"))
	if image == nil {
		t.Fatal("Containerfile has no libaom stage FROM dhi.io/golang:<version>-…")
	}
	mod := regexp.MustCompile(`(?m)^go (\d+(?:\.\d+){1,2})$`).FindStringSubmatch(read(t, "../go.mod"))
	if mod == nil {
		t.Fatal("go.mod has no go line")
	}
	if goVersionLess(t, image[1], mod[1]) {
		t.Errorf("the libaom stage's dhi.io/golang:%s is older than go.mod's go %s: with GOTOOLCHAIN=local its build would fail; move the image first", image[1], mod[1])
	}
}

// goVersionLess reports whether Go version a, X.Y or X.Y.Z, is older than b.
func goVersionLess(t *testing.T, a, b string) bool {
	t.Helper()

	parts := func(v string) [3]int {
		var p [3]int
		for i, s := range strings.Split(v, ".") {
			n, err := strconv.Atoi(s)
			if err != nil {
				t.Fatalf("Go version %q: %v", v, err)
			}
			p[i] = n
		}
		return p
	}
	x, y := parts(a), parts(b)
	for i := range x {
		if x[i] != y[i] {
			return x[i] < y[i]
		}
	}
	return false
}

func TestGoVersionLess(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		a, b string
		want bool
	}{
		{"1.27.4", "1.27.4", false},
		{"1.27.4", "1.27.5", true},
		{"1.27.10", "1.27.9", false},
		{"1.27", "1.27.0", false},
		{"1.27.4", "1.28", true},
		{"1.28.0", "1.27.9", false},
	} {
		if got := goVersionLess(t, tt.a, tt.b); got != tt.want {
			t.Errorf("goVersionLess(%q, %q) = %t, want %t", tt.a, tt.b, got, tt.want)
		}
	}
}

// buildRun is the shell of the Containerfile's build-static.sh RUN, its
// lines joined as BuildKit joins them, with build-static.sh and spc's log
// directory moved to the given paths.
func buildRun(t *testing.T, script, logDir string) string {
	t.Helper()

	const head = "RUN --mount=type=secret,id=github_token,env=GITHUB_TOKEN \\"
	lines := strings.Split(read(t, "../Containerfile"), "\n")
	start := slices.Index(lines, head)
	if start < 0 {
		t.Fatalf("Containerfile has no line %q", head)
	}
	var shell strings.Builder
	for _, line := range lines[start:] {
		body, more := strings.CutSuffix(line, "\\")
		shell.WriteString(body)
		if !more {
			break
		}
	}
	text := strings.TrimPrefix(shell.String(), strings.TrimSuffix(head, "\\"))
	for from, to := range map[string]string{
		"/go/src/app/build-static.sh": script,
		"/go/src/app/dist/log/":       logDir + "/",
	} {
		if strings.Count(text, from) == 0 {
			t.Fatalf("the build RUN no longer names %s: %s", from, text)
		}
		text = strings.ReplaceAll(text, from, to)
	}
	return text
}

// TestContainerfileBuildFailureShowsLogs runs the build RUN's shell
// against a stand-in build-static.sh. When the build fails, spc's summary
// names only the failed command; its output is in spc's logs, inside the
// step, which BuildKit drops with it. So the RUN prints the end of each
// log there is and exits with build-static.sh's own code. It runs under
// the builder's shell, bash -c, as BuildKit runs it, and under set -e and
// pipefail, where a tail of a missing log would replace that code. Each
// mutant must fail one case, or the case proves nothing.
func TestContainerfileBuildFailureShowsLogs(t *testing.T) {
	t.Parallel()

	shells := [][]string{{"bash", "-c"}, {"bash", "-eo", "pipefail", "-c"}}
	var shellLog strings.Builder
	for i := 1; i <= 500; i++ {
		fmt.Fprintf(&shellLog, "shell line %d\n", i)
	}
	type outcome struct {
		code   int
		stderr string
	}
	runIt := func(t *testing.T, shell []string, mutate func(string) string, code int, logs map[string]string) outcome {
		t.Helper()

		dir := t.TempDir()
		script := filepath.Join(dir, "build-static.sh")
		write(t, script, fmt.Sprintf("#!/bin/sh\necho building\nexit %d\n", code))
		if err := os.Chmod(script, 0o700); err != nil { //nolint:gosec // G302: the test's own stand-in, which must run
			t.Fatal(err)
		}
		logDir := filepath.Join(dir, "log")
		for name, content := range logs {
			write(t, filepath.Join(logDir, name), content)
		}
		text := buildRun(t, script, logDir)
		if mutate != nil {
			text = mutate(text)
		}
		args := append(slices.Clone(shell[1:]), text)
		cmd := exec.CommandContext(t.Context(), shell[0], args...) //nolint:gosec // G204: bash, running the Containerfile's own RUN
		cmd.Env = isolated(t)
		var stderr strings.Builder
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			if _, ok := errors.AsType[*exec.ExitError](err); !ok {
				t.Fatalf("%q: %v", shell, err)
			}
		}
		return outcome{cmd.ProcessState.ExitCode(), stderr.String()}
	}

	both := map[string]string{"spc.shell.log": shellLog.String(), "spc.output.log": "output line 1\noutput line 2\n"}
	for _, shell := range shells {
		t.Run(strings.Join(shell, " ")+"/passes", func(t *testing.T) {
			t.Parallel()
			if got := runIt(t, shell, nil, 0, both); got.code != 0 || got.stderr != "" {
				t.Errorf("exit %d, want 0 with nothing on stderr; stderr:\n%s", got.code, got.stderr)
			}
		})
		t.Run(strings.Join(shell, " ")+"/fails with both logs", func(t *testing.T) {
			t.Parallel()
			got := runIt(t, shell, nil, 72, both)
			if got.code != 72 {
				t.Errorf("exit %d, want build-static.sh's 72", got.code)
			}
			for _, want := range []string{"spc.output.log:\noutput line 1\n", "spc.shell.log:\nshell line 101\n", "shell line 500\n"} {
				if !strings.Contains(got.stderr, want) {
					t.Errorf("stderr lacks %q; stderr:\n%.300s", want, got.stderr)
				}
			}
			if strings.Contains(got.stderr, "shell line 100\n") {
				t.Errorf("stderr holds more than the log's last 400 lines")
			}
			if strings.Index(got.stderr, "spc.output.log:") > strings.Index(got.stderr, "spc.shell.log:") {
				t.Errorf("spc.shell.log comes before spc.output.log, want it last, beside BuildKit's error")
			}
		})
		t.Run(strings.Join(shell, " ")+"/fails with no logs", func(t *testing.T) {
			t.Parallel()
			if got := runIt(t, shell, nil, 72, nil); got.code != 72 || got.stderr != "" {
				t.Errorf("exit %d, want build-static.sh's 72 with nothing on stderr; stderr:\n%s", got.code, got.stderr)
			}
		})
		t.Run(strings.Join(shell, " ")+"/fails with only spc.shell.log", func(t *testing.T) {
			t.Parallel()
			got := runIt(t, shell, nil, 72, map[string]string{"spc.shell.log": shellLog.String()})
			if got.code != 72 || !strings.Contains(got.stderr, "shell line 500\n") {
				t.Errorf("exit %d, want 72 with spc.shell.log's tail; stderr:\n%.300s", got.code, got.stderr)
			}
		})
	}

	// Each mutant breaks the RUN in one way, and the strict shell must see
	// it: a failed build that loses its code, or passes.
	for name, edit := range map[string][2]string{
		"no guard on a missing log":     {`if [ -f "${log}" ]; then `, "if true; then "},
		"exit without the build's code": {`exit "${rc}"`, "exit"},
	} {
		t.Run("mutant/"+name, func(t *testing.T) {
			t.Parallel()
			mutate := func(text string) string {
				if !strings.Contains(text, edit[0]) {
					t.Fatalf("the build RUN no longer holds %q", edit[0])
				}
				return strings.Replace(text, edit[0], edit[1], 1)
			}
			if got := runIt(t, shells[1], mutate, 72, nil); got.code == 72 {
				t.Errorf("the mutant still exits 72: this test cannot see it")
			}
		})
	}
}
