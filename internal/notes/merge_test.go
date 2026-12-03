package notes

import (
	"encoding/json"
	"errors"
	"testing"
)

func doc(t *testing.T, raw string) []Node {
	t.Helper()
	blocks, _, err := ParseContent(json.RawMessage(`{"type":"doc","content":` + raw + `}`))
	if err != nil {
		t.Fatal(err)
	}
	return blocks
}

func para(text string) string {
	return `{"type":"paragraph","content":[{"type":"text","text":"` + text + `"}]}`
}

func task(id, text string, done bool) string {
	d := "false"
	if done {
		d = "true"
	}
	return `{"type":"paragraph","attrs":{"taskId":"` + id + `","done":` + d + `},"content":[{"type":"text","text":"` + text + `"}]}`
}

func list(items ...string) string {
	out := `{"type":"bulletList","content":[`
	for i, item := range items {
		if i > 0 {
			out += ","
		}
		out += `{"type":"listItem","content":[` + item + `]}`
	}
	return out + `]}`
}

const (
	t1 = "11111111-1111-4111-8111-111111111111"
	t2 = "22222222-2222-4222-8222-222222222222"
)

func TestMerge(t *testing.T) {
	cases := []struct {
		name, base, local, remote, want string
		conflict                        bool
	}{
		{
			name:   "separate paragraphs",
			base:   "[" + para("a") + "," + para("b") + "," + para("c") + "]",
			local:  "[" + para("A") + "," + para("b") + "," + para("c") + "," + para("d") + "]",
			remote: "[" + para("a") + "," + para("b") + "," + para("C") + "]",
			want:   "[" + para("A") + "," + para("b") + "," + para("C") + "," + para("d") + "]",
		},
		{
			name:     "same paragraph",
			base:     "[" + para("a") + "]",
			local:    "[" + para("x") + "]",
			remote:   "[" + para("y") + "]",
			conflict: true,
		},
		{
			name:   "items in one list",
			base:   "[" + list(task(t1, "one", false), task(t2, "two", false)) + "]",
			local:  "[" + list(task(t1, "one", true), task(t2, "two", false)) + "]",
			remote: "[" + list(task(t1, "one", false), task(t2, "two!", false)) + "]",
			want:   "[" + list(task(t1, "one", true), task(t2, "two!", false)) + "]",
		},
		{
			name:   "completion and wording of one task",
			base:   "[" + task(t1, "one", false) + "]",
			local:  "[" + task(t1, "one", true) + "]",
			remote: "[" + task(t1, "first", false) + "]",
			want:   "[" + task(t1, "first", true) + "]",
		},
		{
			name:     "same task added twice",
			base:     "[" + para("a") + "]",
			local:    "[" + para("a") + "," + task(t1, "x", false) + "]",
			remote:   "[" + task(t1, "y", false) + "," + para("a") + "]",
			conflict: true,
		},
		{
			name:   "adjacent blocks edited plus append",
			base:   "[" + para("a") + "," + para("b") + "]",
			local:  "[" + para("A") + "," + para("b") + "," + para("c") + "]",
			remote: "[" + para("a") + "," + para("B") + "]",
			want:   "[" + para("A") + "," + para("B") + "," + para("c") + "]",
		},
		{
			name:   "task anchored across edit and sibling insertion",
			base:   "[" + task(t1, "one", false) + "]",
			local:  "[" + task(t1, "one", true) + "," + para("extra") + "]",
			remote: "[" + task(t1, "first", false) + "]",
			want:   "[" + task(t1, "first", true) + "," + para("extra") + "]",
		},
		{
			name:   "task list item anchored across checkbox edit and sibling insertion",
			base:   "[" + list(task(t1, "one", false)) + "]",
			local:  "[" + list(task(t1, "one", true), para("added")) + "]",
			remote: "[" + list(task(t1, "renamed", false)) + "]",
			want:   "[" + list(task(t1, "renamed", true), para("added")) + "]",
		},
		{
			name:   "disjoint attributes on same paragraph",
			base:   `[{"type":"paragraph","attrs":{"taskId":"` + t1 + `","done":false},"content":[{"type":"text","text":"work"}]}]`,
			local:  `[{"type":"paragraph","attrs":{"taskId":"` + t1 + `","done":true},"content":[{"type":"text","text":"work"}]}]`,
			remote: `[{"type":"paragraph","attrs":{"taskId":"` + t1 + `","done":false,"textAlign":"center"},"content":[{"type":"text","text":"work"}]}]`,
			want:   `[{"type":"paragraph","attrs":{"taskId":"` + t1 + `","done":true,"textAlign":"center"},"content":[{"type":"text","text":"work"}]}]`,
		},
		{
			name:   "nested list item checkbox and sub-list concurrent edits",
			base:   `[{"type":"bulletList","content":[{"type":"listItem","content":[` + task(t1, "parent", false) + `,` + list(para("sub")) + `]}]}]`,
			local:  `[{"type":"bulletList","content":[{"type":"listItem","content":[` + task(t1, "parent", true) + `,` + list(para("sub")) + `]}]}]`,
			remote: `[{"type":"bulletList","content":[{"type":"listItem","content":[` + task(t1, "parent", false) + `,` + list(para("sub edited")) + `]}]}]`,
			want:   `[{"type":"bulletList","content":[{"type":"listItem","content":[` + task(t1, "parent", true) + `,` + list(para("sub edited")) + `]}]}]`,
		},
		{
			name:   "identical concurrent insertion deduplicates",
			base:   "[" + para("a") + "]",
			local:  "[" + para("a") + "," + para("same") + "]",
			remote: "[" + para("a") + "," + para("same") + "]",
			want:   "[" + para("a") + "," + para("same") + "]",
		},
		{
			name:     "delete versus edit conflicts",
			base:     "[" + para("a") + "," + para("b") + "]",
			local:    "[" + para("b") + "]",
			remote:   "[" + para("A") + "," + para("b") + "]",
			conflict: true,
		},
		{
			name:   "both delete same block",
			base:   "[" + para("a") + "," + para("b") + "]",
			local:  "[" + para("b") + "]",
			remote: "[" + para("b") + "]",
			want:   "[" + para("b") + "]",
		},
		{
			name:   "table disjoint cell edits",
			base:   `[{"type":"table","content":[{"type":"tableRow","content":[{"type":"tableCell","content":[` + para("c1") + `]},{"type":"tableCell","content":[` + para("c2") + `]}]}]}]`,
			local:  `[{"type":"table","content":[{"type":"tableRow","content":[{"type":"tableCell","content":[` + para("C1") + `]},{"type":"tableCell","content":[` + para("c2") + `]}]}]}]`,
			remote: `[{"type":"table","content":[{"type":"tableRow","content":[{"type":"tableCell","content":[` + para("c1") + `]},{"type":"tableCell","content":[` + para("C2") + `]}]}]}]`,
			want:   `[{"type":"table","content":[{"type":"tableRow","content":[{"type":"tableCell","content":[` + para("C1") + `]},{"type":"tableCell","content":[` + para("C2") + `]}]}]}]`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := Merge(doc(t, c.base), doc(t, c.local), doc(t, c.remote))
			if c.conflict {
				if !errors.Is(err, ErrConflict) {
					t.Fatalf("got %v, want conflict", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if canonical(got) != canonical(doc(t, c.want)) {
				t.Fatalf("got %s", canonical(got))
			}
		})
	}
}
