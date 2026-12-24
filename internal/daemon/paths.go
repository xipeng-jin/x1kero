package daemon

import (
	"os"
	"path/filepath"
	"strings"

	"kero/internal/proto"
)

// samePath reports whether two cleaned paths name the same file, as the
// host compares them: of any case on Windows.
func samePath(a, b string) bool {
	return len(a) == len(b) && proto.Within(a, b)
}

// volumeRoot reports whether a cleaned absolute path is a volume's root,
// / or C:\ or \\host\share\, which no rename moves.
func volumeRoot(path string) bool {
	return filepath.Dir(path) == path
}

// rewritePath moves p, when it is from or inside it, to the same place
// under to. from and to are cleaned and no root, so what follows from in
// p starts at one of the host's separators: a file named b\c is not in
// /a/b on a Mac, as it is in C:\a\b on Windows.
func rewritePath(p, from, to string) (string, bool) {
	if p == "" || from == "" || !proto.Within(p, from) {
		return p, false
	}
	return to + p[len(from):], true
}

// relativeToDir is target's path inside dir, with forward slashes, or ""
// when target is not inside it.
func relativeToDir(dir, target string) string {
	if dir == "" || len(target) <= len(dir) || !proto.Within(target, dir) {
		return ""
	}
	rest := target[len(dir):]
	if os.IsPathSeparator(rest[0]) {
		rest = rest[1:]
	}
	return filepath.ToSlash(rest)
}

// namesFile reports whether rel, a path with forward slashes, is file's
// tail: the path of file inside some folder.
func namesFile(file, rel string) bool {
	return rel != "" && strings.HasSuffix(filepath.ToSlash(file), "/"+rel)
}
