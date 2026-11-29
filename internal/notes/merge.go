package notes

import (
	"encoding/json"
	"errors"
)

// ErrConflict reports that both sides changed the same part of a note.
var ErrConflict = errors.New("both copies changed the same part of the note")

// Merge applies the independent changes from base→local and base→remote.
// Block lists are aligned recursively, so edits to different paragraphs,
// list items or table cells combine. Overlapping edits return ErrConflict.
func Merge(base, local, remote []Node) ([]Node, error) {
	merged, err := mergeList(base, local, remote)
	if err != nil {
		return nil, err
	}
	if _, err := Markers(merged); err != nil {
		return nil, ErrConflict
	}
	return merged, nil
}

// MergeText merges single values such as a note title.
func MergeText(base, local, remote string) (string, error) {
	switch {
	case local == base || local == remote:
		return remote, nil
	case remote == base:
		return local, nil
	}
	return "", ErrConflict
}

func canonical(v any) string {
	raw, _ := json.Marshal(v)
	var generic any
	_ = json.Unmarshal(raw, &generic)
	// Encoding a decoded value sorts object keys.
	raw, _ = json.Marshal(generic)
	return string(raw)
}

func keys(nodes []Node) []string {
	out := make([]string, len(nodes))
	for i, node := range nodes {
		out[i] = canonical(node)
	}
	return out
}

// lcs returns, for each index in a, the matched index in b or -1.
func lcs(a, b []string) []int {
	n, m := len(a), len(b)
	table := make([][]int, n+1)
	for i := range table {
		table[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				table[i][j] = table[i+1][j+1] + 1
			} else {
				table[i][j] = max(table[i+1][j], table[i][j+1])
			}
		}
	}
	match := make([]int, n)
	for i, j := 0, 0; i < n; {
		switch {
		case j < m && a[i] == b[j]:
			match[i] = j
			i++
			j++
		case j < m && table[i][j+1] >= table[i+1][j]:
			j++
		default:
			match[i] = -1
			i++
		}
	}
	return match
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// mergeList is a diff3 over node lists. Unchanged base nodes present in both
// copies split the lists into chunks that are resolved independently.
func mergeList(base, local, remote []Node) ([]Node, error) {
	bk, lk, rk := keys(base), keys(local), keys(remote)
	toLocal, toRemote := lcs(bk, lk), lcs(bk, rk)
	var out []Node
	b, l, r := 0, 0, 0
	for {
		next := b
		for next < len(base) && (toLocal[next] < l || toRemote[next] < r) {
			next++
		}
		le, re := len(local), len(remote)
		if next < len(base) {
			le, re = toLocal[next], toRemote[next]
		}
		chunk, err := mergeChunk(base[b:next], local[l:le], remote[r:re], bk[b:next], lk[l:le], rk[r:re])
		if err != nil {
			return nil, err
		}
		out = append(out, chunk...)
		if next == len(base) {
			return out, nil
		}
		out = append(out, local[le])
		b, l, r = next+1, le+1, re+1
	}
}

func mergeChunk(base, local, remote []Node, bk, lk, rk []string) ([]Node, error) {
	switch {
	case equal(lk, bk) || equal(lk, rk):
		return remote, nil
	case equal(rk, bk):
		return local, nil
	case len(base) == len(local) && len(base) == len(remote):
		out := make([]Node, len(base))
		for i := range base {
			node, err := mergeNode(base[i], local[i], remote[i])
			if err != nil {
				return nil, err
			}
			out[i] = node
		}
		return out, nil
	case len(base) == 0:
		// Both copies added blocks at the same place. Keep both.
		return append(append([]Node{}, local...), remote...), nil
	}
	// One copy only added blocks around the unchanged base, as when a new
	// paragraph follows one edited on the other device.
	if at := contains(lk, bk); at >= 0 {
		return append(append(append([]Node{}, local[:at]...), remote...), local[at+len(base):]...), nil
	}
	if at := contains(rk, bk); at >= 0 {
		return append(append(append([]Node{}, remote[:at]...), local...), remote[at+len(base):]...), nil
	}
	return nil, ErrConflict
}

func contains(side, base []string) int {
	for at := 0; at+len(base) <= len(side); at++ {
		if equal(side[at:at+len(base)], base) {
			return at
		}
	}
	return -1
}

func pick[T any](base, local, remote T) (T, error) {
	b, l, r := canonical(base), canonical(local), canonical(remote)
	switch {
	case l == b || l == r:
		return remote, nil
	case r == b:
		return local, nil
	}
	return local, ErrConflict
}

// Text blocks are merged as a unit; their inline content is not aligned.
var textBlocks = map[string]bool{"paragraph": true, "heading": true, "codeBlock": true}

func mergeNode(base, local, remote Node) (Node, error) {
	if base.Type != local.Type || base.Type != remote.Type {
		return Node{}, ErrConflict
	}
	out := Node{Type: base.Type}
	var err error
	if out.Attrs, err = pick(base.Attrs, local.Attrs, remote.Attrs); err != nil {
		return Node{}, err
	}
	if out.Marks, err = pick(base.Marks, local.Marks, remote.Marks); err != nil {
		return Node{}, err
	}
	if out.Text, err = pick(base.Text, local.Text, remote.Text); err != nil {
		return Node{}, err
	}
	if textBlocks[base.Type] {
		out.Content, err = pick(base.Content, local.Content, remote.Content)
	} else {
		out.Content, err = mergeList(base.Content, local.Content, remote.Content)
	}
	return out, err
}
