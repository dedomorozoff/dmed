package editor

import (
	"fmt"

	"dmed/internal/agent"
	"dmed/internal/vcs"
)

// binaryChangeRows renders a binary Change for the agent review. Splitting a
// blob at '\n' — what vcs.SideBySide does — paints garbage lines and hides
// which byte actually moved; one row per changed offset names the offset and
// the old and new values instead.
func binaryChangeRows(c agent.Change) (left, right []string, rows []vcs.DiffRow) {
	orig, next := []byte(c.Orig), []byte(c.New)
	n := max(len(orig), len(next))
	for i := 0; i < n; i++ {
		switch {
		case i < len(orig) && i < len(next):
			if orig[i] == next[i] {
				continue
			}
			left = append(left, binaryByteRow(i, orig[i]))
			right = append(right, binaryByteRow(i, next[i]))
			rows = append(rows, vcs.DiffRow{Left: len(left) - 1, Right: len(right) - 1, Type: vcs.DiffModified})
		case i < len(orig):
			left = append(left, binaryByteRow(i, orig[i]))
			rows = append(rows, vcs.DiffRow{Left: len(left) - 1, Right: -1, Type: vcs.DiffDeleted})
		default:
			right = append(right, binaryByteRow(i, next[i]))
			rows = append(rows, vcs.DiffRow{Left: -1, Right: len(right) - 1, Type: vcs.DiffAdded})
		}
	}
	if len(rows) == 0 {
		// A series with no differing byte still needs one row: an empty
		// review screen reads as a broken panel, not as "nothing changed".
		left = append(left, "no byte differs")
		right = append(right, "no byte differs")
		rows = append(rows, vcs.DiffRow{Left: 0, Right: 0, Type: vcs.DiffNone})
	}
	return left, right, rows
}

// binaryByteRow is one offset line: the offset, the byte in hex and its
// printable form, matching what the hex grid shows.
func binaryByteRow(offset int, b byte) string {
	return fmt.Sprintf("%08x  %02x  %s", offset, b, byteASCII(b))
}

// byteASCII is the printable form of a byte, the same rule the hex grid uses.
func byteASCII(b byte) string {
	if b >= 0x20 && b <= 0x7e {
		return string(rune(b))
	}
	return "."
}
