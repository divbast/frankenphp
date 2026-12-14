// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package build

import (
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

	built := at("    /tmp/build-retry.sh")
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
	built := at("    /tmp/build-retry.sh")
	checked := at("RUN SPC_CACHE=/go/src/app/dist/downloads/.cache.json \\")
	if floor > edit || edit > built || built > checked {
		t.Errorf("Containerfile orders ARG LIBAOM_TAG (line %d), frankenphp-libaom (line %d), build-retry.sh (line %d) and pinned-libaom.sh (line %d); want them in that order",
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

// TestContainerfileBuildRetry holds the build RUN to build/build-retry.sh,
// copied in just before it: the script retries the network failures and
// prints the log tails, and a RUN that ran build-static.sh itself would do
// neither. The script's behaviour is tested in checks_test.go.
func TestContainerfileBuildRetry(t *testing.T) {
	t.Parallel()

	lines := strings.Split(read(t, "../Containerfile"), "\n")
	const head = "RUN --mount=type=secret,id=github_token,env=GITHUB_TOKEN \\"
	start := slices.Index(lines, head)
	if start < 0 {
		t.Fatalf("Containerfile has no line %q", head)
	}
	if want := "COPY --chmod=0755 build/build-retry.sh /tmp/build-retry.sh"; lines[start-1] != want && !slices.Contains(lines[:start], want) {
		t.Errorf("Containerfile does not copy build-retry.sh in before the build RUN: want %q", want)
	}
	var run []string
	for _, line := range lines[start:] {
		run = append(run, line)
		if !strings.HasSuffix(line, "\\") {
			break
		}
	}
	text := strings.Join(run, "\n")
	if last := run[len(run)-1]; last != "    /tmp/build-retry.sh" {
		t.Errorf("the build RUN ends with %q, want it to run /tmp/build-retry.sh", last)
	}
	if strings.Contains(text, "build-static.sh") {
		t.Errorf("the build RUN names build-static.sh, which build-retry.sh runs:\n%s", text)
	}
}
