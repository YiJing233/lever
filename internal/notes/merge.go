package notes

import (
	"errors"
	"strings"

	"github.com/epiclabs-io/diff3"
)

// ErrConflict reports that both sides changed the same lines of a note.
var ErrConflict = errors.New("both copies changed the same part of the note")

// Merge performs a line-level three-way merge applying independent edits from
// base->local and base->remote. Overlapping edits or duplicate task markers
// return ErrConflict.
func Merge(base, local, remote string) (string, error) {
	base = NormalizeLineEndings(base)
	local = NormalizeLineEndings(local)
	remote = NormalizeLineEndings(remote)

	if local == base || local == remote {
		return remote, nil
	}
	if remote == base {
		return local, nil
	}

	bLines := splitMergeLines(base)
	lLines := splitMergeLines(local)
	rLines := splitMergeLines(remote)

	results := diff3.Diff3MergeWithOptions(lLines, bLines, rLines, diff3.MergeOptions{
		Algorithm:             diff3.DiffAlgorithmMyers,
		ExcludeFalseConflicts: true,
	})

	var merged []string
	for _, chunk := range results {
		if chunk.Conflict != nil {
			return "", ErrConflict
		}
		merged = append(merged, chunk.Ok...)
	}
	out := strings.Join(merged, "\n")
	if _, err := Markers(out); err != nil {
		return "", ErrConflict
	}
	return out, nil
}

func splitMergeLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// MergeText merges single scalar metadata values such as a note title or project.
func MergeText(base, local, remote string) (string, error) {
	switch {
	case local == base || local == remote:
		return remote, nil
	case remote == base:
		return local, nil
	}
	return "", ErrConflict
}
