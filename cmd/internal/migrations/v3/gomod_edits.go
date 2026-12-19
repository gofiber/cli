package v3

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/mod/modfile"
)

// requireMovedModule moves the requirement of oldPath to newPath at version. A go.mod that
// requires newPath already keeps that requirement, and the one of oldPath goes. Only the
// requirements change: a line of a replace or an exclude block reads like one, which is why
// the parser finds them.
func requireMovedModule(goMod, oldPath, newPath, version string) string {
	file, err := modfile.ParseLax("go.mod", []byte(goMod), nil)
	if err != nil {
		return goMod
	}
	if newPath != oldPath && slices.ContainsFunc(file.Require, func(r *modfile.Require) bool { return r.Mod.Path == newPath }) {
		return dropRequirement(goMod, oldPath)
	}
	return moveRequirement(goMod, oldPath, newPath, version)
}

// dropRequirement removes each requirement of path, with its line.
func dropRequirement(goMod, path string) string {
	file, err := modfile.ParseLax("go.mod", []byte(goMod), nil)
	if err != nil {
		return goMod
	}
	// from the last requirement to the first, so that the offsets of the others hold
	reqs := slices.SortedFunc(slices.Values(file.Require), func(a, b *modfile.Require) int {
		return b.Syntax.Start.Byte - a.Syntax.Start.Byte
	})
	for _, req := range reqs {
		if req.Mod.Path != path {
			continue
		}
		start, end := lineStart(goMod, req.Syntax.Start.Byte), lineEnd(goMod, req.Syntax.End.Byte)
		goMod = goMod[:start] + goMod[end:]
	}
	return goMod
}

// noteMovedReplaces puts a note above each replace of oldPath, whose requirement became one of
// newPath: the replace stays as it was, as it points at a copy or a fork of the module of v2,
// which cannot stand in for the new one, and the note says that it applies to it no more.
func noteMovedReplaces(goMod, oldPath, newPath string) string {
	if oldPath == newPath {
		return goMod
	}
	// ParseLax leaves the replace directives out of the File, not out of its syntax, and it
	// takes the directives of a newer go, which Parse refuses
	file, err := modfile.ParseLax("go.mod", []byte(goMod), nil)
	if err != nil {
		return goMod
	}
	var replaces []*modfile.Line
	for _, stmt := range file.Syntax.Stmt {
		switch x := stmt.(type) {
		case *modfile.Line:
			if len(x.Token) > 1 && x.Token[0] == "replace" && modPathToken(x.Token[1]) == oldPath {
				replaces = append(replaces, x)
			}
		case *modfile.LineBlock:
			if len(x.Token) != 1 || x.Token[0] != "replace" {
				continue
			}
			for _, line := range x.Line {
				if len(line.Token) > 0 && modPathToken(line.Token[0]) == oldPath {
					replaces = append(replaces, line)
				}
			}
		}
	}
	note := fmt.Sprintf("// TODO: the migration requires %s in place of %s, which this replace does not apply to", newPath, oldPath)
	newline := "\n"
	if strings.Contains(goMod, "\r\n") {
		newline = "\r\n"
	}
	// from the last replace to the first, so that the offsets of the others hold
	slices.SortFunc(replaces, func(a, b *modfile.Line) int { return b.Start.Byte - a.Start.Byte })
	for _, rep := range replaces {
		start := lineStart(goMod, rep.Start.Byte)
		indent := goMod[start:rep.Start.Byte]
		if strings.TrimSpace(indent) != "" {
			indent = ""
		}
		if start > 0 && strings.TrimSpace(goMod[lineStart(goMod, start-1):start]) == note {
			continue // noted already
		}
		goMod = goMod[:start] + indent + note + newline + goMod[start:]
	}
	return goMod
}

// modPathToken returns the module path that a token of go.mod holds, quoted or not.
func modPathToken(tok string) string {
	if path, err := strconv.Unquote(tok); err == nil {
		return path
	}
	return tok
}

// lineStart returns the offset of the start of the line that offset i is on.
func lineStart(s string, i int) int {
	return strings.LastIndexByte(s[:i], '\n') + 1
}

// lineEnd returns the offset just past the end of the line that offset i is on, its newline
// included.
func lineEnd(s string, i int) int {
	if j := strings.IndexByte(s[i:], '\n'); j >= 0 {
		return i + j + 1
	}
	return len(s)
}
