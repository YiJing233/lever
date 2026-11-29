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
