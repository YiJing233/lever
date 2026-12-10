package notes

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// LegacyXMLBackupDir stores original v0.4.0 XML notes after one-time migration.
const LegacyXMLBackupDir = ".lever-legacy-xml-backup"

type legacyNode struct {
	Type    string          `xml:"type,attr"`
	Attrs   json.RawMessage `xml:"attrs,attr,omitempty"`
	Marks   []legacyMark    `xml:"mark"`
	Text    string          `xml:"text,omitempty"`
	Content []legacyNode    `xml:"node"`
}

type legacyMark struct {
	Type  string          `xml:"type,attr"`
	Attrs json.RawMessage `xml:"attrs,attr,omitempty"`
}

type legacyXMLFile struct {
	XMLName xml.Name     `xml:"lever-note"`
	Format  int          `xml:"format,attr"`
	ID      string       `xml:"id,attr"`
	Title   string       `xml:"title"`
	Project string       `xml:"project,omitempty"`
	Blocks  []legacyNode `xml:"body>block"`
}

// LegacyXMLToDocument parses a v0.4.0 `<lever-note format="1">` XML file and
// converts it losslessly to a standard Markdown Document.
func LegacyXMLToDocument(source string) (Document, error) {
	var saved legacyXMLFile
	dec := xml.NewDecoder(strings.NewReader(source))
	if err := dec.Decode(&saved); err != nil {
		return Document{}, err
	}
	for {
		token, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if c, ok := token.(xml.CharData); err != nil || !ok || len(bytes.TrimSpace(c)) != 0 {
			return Document{}, errors.New("unexpected content after legacy XML note")
		}
	}
	if saved.Format != 1 || !IDPattern.MatchString(saved.ID) || len(saved.Blocks) == 0 {
		return Document{}, fmt.Errorf("invalid legacy Lever XML note or unsupported format %d", saved.Format)
	}
	md := strings.TrimSpace(renderLegacyBlocks(saved.Blocks, ""))
	return Document{
		ID:       saved.ID,
		Title:    strings.TrimSpace(saved.Title),
		Project:  strings.TrimSpace(saved.Project),
		Markdown: md,
	}, nil
}

// MigrateLegacyXMLDir walks root (including .lever-archive and .lever-trash)
// and converts any v0.4.0 `.xml` Lever notes into `.md` files, moving the
// originals into `.lever-legacy-xml-backup/` so no user data is deleted.
func MigrateLegacyXMLDir(root string) (int, error) {
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return 0, nil
	}
	// Index existing Markdown note IDs to ensure migration is strictly idempotent.
	existingIDs := map[string]bool{}
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.IsDir() {
			name := d.Name()
			if path != root && (name == LegacyXMLBackupDir || strings.HasSuffix(name, ".assets") || name == ".assets") {
				return fs.SkipDir
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		if ext != ".md" && ext != ".markdown" {
			return nil
		}
		raw, rErr := os.ReadFile(path)
		if rErr != nil {
			return nil
		}
		rel, rErr := filepath.Rel(root, path)
		if rErr != nil {
			return nil
		}
		if doc, dErr := Decode(filepath.ToSlash(rel), string(raw)); dErr == nil && doc.ID != "" {
			existingIDs[doc.ID] = true
		}
		return nil
	})

	var xmlPaths []string
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.IsDir() {
			name := d.Name()
			if path != root && (name == LegacyXMLBackupDir || name == ".assets" || strings.HasSuffix(name, ".assets")) {
				return fs.SkipDir
			}
			if filepath.Dir(path) == root && strings.HasPrefix(name, ".") && name != ".lever-archive" && name != ".lever-trash" {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		if strings.EqualFold(filepath.Ext(path), ".xml") {
			xmlPaths = append(xmlPaths, path)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}

	migrated := 0
	for _, xmlPath := range xmlPaths {
		raw, err := os.ReadFile(xmlPath)
		if err != nil {
			continue
		}
		doc, err := LegacyXMLToDocument(string(raw))
		if err != nil {
			// Not a valid Lever XML note; leave untouched.
			continue
		}
		rel, err := filepath.Rel(root, xmlPath)
		if err != nil {
			continue
		}
		if !existingIDs[doc.ID] {
			encoded, err := Encode(doc)
			if err != nil {
				continue
			}
			baseNoExt := strings.TrimSuffix(rel, filepath.Ext(rel))
			var targetPath string
			for n := 1; ; n++ {
				cand := baseNoExt + ".md"
				if n > 1 {
					cand = fmt.Sprintf("%s %d.md", baseNoExt, n)
				}
				full := filepath.Join(root, cand)
				if _, statErr := os.Lstat(full); errors.Is(statErr, os.ErrNotExist) {
					targetPath = full
					break
				}
			}
			if err := writeFileAtomic(targetPath, []byte(encoded)); err != nil {
				return migrated, err
			}
			existingIDs[doc.ID] = true
			migrated++
		}
		backupRel := filepath.Join(LegacyXMLBackupDir, rel)
		backupPath := filepath.Join(root, backupRel)
		if err := os.MkdirAll(filepath.Dir(backupPath), 0700); err != nil {
			return migrated, err
		}
		if _, statErr := os.Lstat(backupPath); statErr == nil {
			// Backup already exists; pick unique name to avoid clobbering.
			ext := filepath.Ext(backupPath)
			stem := strings.TrimSuffix(backupPath, ext)
			for n := 2; ; n++ {
				cand := fmt.Sprintf("%s %d%s", stem, n, ext)
				if _, sErr := os.Lstat(cand); errors.Is(sErr, os.ErrNotExist) {
					backupPath = cand
					break
				}
			}
		}
		if err := os.Rename(xmlPath, backupPath); err != nil {
			return migrated, err
		}
	}
	return migrated, nil
}

func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".lever-note-migrate-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, 0600); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func renderLegacyBlocks(blocks []legacyNode, indent string) string {
	var parts []string
	for _, b := range blocks {
		rendered := renderLegacyBlock(b, indent)
		if rendered != "" {
			parts = append(parts, rendered)
		}
	}
	return strings.Join(parts, "\n\n")
}

func renderLegacyBlock(node legacyNode, indent string) string {
	switch node.Type {
	case "paragraph":
		text := renderLegacyInlines(node.Content)
		var attrs struct {
			TaskID string `json:"taskId"`
			Done   bool   `json:"done"`
		}
		if len(node.Attrs) > 0 {
			_ = json.Unmarshal(node.Attrs, &attrs)
		}
		if attrs.TaskID != "" && IDPattern.MatchString(attrs.TaskID) {
			box := "[ ]"
			if attrs.Done {
				box = "[x]"
			}
			line := indent + "- " + box + " " + text
			if text == "" {
				line = indent + "- " + box
			}
			return line + " <!-- lever:task=" + attrs.TaskID + " -->"
		}
		if text == "" {
			return ""
		}
		return indentLines(text, indent)

	case "heading":
		var attrs struct {
			Level int `json:"level"`
		}
		_ = json.Unmarshal(node.Attrs, &attrs)
		if attrs.Level < 1 || attrs.Level > 6 {
			attrs.Level = 1
		}
		text := renderLegacyInlines(node.Content)
		return indent + strings.Repeat("#", attrs.Level) + " " + text

	case "bulletList":
		return renderLegacyList(node.Content, indent, false, 1)

	case "orderedList":
		var attrs struct {
			Start int `json:"start"`
		}
		_ = json.Unmarshal(node.Attrs, &attrs)
		if attrs.Start < 1 {
			attrs.Start = 1
		}
		return renderLegacyList(node.Content, indent, true, attrs.Start)

	case "blockquote":
		inner := renderLegacyBlocks(node.Content, "")
		if inner == "" {
			return indent + ">"
		}
		return prefixLines(inner, indent+"> ")

	case "callout":
		var attrs struct {
			Tone string `json:"tone"`
		}
		_ = json.Unmarshal(node.Attrs, &attrs)
		alert := "NOTE"
		switch attrs.Tone {
		case "green":
			alert = "TIP"
		case "yellow":
			alert = "WARNING"
		case "red":
			alert = "CAUTION"
		case "purple":
			alert = "IMPORTANT"
		}
		inner := renderLegacyBlocks(node.Content, "")
		if inner == "" {
			return indent + "> [!" + alert + "]"
		}
		return indent + "> [!" + alert + "]\n" + prefixLines(inner, indent+"> ")

	case "columns":
		var cols []string
		for _, col := range node.Content {
			if s := renderLegacyBlocks(col.Content, indent); s != "" {
				cols = append(cols, s)
			}
		}
		return strings.Join(cols, "\n\n")

	case "noteColumn":
		return renderLegacyBlocks(node.Content, indent)

	case "codeBlock":
		var attrs struct {
			Language string `json:"language"`
		}
		_ = json.Unmarshal(node.Attrs, &attrs)
		var code strings.Builder
		for _, child := range node.Content {
			code.WriteString(child.Text)
		}
		body := code.String()
		fence := "```"
		for strings.Contains(body, fence) {
			fence += "`"
		}
		lang := strings.TrimSpace(attrs.Language)
		header := indent + fence + lang
		footer := indent + fence
		if body == "" {
			return header + "\n" + footer
		}
		return header + "\n" + indentLines(body, indent) + "\n" + footer

	case "horizontalRule":
		return indent + "---"

	case "table":
		return renderLegacyTable(node, indent)

	case "noteAsset":
		var attrs struct {
			Path    string  `json:"path"`
			Name    string  `json:"name"`
			Caption string  `json:"caption"`
			Image   bool    `json:"image"`
			Width   float64 `json:"width"`
			Align   string  `json:"align"`
		}
		_ = json.Unmarshal(node.Attrs, &attrs)
		if attrs.Path == "" {
			return ""
		}
		label := escapeLinkLabel(attrs.Name)
		if attrs.Image {
			if label == "" {
				label = "image"
			}
			var meta []string
			if attrs.Width > 0 {
				meta = append(meta, fmt.Sprintf("%d", int(attrs.Width+0.5)))
			}
			if attrs.Align == "center" || attrs.Align == "right" {
				meta = append(meta, attrs.Align)
			}
			if len(meta) > 0 {
				label += "|" + strings.Join(meta, "|")
			}
			titlePart := ""
			if capText := strings.TrimSpace(attrs.Caption); capText != "" {
				titlePart = ` "` + strings.ReplaceAll(strings.ReplaceAll(capText, `\`, `\\`), `"`, `\"`) + `"`
			}
			return indent + "![" + label + "](" + attrs.Path + titlePart + ")"
		}
		if label == "" {
			label = attrs.Path
		}
		return indent + "[" + label + "](" + attrs.Path + ")"

	case "noteWhiteboard":
		var attrs struct {
			Title       string `json:"title"`
			ScenePath   string `json:"scenePath"`
			PreviewPath string `json:"previewPath"`
		}
		_ = json.Unmarshal(node.Attrs, &attrs)
		title := escapeLinkLabel(attrs.Title)
		if title == "" {
			title = "Drawnix"
		}
		if attrs.ScenePath == "" {
			return indent + title
		}
		if attrs.PreviewPath != "" {
			return indent + "[![" + title + "](" + attrs.PreviewPath + ")](" + attrs.ScenePath + ")"
		}
		return indent + "[" + title + ".drawnix](" + attrs.ScenePath + ")"

	default:
		if len(node.Content) > 0 {
			return renderLegacyBlocks(node.Content, indent)
		}
		return indent + node.Text
	}
}

func renderLegacyList(items []legacyNode, indent string, ordered bool, start int) string {
	var out []string
	for idx, item := range items {
		prefix := "- "
		if ordered {
			prefix = fmt.Sprintf("%d. ", start+idx)
		}
		childIndent := indent + strings.Repeat(" ", len(prefix))
		if len(item.Content) == 0 {
			out = append(out, indent+strings.TrimRight(prefix, " "))
			continue
		}
		first := item.Content[0]
		var firstLine string
		if first.Type == "paragraph" {
			text := renderLegacyInlines(first.Content)
			var attrs struct {
				TaskID string `json:"taskId"`
				Done   bool   `json:"done"`
			}
			if len(first.Attrs) > 0 {
				_ = json.Unmarshal(first.Attrs, &attrs)
			}
			if attrs.TaskID != "" && IDPattern.MatchString(attrs.TaskID) {
				box := "[ ]"
				if attrs.Done {
					box = "[x]"
				}
				if text != "" {
					firstLine = indent + prefix + box + " " + text + " <!-- lever:task=" + attrs.TaskID + " -->"
				} else {
					firstLine = indent + prefix + box + " <!-- lever:task=" + attrs.TaskID + " -->"
				}
			} else {
				firstLine = indent + prefix + text
			}
		} else {
			firstLine = indent + prefix + strings.TrimLeft(renderLegacyBlock(first, ""), " ")
		}
		if len(item.Content) == 1 {
			out = append(out, firstLine)
			continue
		}
		var rest []string
		for _, sub := range item.Content[1:] {
			if rendered := renderLegacyBlock(sub, childIndent); rendered != "" {
				rest = append(rest, rendered)
			}
		}
		if len(rest) == 0 {
			out = append(out, firstLine)
		} else {
			// Nested lists sit right underneath without extra blank line; other blocks separated cleanly.
			sep := "\n"
			if item.Content[1].Type != "bulletList" && item.Content[1].Type != "orderedList" {
				sep = "\n\n"
			}
			out = append(out, firstLine+sep+strings.Join(rest, "\n\n"))
		}
	}
	return strings.Join(out, "\n")
}

func renderLegacyTable(table legacyNode, indent string) string {
	var rows [][]string
	var aligns []string
	for rIdx, row := range table.Content {
		if row.Type != "tableRow" {
			continue
		}
		var cells []string
		for cIdx, cell := range row.Content {
			var parts []string
			for _, block := range cell.Content {
				s := strings.TrimSpace(renderLegacyBlock(block, ""))
				if s != "" {
					parts = append(parts, strings.ReplaceAll(s, "\n", "<br>"))
				}
				if rIdx == 0 && len(block.Attrs) > 0 {
					var pAttrs struct {
						TextAlign string `json:"textAlign"`
					}
					if json.Unmarshal(block.Attrs, &pAttrs) == nil && pAttrs.TextAlign != "" {
						for len(aligns) <= cIdx {
							aligns = append(aligns, "")
						}
						aligns[cIdx] = pAttrs.TextAlign
					}
				}
			}
			text := strings.ReplaceAll(strings.Join(parts, "<br>"), "|", `\|`)
			cells = append(cells, text)
		}
		if len(cells) > 0 {
			rows = append(rows, cells)
		}
	}
	if len(rows) == 0 {
		return ""
	}
	colCount := 0
	for _, r := range rows {
		if len(r) > colCount {
			colCount = len(r)
		}
	}
	formatRow := func(r []string) string {
		padded := make([]string, colCount)
		copy(padded, r)
		return indent + "| " + strings.Join(padded, " | ") + " |"
	}
	seps := make([]string, colCount)
	for i := 0; i < colCount; i++ {
		a := ""
		if i < len(aligns) {
			a = aligns[i]
		}
		switch a {
		case "center":
			seps[i] = ":---:"
		case "right":
			seps[i] = "---:"
		default:
			seps[i] = "---"
		}
	}
	var lines []string
	lines = append(lines, formatRow(rows[0]))
	lines = append(lines, indent+"| "+strings.Join(seps, " | ")+" |")
	for _, r := range rows[1:] {
		lines = append(lines, formatRow(r))
	}
	return strings.Join(lines, "\n")
}

func renderLegacyInlines(nodes []legacyNode) string {
	var out strings.Builder
	for _, node := range nodes {
		switch node.Type {
		case "text":
			out.WriteString(applyLegacyMarks(node.Text, node.Marks))
		case "hardBreak":
			out.WriteString("  \n")
		case "agentMention":
			var attrs struct {
				AgentID string `json:"agentId"`
				Label   string `json:"label"`
			}
			_ = json.Unmarshal(node.Attrs, &attrs)
			label := escapeLinkLabel(attrs.Label)
			if attrs.AgentID != "" {
				out.WriteString("[@" + label + "](lever-agent:" + attrs.AgentID + ")")
			} else if label != "" {
				out.WriteString("@" + label)
			}
		case "noteLink":
			var attrs struct {
				ID    string `json:"id"`
				Label string `json:"label"`
			}
			_ = json.Unmarshal(node.Attrs, &attrs)
			label := escapeLinkLabel(attrs.Label)
			if IDPattern.MatchString(attrs.ID) {
				out.WriteString("[@" + label + "](lever-note:" + attrs.ID + ")")
			} else {
				out.WriteString("@" + label)
			}
		case "conversationLink":
			var attrs struct {
				ID    string `json:"id"`
				RunID string `json:"runId"`
				Role  string `json:"role"`
				Label string `json:"label"`
			}
			_ = json.Unmarshal(node.Attrs, &attrs)
			label := escapeLinkLabel(attrs.Label)
			if IDPattern.MatchString(attrs.ID) {
				href := "lever-session:" + attrs.ID
				params := url.Values{}
				if IDPattern.MatchString(attrs.RunID) {
					params.Set("run", attrs.RunID)
				}
				if attrs.Role == "user" || attrs.Role == "assistant" {
					params.Set("role", attrs.Role)
				}
				if q := params.Encode(); q != "" {
					href += "?" + q
				}
				out.WriteString("[@" + label + "](" + href + ")")
			} else {
				out.WriteString("@" + label)
			}
		case "markdownImage":
			var attrs struct {
				Src   string `json:"src"`
				Alt   string `json:"alt"`
				Title string `json:"title"`
			}
			_ = json.Unmarshal(node.Attrs, &attrs)
			titlePart := ""
			if attrs.Title != "" {
				titlePart = ` "` + strings.ReplaceAll(strings.ReplaceAll(attrs.Title, `\`, `\\`), `"`, `\"`) + `"`
			}
			out.WriteString("![" + escapeLinkLabel(attrs.Alt) + "](" + attrs.Src + titlePart + ")")
		default:
			if len(node.Content) > 0 {
				out.WriteString(renderLegacyInlines(node.Content))
			} else {
				out.WriteString(node.Text)
			}
		}
	}
	return out.String()
}

func applyLegacyMarks(text string, marks []legacyMark) string {
	if text == "" || len(marks) == 0 {
		return text
	}
	hasCode := false
	hasBold := false
	hasItalic := false
	hasStrike := false
	linkHref := ""
	for _, m := range marks {
		switch m.Type {
		case "code":
			hasCode = true
		case "bold":
			hasBold = true
		case "italic":
			hasItalic = true
		case "strike":
			hasStrike = true
		case "link":
			var a struct {
				Href string `json:"href"`
			}
			if json.Unmarshal(m.Attrs, &a) == nil {
				linkHref = a.Href
			}
		}
	}
	s := text
	if hasCode {
		ticks := "`"
		for strings.Contains(s, ticks) {
			ticks += "`"
		}
		if strings.HasPrefix(s, "`") || strings.HasSuffix(s, "`") {
			s = ticks + " " + s + " " + ticks
		} else {
			s = ticks + s + ticks
		}
	}
	if hasBold {
		s = "**" + s + "**"
	}
	if hasItalic {
		s = "*" + s + "*"
	}
	if hasStrike {
		s = "~~" + s + "~~"
	}
	if linkHref != "" {
		s = "[" + s + "](" + linkHref + ")"
	}
	return s
}

func escapeLinkLabel(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `[`, `\[`)
	s = strings.ReplaceAll(s, `]`, `\]`)
	return s
}

func indentLines(s, indent string) string {
	if indent == "" {
		return s
	}
	lines := strings.Split(s, "\n")
	for i := range lines {
		if lines[i] != "" {
			lines[i] = indent + lines[i]
		}
	}
	return strings.Join(lines, "\n")
}

func prefixLines(s, prefix string) string {
	lines := strings.Split(s, "\n")
	for i := range lines {
		if lines[i] == "" {
			lines[i] = strings.TrimRight(prefix, " ")
		} else {
			lines[i] = prefix + lines[i]
		}
	}
	return strings.Join(lines, "\n")
}
