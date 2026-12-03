package notes

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
)

// ErrConflict reports that both sides changed the same part of a note.
var ErrConflict = errors.New("both copies changed the same part of the note")

// Merge applies the independent changes from base→local and base→remote.
// Block lists are aligned recursively using interval diff3 and stable taskId
// anchors, so edits to different paragraphs, list items, table cells or node
// attributes combine. Overlapping edits return ErrConflict.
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

// editHunk describes replacing base[bFrom:bTo] with side[sFrom:sTo].
type editHunk struct {
	bFrom, bTo int
	sFrom, sTo int
}

func diffHunks(match []int, baseLen, sideLen int) []editHunk {
	var hunks []editHunk
	bCur, sCur := 0, 0
	for bi := 0; bi <= baseLen; bi++ {
		if bi < baseLen && match[bi] < 0 {
			continue
		}
		si := sideLen
		if bi < baseLen {
			si = match[bi]
		}
		if bCur != bi || sCur != si {
			hunks = append(hunks, editHunk{bFrom: bCur, bTo: bi, sFrom: sCur, sTo: si})
		}
		bCur, sCur = bi+1, si+1
	}
	return hunks
}

func hunksOverlap(a, b editHunk) bool {
	if a.bFrom == a.bTo && b.bFrom == b.bTo {
		return a.bFrom == b.bFrom
	}
	if a.bFrom == a.bTo {
		return a.bFrom > b.bFrom && a.bFrom < b.bTo
	}
	if b.bFrom == b.bTo {
		return b.bFrom > a.bFrom && b.bFrom < a.bTo
	}
	return max(a.bFrom, b.bFrom) < min(a.bTo, b.bTo)
}

func hunkBefore(a, b editHunk) bool {
	if a.bFrom != b.bFrom {
		return a.bFrom < b.bFrom
	}
	return a.bTo < b.bTo
}

// mergeList is an interval-based diff3 over node lists. Disjoint edit hunks
// from local and remote apply independently; overlapping spans are resolved
// recursively via mergeChunk.
func mergeList(base, local, remote []Node) ([]Node, error) {
	bk, lk, rk := keys(base), keys(local), keys(remote)
	if equal(lk, bk) || equal(lk, rk) {
		return append([]Node(nil), remote...), nil
	}
	if equal(rk, bk) {
		return append([]Node(nil), local...), nil
	}
	lHunks := diffHunks(lcs(bk, lk), len(base), len(local))
	rHunks := diffHunks(lcs(bk, rk), len(base), len(remote))

	var out []Node
	bCur, lCur, rCur := 0, 0, 0
	li, ri := 0, 0

	emitBase := func(to int) {
		if to > bCur {
			d := to - bCur
			out = append(out, base[bCur:to]...)
			bCur = to
			lCur += d
			rCur += d
		}
	}

	for li < len(lHunks) || ri < len(rHunks) {
		switch {
		case ri >= len(rHunks):
			lh := lHunks[li]
			emitBase(lh.bFrom)
			out = append(out, local[lh.sFrom:lh.sTo]...)
			bCur = lh.bTo
			lCur = lh.sTo
			rCur += lh.bTo - lh.bFrom
			li++
		case li >= len(lHunks):
			rh := rHunks[ri]
			emitBase(rh.bFrom)
			out = append(out, remote[rh.sFrom:rh.sTo]...)
			bCur = rh.bTo
			lCur += rh.bTo - rh.bFrom
			rCur = rh.sTo
			ri++
		case !hunksOverlap(lHunks[li], rHunks[ri]) && hunkBefore(lHunks[li], rHunks[ri]):
			lh := lHunks[li]
			emitBase(lh.bFrom)
			out = append(out, local[lh.sFrom:lh.sTo]...)
			bCur = lh.bTo
			lCur = lh.sTo
			rCur += lh.bTo - lh.bFrom
			li++
		case !hunksOverlap(lHunks[li], rHunks[ri]):
			rh := rHunks[ri]
			emitBase(rh.bFrom)
			out = append(out, remote[rh.sFrom:rh.sTo]...)
			bCur = rh.bTo
			lCur += rh.bTo - rh.bFrom
			rCur = rh.sTo
			ri++
		default:
			// Coalesce all transitively overlapping hunks into one base span.
			spanFrom := min(lHunks[li].bFrom, rHunks[ri].bFrom)
			spanTo := max(lHunks[li].bTo, rHunks[ri].bTo)
			emitBase(spanFrom)
			lStart, rStart := lCur, rCur
			lastL, lastR := -1, -1
			for {
				extended := false
				for li < len(lHunks) && hunksOverlap(editHunk{bFrom: spanFrom, bTo: spanTo}, lHunks[li]) {
					if lHunks[li].bTo > spanTo {
						spanTo = lHunks[li].bTo
						extended = true
					}
					lastL = li
					li++
				}
				for ri < len(rHunks) && hunksOverlap(editHunk{bFrom: spanFrom, bTo: spanTo}, rHunks[ri]) {
					if rHunks[ri].bTo > spanTo {
						spanTo = rHunks[ri].bTo
						extended = true
					}
					lastR = ri
					ri++
				}
				if !extended {
					break
				}
			}
			lEnd := lStart + (spanTo - spanFrom)
			if lastL >= 0 {
				lEnd = lHunks[lastL].sTo + (spanTo - lHunks[lastL].bTo)
			}
			rEnd := rStart + (spanTo - spanFrom)
			if lastR >= 0 {
				rEnd = rHunks[lastR].sTo + (spanTo - rHunks[lastR].bTo)
			}
			chunk, err := mergeChunk(
				base[spanFrom:spanTo], local[lStart:lEnd], remote[rStart:rEnd],
				bk[spanFrom:spanTo], lk[lStart:lEnd], rk[rStart:rEnd],
			)
			if err != nil {
				return nil, err
			}
			out = append(out, chunk...)
			bCur, lCur, rCur = spanTo, lEnd, rEnd
		}
	}
	emitBase(len(base))
	return out, nil
}

// blockAnchor extracts a stable identity key for task paragraphs and task list items
// so concurrent edits to a task and insertions/deletions around it can still align.
func blockAnchor(node Node) string {
	switch node.Type {
	case "paragraph":
		if id := nodeTaskID(node); id != "" {
			return "p:" + id
		}
	case "listItem":
		if len(node.Content) > 0 && node.Content[0].Type == "paragraph" {
			if id := nodeTaskID(node.Content[0]); id != "" {
				return "li:" + id
			}
		}
	}
	return ""
}

func nodeTaskID(node Node) string {
	if len(node.Attrs) == 0 {
		return ""
	}
	var attrs struct {
		TaskID string `json:"taskId"`
	}
	if json.Unmarshal(node.Attrs, &attrs) != nil {
		return ""
	}
	return attrs.TaskID
}

func anchorKeys(nodes []Node, shared map[string]bool, prefix string) []string {
	out := make([]string, len(nodes))
	for i, n := range nodes {
		if id := blockAnchor(n); id != "" && shared[id] {
			out[i] = id
		} else {
			// Unique sentinel so unanchored nodes never match across sides.
			out[i] = prefix + strconv.Itoa(i)
		}
	}
	return out
}

func mergeChunkByAnchors(base, local, remote []Node, bk, lk, rk []string) ([]Node, bool, error) {
	if len(base) == 0 || (len(base) == 1 && len(local) == 1 && len(remote) == 1) {
		return nil, false, nil
	}
	count := func(nodes []Node) map[string]int {
		m := map[string]int{}
		for _, n := range nodes {
			if id := blockAnchor(n); id != "" {
				m[id]++
			}
		}
		return m
	}
	bc, lc, rc := count(base), count(local), count(remote)
	shared := map[string]bool{}
	for id, n := range bc {
		if n == 1 && lc[id] == 1 && rc[id] == 1 {
			shared[id] = true
		}
	}
	if len(shared) == 0 {
		return nil, false, nil
	}
	ba := anchorKeys(base, shared, "\x00b:")
	la := anchorKeys(local, shared, "\x00l:")
	ra := anchorKeys(remote, shared, "\x00r:")
	toLocal := lcs(ba, la)
	toRemote := lcs(ba, ra)

	var out []Node
	b, l, r := 0, 0, 0
	matchedAny := false
	for {
		next := b
		for next < len(base) && (!shared[ba[next]] || toLocal[next] < l || toRemote[next] < r) {
			next++
		}
		if next == len(base) {
			if !matchedAny {
				return nil, false, nil
			}
			tail, err := mergeChunk(base[b:], local[l:], remote[r:], bk[b:], lk[l:], rk[r:])
			if err != nil {
				return nil, true, err
			}
			out = append(out, tail...)
			return out, true, nil
		}
		matchedAny = true
		le, re := toLocal[next], toRemote[next]
		gap, err := mergeChunk(base[b:next], local[l:le], remote[r:re], bk[b:next], lk[l:le], rk[r:re])
		if err != nil {
			return nil, true, err
		}
		out = append(out, gap...)
		merged, err := mergeNode(base[next], local[le], remote[re])
		if err != nil {
			return nil, true, err
		}
		out = append(out, merged)
		b, l, r = next+1, le+1, re+1
	}
}

func mergeChunk(base, local, remote []Node, bk, lk, rk []string) ([]Node, error) {
	switch {
	case equal(lk, bk) || equal(lk, rk):
		return append([]Node(nil), remote...), nil
	case equal(rk, bk):
		return append([]Node(nil), local...), nil
	case len(base) == 0:
		// Both copies added blocks at the same place. Keep both.
		return append(append([]Node(nil), local...), remote...), nil
	}
	if anchored, ok, err := mergeChunkByAnchors(base, local, remote, bk, lk, rk); ok {
		return anchored, err
	}
	if len(base) == len(local) && len(base) == len(remote) {
		out := make([]Node, len(base))
		for i := range base {
			node, err := mergeNode(base[i], local[i], remote[i])
			if err != nil {
				return nil, err
			}
			out[i] = node
		}
		return out, nil
	}
	// One copy only added blocks around the unchanged base, as when a new
	// paragraph follows one edited on the other device.
	if at := contains(lk, bk); at >= 0 {
		return append(append(append([]Node(nil), local[:at]...), remote...), local[at+len(base):]...), nil
	}
	if at := contains(rk, bk); at >= 0 {
		return append(append(append([]Node(nil), remote[:at]...), local...), remote[at+len(base):]...), nil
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

func parseAttrMap(attrs Attributes) (map[string]json.RawMessage, error) {
	trimmed := bytes.TrimSpace(attrs)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return map[string]json.RawMessage{}, nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &m); err != nil {
		return nil, err
	}
	if m == nil {
		return map[string]json.RawMessage{}, nil
	}
	return m, nil
}

func mergeAttrs(base, local, remote Attributes) (Attributes, error) {
	b, l, r := canonical(base), canonical(local), canonical(remote)
	switch {
	case l == b || l == r:
		return remote, nil
	case r == b:
		return local, nil
	}
	bm, err := parseAttrMap(base)
	if err != nil {
		return nil, ErrConflict
	}
	lm, err := parseAttrMap(local)
	if err != nil {
		return nil, ErrConflict
	}
	rm, err := parseAttrMap(remote)
	if err != nil {
		return nil, ErrConflict
	}
	allKeys := map[string]struct{}{}
	for k := range bm {
		allKeys[k] = struct{}{}
	}
	for k := range lm {
		allKeys[k] = struct{}{}
	}
	for k := range rm {
		allKeys[k] = struct{}{}
	}
	out := map[string]json.RawMessage{}
	keySig := func(m map[string]json.RawMessage, k string) (string, bool) {
		v, ok := m[k]
		if !ok {
			return "", false
		}
		return canonical(v), true
	}
	for k := range allKeys {
		bc, bOk := keySig(bm, k)
		lc, lOk := keySig(lm, k)
		rc, rOk := keySig(rm, k)
		switch {
		case (lOk == bOk && lc == bc) || (lOk == rOk && lc == rc):
			if rOk {
				out[k] = rm[k]
			}
		case rOk == bOk && rc == bc:
			if lOk {
				out[k] = lm[k]
			}
		default:
			return nil, ErrConflict
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	return Attributes(raw), nil
}

// Text blocks are merged as a unit; their inline content is not aligned.
var textBlocks = map[string]bool{"paragraph": true, "heading": true, "codeBlock": true}

func mergeNode(base, local, remote Node) (Node, error) {
	if base.Type != local.Type || base.Type != remote.Type {
		return Node{}, ErrConflict
	}
	out := Node{Type: base.Type}
	var err error
	if out.Attrs, err = mergeAttrs(base.Attrs, local.Attrs, remote.Attrs); err != nil {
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
