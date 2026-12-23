package tagops

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
)

type diffOpKind int

const (
	diffEqual diffOpKind = iota
	diffDelete
	diffInsert
)

type diffOp struct {
	kind   diffOpKind
	oldIdx int
	newIdx int
}

type diffLine struct {
	text  string // Exact line content (including trailing \r if CRLF, excluding \n)
	hasNL bool   // Whether this line was terminated by \n
}

// UnifiedDiff generates a git-apply-compatible unified diff with 3 lines of context.
// Returns "" when oldBytes and newBytes are byte-identical.
func UnifiedDiff(relPath string, oldBytes, newBytes []byte) string {
	if bytes.Equal(oldBytes, newBytes) {
		return ""
	}

	oldLines := splitDiffLines(oldBytes)
	newLines := splitDiffLines(newBytes)
	ops := myersDiff(oldLines, newLines)

	const ctxLines = 3
	type hunkRange struct {
		start int // index in ops (inclusive)
		end   int // index in ops (exclusive)
	}

	var hunks []hunkRange
	i := 0
	for i < len(ops) {
		if ops[i].kind == diffEqual {
			i++
			continue
		}
		hStart := i - ctxLines
		if hStart < 0 {
			hStart = 0
		}
		j := i
		for j < len(ops) {
			if ops[j].kind != diffEqual {
				j++
				continue
			}
			eqStart := j
			for j < len(ops) && ops[j].kind == diffEqual {
				j++
			}
			eqLen := j - eqStart
			if j < len(ops) && eqLen <= 2*ctxLines {
				// Merge adjacent hunks whose context overlaps or touches.
				continue
			}
			hEnd := eqStart + ctxLines
			if hEnd > len(ops) {
				hEnd = len(ops)
			}
			hunks = append(hunks, hunkRange{start: hStart, end: hEnd})
			i = j
			goto nextHunk
		}
		hunks = append(hunks, hunkRange{start: hStart, end: len(ops)})
		break
	nextHunk:
	}

	if len(hunks) == 0 {
		return ""
	}

	aPath := formatGitDiffPath("a/", relPath)
	bPath := formatGitDiffPath("b/", relPath)

	var b strings.Builder
	fmt.Fprintf(&b, "diff --git %s %s\n", aPath, bPath)
	fmt.Fprintf(&b, "--- %s\n", aPath)
	fmt.Fprintf(&b, "+++ %s\n", bPath)

	for _, h := range hunks {
		var oldStart, oldCount, newStart, newCount int
		firstOld, firstNew := -1, -1
		for k := h.start; k < h.end; k++ {
			op := ops[k]
			switch op.kind {
			case diffEqual:
				if firstOld == -1 {
					firstOld = op.oldIdx
				}
				if firstNew == -1 {
					firstNew = op.newIdx
				}
				oldCount++
				newCount++
			case diffDelete:
				if firstOld == -1 {
					firstOld = op.oldIdx
				}
				oldCount++
			case diffInsert:
				if firstNew == -1 {
					firstNew = op.newIdx
				}
				newCount++
			}
		}

		if oldCount == 0 {
			// Pure insertion: anchor at preceding old line number.
			oldStart = precedingOldLine(ops, h.start)
		} else {
			oldStart = firstOld + 1
		}
		if newCount == 0 {
			newStart = precedingNewLine(ops, h.start)
		} else {
			newStart = firstNew + 1
		}

		fmt.Fprintf(&b, "@@ -%s +%s @@\n", formatHunkRange(oldStart, oldCount), formatHunkRange(newStart, newCount))

		for k := h.start; k < h.end; k++ {
			op := ops[k]
			switch op.kind {
			case diffEqual:
				dl := oldLines[op.oldIdx]
				b.WriteByte(' ')
				b.WriteString(dl.text)
				b.WriteByte('\n')
				if !dl.hasNL {
					b.WriteString("\\ No newline at end of file\n")
				}
			case diffDelete:
				dl := oldLines[op.oldIdx]
				b.WriteByte('-')
				b.WriteString(dl.text)
				b.WriteByte('\n')
				if !dl.hasNL {
					b.WriteString("\\ No newline at end of file\n")
				}
			case diffInsert:
				dl := newLines[op.newIdx]
				b.WriteByte('+')
				b.WriteString(dl.text)
				b.WriteByte('\n')
				if !dl.hasNL {
					b.WriteString("\\ No newline at end of file\n")
				}
			}
		}
	}

	return b.String()
}

func splitDiffLines(b []byte) []diffLine {
	if len(b) == 0 {
		return nil
	}
	var out []diffLine
	pos := 0
	for pos < len(b) {
		nl := bytes.IndexByte(b[pos:], '\n')
		if nl == -1 {
			out = append(out, diffLine{text: string(b[pos:]), hasNL: false})
			break
		}
		out = append(out, diffLine{text: string(b[pos : pos+nl]), hasNL: true})
		pos += nl + 1
	}
	return out
}

func myersDiff(a, b []diffLine) []diffOp {
	n := len(a)
	m := len(b)

	// Trim common prefix and suffix lines first so edits to large files only run
	// Myers over the minimal changed middle span.
	prefixLen := 0
	for prefixLen < n && prefixLen < m && a[prefixLen] == b[prefixLen] {
		prefixLen++
	}
	suffixLen := 0
	for suffixLen < n-prefixLen && suffixLen < m-prefixLen && a[n-1-suffixLen] == b[m-1-suffixLen] {
		suffixLen++
	}

	midA := a[prefixLen : n-suffixLen]
	midB := b[prefixLen : m-suffixLen]
	midOps := myersDiffCore(midA, midB)

	ops := make([]diffOp, 0, prefixLen+len(midOps)+suffixLen)
	for i := 0; i < prefixLen; i++ {
		ops = append(ops, diffOp{kind: diffEqual, oldIdx: i, newIdx: i})
	}
	for _, op := range midOps {
		switch op.kind {
		case diffEqual:
			op.oldIdx += prefixLen
			op.newIdx += prefixLen
		case diffDelete:
			op.oldIdx += prefixLen
		case diffInsert:
			op.newIdx += prefixLen
		}
		ops = append(ops, op)
	}
	for i := 0; i < suffixLen; i++ {
		ops = append(ops, diffOp{kind: diffEqual, oldIdx: n - suffixLen + i, newIdx: m - suffixLen + i})
	}
	return ops
}

func myersDiffCore(a, b []diffLine) []diffOp {
	n := len(a)
	m := len(b)
	if n == 0 && m == 0 {
		return nil
	}
	if n == 0 {
		ops := make([]diffOp, m)
		for i := 0; i < m; i++ {
			ops[i] = diffOp{kind: diffInsert, newIdx: i}
		}
		return ops
	}
	if m == 0 {
		ops := make([]diffOp, n)
		for i := 0; i < n; i++ {
			ops[i] = diffOp{kind: diffDelete, oldIdx: i}
		}
		return ops
	}

	maxD := n + m
	offset := maxD
	v := make([]int, 2*maxD+1)
	// Store only the active diagonal window [-d..d] (2*d+1 ints) per step d -> O(D^2) memory.
	var trace [][]int

	for d := 0; d <= maxD; d++ {
		snap := make([]int, 2*d+1)
		copy(snap, v[offset-d:offset+d+1])
		trace = append(trace, snap)

		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && v[offset+k-1] < v[offset+k+1]) {
				x = v[offset+k+1]
			} else {
				x = v[offset+k-1] + 1
			}
			y := x - k
			for x < n && y < m && a[x] == b[y] {
				x++
				y++
			}
			v[offset+k] = x
			if x >= n && y >= m {
				return backtrackMyers(trace, n, m)
			}
		}
	}
	return nil
}

func backtrackMyers(trace [][]int, x, y int) []diffOp {
	var rev []diffOp
	for d := len(trace) - 1; d > 0; d-- {
		v := trace[d] // covers diagonals [-d..d]; diagonal k is at index k+d
		k := x - y
		var prevK int
		if k == -d || (k != d && v[k-1+d] < v[k+1+d]) {
			prevK = k + 1
		} else {
			prevK = k - 1
		}
		prevX := v[prevK+d]
		prevY := prevX - prevK

		for x > prevX && y > prevY {
			rev = append(rev, diffOp{kind: diffEqual, oldIdx: x - 1, newIdx: y - 1})
			x--
			y--
		}
		if x == prevX {
			rev = append(rev, diffOp{kind: diffInsert, newIdx: y - 1})
			y--
		} else {
			rev = append(rev, diffOp{kind: diffDelete, oldIdx: x - 1})
			x--
		}
	}
	for x > 0 && y > 0 {
		rev = append(rev, diffOp{kind: diffEqual, oldIdx: x - 1, newIdx: y - 1})
		x--
		y--
	}

	// Reverse into forward order.
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return rev
}

func precedingOldLine(ops []diffOp, idx int) int {
	for i := idx - 1; i >= 0; i-- {
		if ops[i].kind == diffEqual || ops[i].kind == diffDelete {
			return ops[i].oldIdx + 1
		}
	}
	return 0
}

func precedingNewLine(ops []diffOp, idx int) int {
	for i := idx - 1; i >= 0; i-- {
		if ops[i].kind == diffEqual || ops[i].kind == diffInsert {
			return ops[i].newIdx + 1
		}
	}
	return 0
}

func formatHunkRange(start, count int) string {
	if count == 1 {
		return strconv.Itoa(start)
	}
	return fmt.Sprintf("%d,%d", start, count)
}

// formatGitDiffPath formats a diff header path using Git's C-style quoting rules
// (octal escapes for control/non-ASCII bytes when quoted) so git apply always unquotes it cleanly.
func formatGitDiffPath(prefix, relPath string) string {
	full := prefix + relPath
	needsQuote := false
	for i := 0; i < len(full); i++ {
		c := full[i]
		if c < 0x20 || c == 0x7f || c == '"' || c == '\\' {
			needsQuote = true
			break
		}
	}
	if !needsQuote {
		return full
	}

	var b strings.Builder
	b.Grow(len(full) + 8)
	b.WriteByte('"')
	for i := 0; i < len(full); i++ {
		c := full[i]
		switch c {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\a':
			b.WriteString(`\a`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\v':
			b.WriteString(`\v`)
		default:
			if c < 0x20 || c >= 0x7f {
				fmt.Fprintf(&b, "\\%03o", c)
			} else {
				b.WriteByte(c)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}
