// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Command frankenphp-libaom makes spc clone libaom at an AOM release tag no
// older than a floor, through the builder's craft.yml. spc reads
// download-options.custom-git there, entries of the form name:ref:url, and
// clones each named package at its ref instead of where its own config
// points, which for libaom is the head of its main branch.
//
// Usage:
//
//	frankenphp-libaom -craft craft.yml -floor vX.Y.Z
//
// When craft.yml already names libaom, as the builder's own does from
// 1.14.1, the entry is kept if its tag is the floor or newer, and the file
// is left as it was. An entry at an older release tag is moved to the
// floor, keeping its URL: the floor wins, since Renovate raises it with
// each AOM release, and a build must not fail for routine upstream churn.
// With no entry at all, an entry
// libaom:<floor>:https://aomedia.googlesource.com/aom is added: to the end
// of the custom-git list, or as a custom-git key of its own when there is
// none. The file is edited as YAML, so upstream's other keys and comments
// stay; blank lines do not. It prints the tag spc will clone, alone on
// stdout.
//
// Exit codes:
//
//	0  craft.yml names libaom once, at the printed tag
//	1  craft.yml is unreadable or in a shape this command does not know,
//	   or names libaom at a ref that is not a release tag, or more than
//	   once; craft.yml is then left as it was
//	2  the command line is wrong
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"
)

// libaomURL is where libaom comes from, as spc's own config names it.
const libaomURL = "https://aomedia.googlesource.com/aom"

// release is an AOM release tag. AOM also tags release candidates,
// research releases and 3GPP snapshots, none of which is a floor.
var release = regexp.MustCompile(`^v(\d+)\.(\d+)\.(\d+)$`)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("frankenphp-libaom", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		complain(stderr, "usage: frankenphp-libaom -craft craft.yml -floor vX.Y.Z")
		flags.PrintDefaults()
	}
	craft := flags.String("craft", "", "the builder's `craft.yml`, edited in place")
	floor := flags.String("floor", "", "the oldest AOM release `tag` spc may clone libaom at")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *craft == "" || *floor == "" || flags.NArg() != 0 {
		flags.Usage()
		return 2
	}
	if !release.MatchString(*floor) {
		complain(stderr, "-floor %q is not an AOM release tag, vX.Y.Z", *floor)
		return 2
	}

	tag, err := pin(*craft, *floor)
	if err != nil {
		complain(stderr, "%s: %v", *craft, err)
		return 1
	}
	if _, err := fmt.Fprintln(stdout, tag); err != nil {
		complain(stderr, "write the tag: %v", err)
		return 1
	}
	return 0
}

// pin makes the craft.yml at path name libaom at floor or newer, and
// returns the tag it names.
func pin(path, floor string) (string, error) {
	data, err := os.ReadFile(path) //nolint:gosec // G304: the file the command line names is the one to edit
	if err != nil {
		return "", err
	}
	var doc yaml.Node
	if err = yaml.Load(data, &doc); err != nil {
		return "", fmt.Errorf("parse: %w", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return "", errors.New("is not one YAML mapping")
	}
	options, err := lookup(doc.Content[0], "download-options")
	if err != nil {
		return "", err
	}
	if options == nil {
		return "", errors.New("has no download-options, where spc reads custom-git")
	}
	if options.Kind != yaml.MappingNode {
		return "", errors.New("download-options is not a mapping")
	}
	list, err := lookup(options, "custom-git")
	if err != nil {
		return "", err
	}

	if list != nil {
		node, tag, nerr := named(list)
		if nerr != nil {
			return "", nerr
		}
		if node != nil {
			if !older(tag, floor) {
				return tag, nil
			}
			// The floor wins: move the entry's ref, keep its URL.
			_, rest, _ := strings.Cut(node.Value, ":")
			_, url, _ := strings.Cut(rest, ":")
			node.Value = "libaom:" + floor + ":" + url
			return write(path, &doc, floor)
		}
	}

	add := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Style: yaml.DoubleQuotedStyle, Value: "libaom:" + floor + ":" + libaomURL}
	if list != nil {
		list.Content = append(list.Content, add)
	} else {
		options.Content = append(options.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "custom-git"},
			&yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle, Content: []*yaml.Node{add}})
	}
	return write(path, &doc, floor)
}

// write replaces the file at path with doc, and returns tag.
func write(path string, doc *yaml.Node, tag string) (string, error) {
	// Unlimited width: build-static.sh rewrites craft.yml line by line,
	// so each value must stay on its key's line.
	out, err := yaml.Dump(doc, yaml.WithIndent(2), yaml.WithCompactSeqIndent(false), yaml.WithLineWidth(-1))
	if err != nil {
		return "", fmt.Errorf("write YAML: %w", err)
	}
	if err := replace(path, out); err != nil {
		return "", err
	}
	return tag, nil
}

// lookup returns the value of key in mapping m, or nil when m has none. A
// key twice is an error: which one spc reads is not this command's choice.
func lookup(m *yaml.Node, key string) (*yaml.Node, error) {
	var value *yaml.Node
	n := 0
	for i := 0; i+1 < len(m.Content); i += 2 {
		if k := m.Content[i]; k.Kind == yaml.ScalarNode && k.Value == key {
			value = m.Content[i+1]
			n++
		}
	}
	if n > 1 {
		return nil, fmt.Errorf("has %s %d times, want once at most", key, n)
	}
	return value, nil
}

// named returns the one libaom entry in the custom-git list and its ref,
// or a nil node when there is none.
func named(list *yaml.Node) (node *yaml.Node, ref string, err error) {
	if list.Kind != yaml.SequenceNode {
		return nil, "", errors.New("custom-git is not a list")
	}
	var nodes []*yaml.Node
	var refs []string
	for _, e := range list.Content {
		if e.Kind != yaml.ScalarNode {
			return nil, "", fmt.Errorf("custom-git entry at line %d is not a string", e.Line)
		}
		name, rest, _ := strings.Cut(e.Value, ":")
		if name != "libaom" {
			continue
		}
		r, url, ok := strings.Cut(rest, ":")
		if !ok || r == "" || url == "" {
			return nil, "", fmt.Errorf("custom-git entry %q at line %d is not name:ref:url", e.Value, e.Line)
		}
		nodes = append(nodes, e)
		refs = append(refs, r)
	}
	switch {
	case len(refs) == 0:
		return nil, "", nil
	case len(refs) > 1:
		return nil, "", fmt.Errorf("names libaom %d times under custom-git, want once: which entry spc takes is not this command's choice", len(refs))
	case !release.MatchString(refs[0]):
		return nil, "", fmt.Errorf("upstream pins libaom at %q, not an AOM release tag vX.Y.Z, so it cannot be held to the floor", refs[0])
	}
	return nodes[0], refs[0], nil
}

// older reports whether release tag a comes before release tag b. Both
// match release.
func older(a, b string) bool {
	x, y := release.FindStringSubmatch(a)[1:], release.FindStringSubmatch(b)[1:]
	for i := range x {
		// The pattern holds only digits; a part too long for an int
		// compares as the largest.
		p, _ := strconv.Atoi(x[i])
		q, _ := strconv.Atoi(y[i])
		if p != q {
			return p < q
		}
	}
	return false
}

// replace writes data over path in one rename, keeping its mode, so the
// file is whole or as it was.
func replace(path string, data []byte) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".craft-*.yml")
	if err != nil {
		return err
	}
	if err := fill(tmp, data, info.Mode().Perm()); err != nil {
		_ = os.Remove(tmp.Name()) // Best effort: the edit already failed.
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		_ = os.Remove(tmp.Name()) // Best effort: the edit already failed.
		return err
	}
	return nil
}

// fill writes data to f, sets its mode and closes it.
func fill(f *os.File, data []byte, mode os.FileMode) error {
	_, werr := io.Copy(f, bytes.NewReader(data))
	if werr == nil {
		werr = f.Chmod(mode)
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	return werr
}

// complain writes to stderr after the command's name, one line per line of
// the message.
func complain(stderr io.Writer, format string, args ...any) {
	for line := range strings.Lines(fmt.Sprintf(format, args...)) {
		// A failed write to stderr leaves nowhere better to report it.
		_, _ = fmt.Fprintln(stderr, "frankenphp-libaom:", strings.TrimSuffix(line, "\n"))
	}
}
