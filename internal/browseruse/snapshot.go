package browseruse

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
)

// ViewportSize describes the emulated viewport of a browser tab.
type ViewportSize struct {
	Width  int  `json:"width"`
	Height int  `json:"height"`
	Mobile bool `json:"mobile,omitempty"`
}

// NetworkEntry summarizes one observed network request on a tab.
type NetworkEntry struct {
	Method       string `json:"method"`
	URL          string `json:"url"`
	Status       int    `json:"status,omitempty"`
	StatusText   string `json:"statusText,omitempty"`
	ResourceType string `json:"resourceType,omitempty"`
	Failed       bool   `json:"failed,omitempty"`
	ErrorText    string `json:"errorText,omitempty"`
	DurationMs   int64  `json:"durationMs,omitempty"`
}

// DownloadEntry summarizes a file download triggered inside the shared browser.
type DownloadEntry struct {
	GUID          string `json:"guid"`
	Filename      string `json:"filename"`
	Path          string `json:"path,omitempty"`
	URL           string `json:"url,omitempty"`
	State         string `json:"state"` // inProgress | completed | canceled
	ReceivedBytes int64  `json:"receivedBytes,omitempty"`
	TotalBytes    int64  `json:"totalBytes,omitempty"`
}

// PickedElement describes a DOM element selected via the interactive element picker.
type PickedElement struct {
	URL      string `json:"url"`
	Tag      string `json:"tag"`
	Text     string `json:"text"`
	Selector string `json:"selector"`
}

type refTarget struct {
	epoch         uint64
	backendNodeID int64
	sessionID     string
	frameID       string
	jsFallbackRef string
	isPassword    bool
	offsetX       float64
	offsetY       float64
	box           *rectBox
}

type rectBox struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

type axValue struct {
	Type  string `json:"type"`
	Value any    `json:"value"`
}

func (v *axValue) str() string {
	if v == nil || v.Value == nil {
		return ""
	}
	if s, ok := v.Value.(string); ok {
		return s
	}
	return fmt.Sprint(v.Value)
}

func (v *axValue) boolVal() (bool, bool) {
	if v == nil || v.Value == nil {
		return false, false
	}
	switch x := v.Value.(type) {
	case bool:
		return x, true
	case string:
		if x == "true" {
			return true, true
		}
		if x == "false" {
			return false, true
		}
	}
	return false, false
}

type axProperty struct {
	Name  string  `json:"name"`
	Value axValue `json:"value"`
}

type axNode struct {
	NodeID           string       `json:"nodeId"`
	Ignored          bool         `json:"ignored"`
	Role             *axValue     `json:"role"`
	Name             *axValue     `json:"name"`
	Value            *axValue     `json:"value"`
	Description      *axValue     `json:"description"`
	Properties       []axProperty `json:"properties"`
	ChildIDs         []string     `json:"childIds"`
	BackendDOMNodeID int64        `json:"backendDOMNodeId"`
	FrameID          string       `json:"frameId"`
}

type domNode struct {
	NodeID          int64      `json:"nodeId"`
	BackendNodeID   int64      `json:"backendNodeId"`
	NodeType        int        `json:"nodeType"`
	NodeName        string     `json:"nodeName"`
	NodeValue       string     `json:"nodeValue"`
	Attributes      []string   `json:"attributes"`
	Children        []*domNode `json:"children"`
	ShadowRoots     []*domNode `json:"shadowRoots"`
	ContentDocument *domNode   `json:"contentDocument"`
	FrameID         string     `json:"frameId"`
}

type domNodeMeta struct {
	tag         string
	inputType   string
	placeholder string
	href        string
	value       string
	options     []string
	hasOnClick  bool
	isPassword  bool
}

type frameNode struct {
	Frame struct {
		ID       string `json:"id"`
		ParentID string `json:"parentId"`
		URL      string `json:"url"`
		Name     string `json:"name"`
	} `json:"frame"`
	ChildFrames []frameNode `json:"childFrames"`
}

type frameDescriptor struct {
	frameID   string
	parentID  string
	sessionID string
	url       string
	label     string
	offsetX   float64
	offsetY   float64
	ownerBID  int64
}

var interactiveAXRoles = map[string]bool{
	"button":             true,
	"link":               true,
	"textbox":            true,
	"searchbox":          true,
	"combobox":           true,
	"listbox":            true,
	"option":             true,
	"checkbox":           true,
	"radio":              true,
	"switch":             true,
	"tab":                true,
	"menuitem":           true,
	"menuitemcheckbox":   true,
	"menuitemradio":      true,
	"slider":             true,
	"spinbutton":         true,
	"treeitem":           true,
	"disclosuretriangle": true,
	"popupbutton":        true,
	"menulistpopup":      true,
	"menulistoption":     true,
}

var containerAXRoles = map[string]bool{
	"dialog":        true,
	"alertdialog":   true,
	"navigation":    true,
	"main":          true,
	"form":          true,
	"region":        true,
	"table":         true,
	"row":           true,
	"list":          true,
	"tabpanel":      true,
	"menu":          true,
	"toolbar":       true,
	"article":       true,
	"complementary": true,
	"banner":        true,
	"contentinfo":   true,
	"search":        true,
	"group":         true,
	"iframe":        true,
}

func clipText(s string, maxRunes int) string {
	fields := strings.Fields(s)
	clean := strings.Join(fields, " ")
	runes := []rune(clean)
	if len(runes) <= maxRunes {
		return clean
	}
	if maxRunes <= 1 {
		return string(runes[:maxRunes])
	}
	return string(runes[:maxRunes-1]) + "…"
}

func domAttrMap(attrs []string) map[string]string {
	if len(attrs) < 2 {
		return nil
	}
	m := make(map[string]string, len(attrs)/2)
	for i := 0; i+1 < len(attrs); i += 2 {
		m[strings.ToLower(attrs[i])] = attrs[i+1]
	}
	return m
}

func collectDOMText(n *domNode) string {
	if n == nil {
		return ""
	}
	if n.NodeType == 3 {
		return n.NodeValue
	}
	var b strings.Builder
	for _, ch := range n.Children {
		if s := collectDOMText(ch); s != "" {
			if b.Len() > 0 {
				b.WriteByte(' ')
			}
			b.WriteString(s)
		}
	}
	return b.String()
}

func indexDOMTree(root *domNode, out map[int64]domNodeMeta) {
	if root == nil {
		return
	}
	tag := strings.ToUpper(root.NodeName)
	if root.BackendNodeID > 0 && root.NodeType == 1 {
		attrs := domAttrMap(root.Attributes)
		meta := domNodeMeta{
			tag:         tag,
			inputType:   strings.ToLower(strings.TrimSpace(attrs["type"])),
			placeholder: clipText(attrs["placeholder"], 80),
			href:        attrs["href"],
			value:       attrs["value"],
			hasOnClick:  attrs["onclick"] != "",
		}
		if tag == "INPUT" && meta.inputType == "password" {
			meta.isPassword = true
			meta.value = ""
		}
		if tag == "SELECT" {
			var opts []string
			var collectOpts func(cur *domNode)
			collectOpts = func(cur *domNode) {
				for _, ch := range cur.Children {
					if len(opts) >= 20 {
						return
					}
					chTag := strings.ToUpper(ch.NodeName)
					if chTag == "OPTION" {
						label := clipText(collectDOMText(ch), 60)
						if label == "" {
							chAttrs := domAttrMap(ch.Attributes)
							label = clipText(chAttrs["value"], 60)
						}
						if label != "" {
							opts = append(opts, label)
						}
					} else if chTag == "OPTGROUP" {
						collectOpts(ch)
					}
				}
			}
			collectOpts(root)
			meta.options = opts
		}
		out[root.BackendNodeID] = meta
	}
	for _, ch := range root.Children {
		indexDOMTree(ch, out)
	}
	for _, sr := range root.ShadowRoots {
		indexDOMTree(sr, out)
	}
	if root.ContentDocument != nil {
		indexDOMTree(root.ContentDocument, out)
	}
}

func (c *cdpClient) fetchDOMMeta(ctx context.Context, sessionID string) map[int64]domNodeMeta {
	raw, err := c.callSession(ctx, sessionID, "DOM.getDocument", map[string]any{
		"depth":  -1,
		"pierce": true,
	})
	if err != nil {
		return nil
	}
	var env struct {
		Root *domNode `json:"root"`
	}
	if json.Unmarshal(raw, &env) != nil || env.Root == nil {
		return nil
	}
	out := map[int64]domNodeMeta{}
	indexDOMTree(env.Root, out)
	return out
}

func (c *cdpClient) fetchDOMBoxes(ctx context.Context, sessionID string) map[int64]rectBox {
	raw, err := c.callSession(ctx, sessionID, "DOMSnapshot.captureSnapshot", map[string]any{
		"computedStyles": []string{},
		"includeDOMRects": true,
	})
	if err != nil {
		return nil
	}
	var snap struct {
		Documents []struct {
			Nodes struct {
				BackendNodeID []int64 `json:"backendNodeId"`
			} `json:"nodes"`
			Layout struct {
				NodeIndex []int       `json:"nodeIndex"`
				Bounds    [][]float64 `json:"bounds"`
			} `json:"layout"`
		} `json:"documents"`
	}
	if json.Unmarshal(raw, &snap) != nil {
		return nil
	}
	out := make(map[int64]rectBox, 256)
	for _, doc := range snap.Documents {
		bids := doc.Nodes.BackendNodeID
		for i, nodeIdx := range doc.Layout.NodeIndex {
			if nodeIdx < 0 || nodeIdx >= len(bids) || i >= len(doc.Layout.Bounds) {
				continue
			}
			bid := bids[nodeIdx]
			if bid <= 0 {
				continue
			}
			b := doc.Layout.Bounds[i]
			if len(b) < 4 {
				continue
			}
			out[bid] = rectBox{X: b[0], Y: b[1], W: b[2], H: b[3]}
		}
	}
	return out
}

func (c *cdpClient) boxCenterForBackendNode(ctx context.Context, sessionID string, backendNodeID int64) (rectBox, error) {
	raw, err := c.callSession(ctx, sessionID, "DOM.getBoxModel", map[string]any{
		"backendNodeId": backendNodeID,
	})
	if err != nil {
		return rectBox{}, err
	}
	var res struct {
		Model struct {
			Border  []float64 `json:"border"`
			Content []float64 `json:"content"`
		} `json:"model"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return rectBox{}, err
	}
	quad := res.Model.Border
	if len(quad) < 8 {
		quad = res.Model.Content
	}
	if len(quad) < 8 {
		return rectBox{}, errors.New("element has no visible box model")
	}
	minX, maxX := quad[0], quad[0]
	minY, maxY := quad[1], quad[1]
	for i := 2; i < 8; i += 2 {
		if quad[i] < minX {
			minX = quad[i]
		}
		if quad[i] > maxX {
			maxX = quad[i]
		}
		if quad[i+1] < minY {
			minY = quad[i+1]
		}
		if quad[i+1] > maxY {
			maxY = quad[i+1]
		}
	}
	return rectBox{X: minX, Y: minY, W: maxX - minX, H: maxY - minY}, nil
}

func (c *cdpClient) frameContentOffset(ctx context.Context, parentSessionID, childFrameID string) (float64, float64, int64) {
	raw, err := c.callSession(ctx, parentSessionID, "DOM.getFrameOwner", map[string]any{
		"frameId": childFrameID,
	})
	if err != nil {
		return 0, 0, 0
	}
	var owner struct {
		BackendNodeID int64 `json:"backendNodeId"`
	}
	if json.Unmarshal(raw, &owner) != nil || owner.BackendNodeID <= 0 {
		return 0, 0, 0
	}
	boxRaw, err := c.callSession(ctx, parentSessionID, "DOM.getBoxModel", map[string]any{
		"backendNodeId": owner.BackendNodeID,
	})
	if err != nil {
		return 0, 0, owner.BackendNodeID
	}
	var res struct {
		Model struct {
			Content []float64 `json:"content"`
		} `json:"model"`
	}
	if json.Unmarshal(boxRaw, &res) != nil || len(res.Model.Content) < 2 {
		return 0, 0, owner.BackendNodeID
	}
	return res.Model.Content[0], res.Model.Content[1], owner.BackendNodeID
}

func (c *cdpClient) discoverFrames(ctx context.Context) []frameDescriptor {
	raw, err := c.call(ctx, "Page.getFrameTree", nil)
	if err != nil {
		return nil
	}
	var res struct {
		FrameTree frameNode `json:"frameTree"`
	}
	if json.Unmarshal(raw, &res) != nil || res.FrameTree.Frame.ID == "" {
		return nil
	}

	childSessions := c.snapshotChildSessions()
	// Map targetId (= frameId for OOPIFs in Chromium) -> sessionID.
	sessionByTarget := make(map[string]string, len(childSessions))
	for sid, info := range childSessions {
		if info.targetID != "" {
			sessionByTarget[info.targetID] = sid
		}
	}

	var frames []frameDescriptor
	seenFrame := map[string]bool{}
	var walk func(fn frameNode, parentSession string, parentOffX, parentOffY float64)
	walk = func(fn frameNode, parentSession string, parentOffX, parentOffY float64) {
		f := fn.Frame
		seenFrame[f.ID] = true
		sid := ""
		offX, offY := parentOffX, parentOffY
		var ownerBID int64
		if f.ParentID != "" {
			if childSID, ok := sessionByTarget[f.ID]; ok {
				sid = childSID
			} else {
				sid = parentSession
			}
			dx, dy, bid := c.frameContentOffset(ctx, parentSession, f.ID)
			offX += dx
			offY += dy
			ownerBID = bid
		}
		label := ""
		if f.ParentID != "" {
			if f.Name != "" {
				label = clipText(f.Name, 60)
			} else if f.URL != "" && f.URL != "about:blank" {
				label = clipText(f.URL, 80)
			} else {
				label = "iframe"
			}
		}
		frames = append(frames, frameDescriptor{
			frameID:   f.ID,
			parentID:  f.ParentID,
			sessionID: sid,
			url:       f.URL,
			label:     label,
			offsetX:   offX,
			offsetY:   offY,
			ownerBID:  ownerBID,
		})
		for _, ch := range fn.ChildFrames {
			if len(frames) >= 12 {
				break
			}
			walk(ch, sid, offX, offY)
		}
	}
	walk(res.FrameTree, "", 0, 0)

	// Cross-site OOPIFs are omitted from the main target's Page.getFrameTree and
	// instead appear as attached iframe child sessions via Target.setAutoAttach.
	mainFrameID := res.FrameTree.Frame.ID
	for sid, info := range childSessions {
		if len(frames) >= 12 {
			break
		}
		if info.targetID == "" || seenFrame[info.targetID] {
			continue
		}
		seenFrame[info.targetID] = true
		dx, dy, bid := c.frameContentOffset(ctx, "", info.targetID)
		label := "iframe"
		if info.url != "" && info.url != "about:blank" {
			label = clipText(info.url, 80)
		}
		frames = append(frames, frameDescriptor{
			frameID:   info.targetID,
			parentID:  mainFrameID,
			sessionID: sid,
			url:       info.url,
			label:     label,
			offsetX:   dx,
			offsetY:   dy,
			ownerBID:  bid,
		})
	}
	return frames
}

// snapshot gathers an Accessibility-Tree-first interactive element snapshot
// fused with DOM metadata across the main document, shadow roots, same-origin
// iframes, and cross-origin OOPIFs, storing server-side refs scoped to epoch.
func (c *cdpClient) snapshot(ctx context.Context, epoch uint64, maxElements int, includeText bool) (pageSnapshot, error) {
	vp := c.viewportSnapshot()
	vpW, vpH := float64(vp.Width), float64(vp.Height)
	if vpW <= 0 {
		vpW = defaultViewportW
	}
	if vpH <= 0 {
		vpH = defaultViewportH
	}

	// Collect location, text excerpt, scroll offset, and fallback DOM clickable nodes in one JS call.
	domSummary, err := c.runPageSummaryJS(ctx, epoch, includeText)
	if err != nil {
		// Fall back cleanly if page is transitioning.
		domSummary = pageSummaryJSResult{}
	}

	frames := c.discoverFrames(ctx)
	if len(frames) == 0 {
		// Fallback to pure JS snapshot if frame discovery failed.
		return c.legacyJSSnapshot(ctx, epoch, maxElements, includeText)
	}

	// Fetch DOM metadata & layout boxes once per unique CDP session.
	domMetaBySession := map[string]map[int64]domNodeMeta{}
	domBoxesBySession := map[string]map[int64]rectBox{}
	for _, fr := range frames {
		if _, ok := domMetaBySession[fr.sessionID]; !ok {
			if fr.sessionID != "" {
				_, _ = c.callSession(ctx, fr.sessionID, "DOM.enable", nil)
				_, _ = c.callSession(ctx, fr.sessionID, "Accessibility.enable", nil)
			}
			domMetaBySession[fr.sessionID] = c.fetchDOMMeta(ctx, fr.sessionID)
			domBoxesBySession[fr.sessionID] = c.fetchDOMBoxes(ctx, fr.sessionID)
		}
	}

	elements := make([]LookElement, 0, min(maxElements, 64))
	refs := make(map[string]refTarget, min(maxElements, 64))
	seenBackend := make(map[string]bool, 128)
	truncated := false
	seq := 0

	addAXFrame := func(fr frameDescriptor) {
		if truncated {
			return
		}
		params := map[string]any{}
		if fr.frameID != "" && fr.sessionID == "" {
			params["frameId"] = fr.frameID
		}
		raw, err := c.callSession(ctx, fr.sessionID, "Accessibility.getFullAXTree", params)
		if err != nil {
			return
		}
		var tree struct {
			Nodes []axNode `json:"nodes"`
		}
		if json.Unmarshal(raw, &tree) != nil || len(tree.Nodes) == 0 {
			return
		}

		byID := make(map[string]*axNode, len(tree.Nodes))
		for i := range tree.Nodes {
			byID[tree.Nodes[i].NodeID] = &tree.Nodes[i]
		}
		domMeta := domMetaBySession[fr.sessionID]
		domBoxes := domBoxesBySession[fr.sessionID]

		type ctxFrame struct {
			label string
		}
		var walk func(nodeID string, depth int, containerStack []ctxFrame)
		walk = func(nodeID string, depth int, containerStack []ctxFrame) {
			if truncated {
				return
			}
			n := byID[nodeID]
			if n == nil {
				return
			}
			roleRaw := strings.ToLower(strings.TrimSpace(n.Role.str()))
			meta := domMeta[n.BackendDOMNodeID]
			isFileInput := meta.tag == "INPUT" && meta.inputType == "file"

			nextDepth := depth
			nextStack := containerStack
			if !n.Ignored && containerAXRoles[roleRaw] {
				name := clipText(n.Name.str(), 60)
				if name != "" || roleRaw == "dialog" || roleRaw == "alertdialog" || roleRaw == "row" || roleRaw == "form" || roleRaw == "navigation" || roleRaw == "table" {
					lbl := roleRaw
					if name != "" {
						lbl = fmt.Sprintf("%s %q", roleRaw, name)
					}
					nextStack = append(containerStack, ctxFrame{label: lbl})
					nextDepth = min(depth+1, 6)
				}
			}

			// File inputs are frequently hidden/sr-only inside custom upload buttons;
			// always expose them even if AX marks them ignored or offscreen.
			interactive := isFileInput || (!n.Ignored && interactiveAXRoles[roleRaw])
			if interactive && n.BackendDOMNodeID > 0 {
				dedupeKey := fmt.Sprintf("%s:%d", fr.sessionID, n.BackendDOMNodeID)
				if !seenBackend[dedupeKey] {
					box, hasBox := domBoxes[n.BackendDOMNodeID]
					// Skip invisible zero-size nodes unless it's a file input or an option inside a closed <select>.
					if !isFileInput && roleRaw != "option" && roleRaw != "menulistoption" {
						if hasBox && (box.W <= 1 || box.H <= 1) {
							goto descend
						}
					}
					// Skip <option> children of native <select> since we attach options directly on the combobox.
					if (roleRaw == "option" || roleRaw == "menulistoption") && meta.tag == "OPTION" {
						goto descend
					}
					if len(elements) >= maxElements {
						truncated = true
						return
					}

					seenBackend[dedupeKey] = true
					seq++
					ref := fmt.Sprintf("e%d", seq)

					role := normalizeAXRole(roleRaw, meta)
					name := clipText(n.Name.str(), 120)
					if name == "" && meta.placeholder != "" {
						name = meta.placeholder
					}

					el := LookElement{
						Ref:   ref,
						Role:  role,
						Name:  name,
						Depth: depth,
					}
					if fr.label != "" {
						el.Frame = fr.label
					}
					if len(containerStack) > 0 {
						el.Context = containerStack[len(containerStack)-1].label
					}
					if fr.label != "" && el.Context == "" {
						el.Context = "iframe " + fmt.Sprintf("%q", fr.label)
					}

					if meta.tag == "INPUT" && meta.inputType != "" && meta.inputType != "text" {
						el.Type = meta.inputType
					}
					if meta.placeholder != "" {
						el.Placeholder = meta.placeholder
					}
					if meta.tag == "A" && meta.href != "" && !strings.HasPrefix(strings.ToLower(meta.href), "javascript:") && !strings.HasPrefix(strings.ToLower(meta.href), "data:") {
						el.Href = clipText(meta.href, 180)
					}
					if len(meta.options) > 0 {
						el.Options = meta.options
					}

					// Extract AX properties & strictly mask password values!
					isPassword := meta.isPassword
					axVal := n.Value.str()
					for _, prop := range n.Properties {
						switch prop.Name {
						case "disabled":
							if b, ok := prop.Value.boolVal(); ok && b {
								el.Disabled = true
							}
						case "checked":
							if b, ok := prop.Value.boolVal(); ok {
								v := b
								el.Checked = &v
							}
						case "expanded":
							if b, ok := prop.Value.boolVal(); ok {
								v := b
								el.Expanded = &v
							}
						case "selected":
							if b, ok := prop.Value.boolVal(); ok && b {
								v := true
								el.Selected = &v
							}
						case "url":
							if el.Href == "" {
								u := prop.Value.str()
								if u != "" && !strings.HasPrefix(strings.ToLower(u), "javascript:") && !strings.HasPrefix(strings.ToLower(u), "data:") {
									el.Href = clipText(u, 180)
								}
							}
						}
					}
					if isPassword {
						if axVal != "" {
							el.Value = "••••"
						}
					} else if axVal != "" && role != "button" && role != "link" && role != "checkbox" && role != "radio" {
						el.Value = clipText(axVal, 120)
					}

					var vpBox *rectBox
					if hasBox && box.W > 0 && box.H > 0 {
						// Convert document coordinates to viewport coordinates.
						bx, by := box.X, box.Y
						if fr.parentID == "" {
							bx -= domSummary.ScrollX
							by -= domSummary.ScrollY
						} else {
							bx += fr.offsetX
							by += fr.offsetY
						}
						inVP := bx+box.W > 0 && by+box.H > 0 && bx < vpW && by < vpH
						el.InViewport = inVP
						vpBox = &rectBox{X: bx, Y: by, W: box.W, H: box.H}
					} else if isFileInput {
						el.InViewport = false
					} else {
						el.InViewport = true
					}

					elements = append(elements, el)
					refs[ref] = refTarget{
						epoch:         epoch,
						backendNodeID: n.BackendDOMNodeID,
						sessionID:     fr.sessionID,
						frameID:       fr.frameID,
						isPassword:    isPassword,
						offsetX:       fr.offsetX,
						offsetY:       fr.offsetY,
						box:           vpBox,
					}
				}
			}

		descend:
			for _, cid := range n.ChildIDs {
				if truncated {
					return
				}
				walk(cid, nextDepth, nextStack)
			}
		}

		walk(tree.Nodes[0].NodeID, 0, nil)
	}

	for _, fr := range frames {
		addAXFrame(fr)
		if truncated {
			break
		}
	}

	// Merge any clickable non-semantic DOM elements (e.g. <div onclick> / cursor:pointer)
	// that Chromium's Accessibility Tree left as generic non-interactive nodes.
	if !truncated && len(domSummary.ClickableExtras) > 0 {
		for _, extra := range domSummary.ClickableExtras {
			if len(elements) >= maxElements {
				truncated = true
				break
			}
			// Skip if its bounding box closely overlaps an already-captured AX element.
			if overlapsExisting(extra.Box, refs) {
				continue
			}
			seq++
			ref := fmt.Sprintf("e%d", seq)
			boxCopy := extra.Box
			el := LookElement{
				Ref:        ref,
				Role:       "button",
				Name:       extra.Name,
				InViewport: extra.InViewport,
			}
			elements = append(elements, el)
			refs[ref] = refTarget{
				epoch:         epoch,
				jsFallbackRef: extra.Key,
				box:           &boxCopy,
			}
		}
	}

	// Include any hidden <input type="file"> on the main frame if AX omitted them completely.
	if !truncated {
		if mainMeta := domMetaBySession[""]; len(mainMeta) > 0 {
			for bid, meta := range mainMeta {
				if meta.tag != "INPUT" || meta.inputType != "file" {
					continue
				}
				dedupeKey := fmt.Sprintf(":%d", bid)
				if seenBackend[dedupeKey] {
					continue
				}
				if len(elements) >= maxElements {
					truncated = true
					break
				}
				seenBackend[dedupeKey] = true
				seq++
				ref := fmt.Sprintf("e%d", seq)
				elements = append(elements, LookElement{
					Ref:        ref,
					Role:       "button",
					Type:       "file",
					Name:       "file input",
					InViewport: false,
				})
				refs[ref] = refTarget{
					epoch:         epoch,
					backendNodeID: bid,
				}
			}
		}
	}

	c.storeRefs(epoch, refs)

	return pageSnapshot{
		URL:       domSummary.URL,
		Title:     domSummary.Title,
		Elements:  elements,
		Truncated: truncated,
		Text:      domSummary.Text,
	}, nil
}

func overlapsExisting(box rectBox, refs map[string]refTarget) bool {
	cx := box.X + box.W/2
	cy := box.Y + box.H/2
	for _, r := range refs {
		if r.box == nil || r.box.W <= 0 || r.box.H <= 0 {
			continue
		}
		if cx >= r.box.X && cx <= r.box.X+r.box.W && cy >= r.box.Y && cy <= r.box.Y+r.box.H {
			if math.Abs(r.box.W-box.W) < 40 && math.Abs(r.box.H-box.H) < 28 {
				return true
			}
		}
	}
	return false
}

func normalizeAXRole(axRole string, meta domNodeMeta) string {
	switch axRole {
	case "popupbutton", "menulistpopup":
		return "combobox"
	case "disclosuretriangle":
		return "button"
	}
	if meta.tag == "INPUT" && meta.inputType == "file" {
		return "button"
	}
	return axRole
}

type clickableExtra struct {
	Key        string  `json:"key"`
	Name       string  `json:"name"`
	InViewport bool    `json:"inViewport"`
	Box        rectBox `json:"box"`
}

type pageSummaryJSResult struct {
	URL             string           `json:"url"`
	Title           string           `json:"title"`
	Text            string           `json:"text"`
	ScrollX         float64          `json:"scrollX"`
	ScrollY         float64          `json:"scrollY"`
	ClickableExtras []clickableExtra `json:"clickableExtras"`
}

func (c *cdpClient) runPageSummaryJS(ctx context.Context, epoch uint64, includeText bool) (pageSummaryJSResult, error) {
	expr := fmt.Sprintf(pageSummaryJS, epoch, includeText)
	raw, err := c.evalJSON(ctx, expr)
	if err != nil {
		return pageSummaryJSResult{}, err
	}
	var out pageSummaryJSResult
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return pageSummaryJSResult{}, err
	}
	return out, nil
}

// pageSummaryJS extracts location, visible text excerpt (including same-origin
// iframe text), scroll offset, and non-semantic clickable elements (e.g.
// cursor:pointer divs without ARIA role) as a lightweight supplement to AX tree.
const pageSummaryJS = `(() => {
  const epoch = %d;
  const includeText = %t;
  const sym = Symbol.for("lever.browser.refs");
  const map = new Map();
  window[sym] = { epoch, map };

  const SEMANTIC = new Set(["A", "BUTTON", "INPUT", "SELECT", "TEXTAREA", "SUMMARY", "LABEL", "OPTION"]);
  const ROLES = new Set([
    "button", "link", "textbox", "searchbox", "combobox", "listbox",
    "option", "checkbox", "radio", "switch", "tab", "menuitem", "slider"
  ]);
  const clip = (s, n) => {
    const t = String(s || "").replace(/\s+/g, " ").trim();
    return t.length > n ? t.slice(0, n - 1) + "…" : t;
  };

  const extras = [];
  const root = document.body || document.documentElement;
  if (root) {
    const walker = document.createTreeWalker(root, NodeFilter.SHOW_ELEMENT);
    let node = walker.nextNode();
    let seq = 0;
    while (node && extras.length < 30) {
      const tag = node.tagName;
      const role = (node.getAttribute("role") || "").toLowerCase();
      if (!SEMANTIC.has(tag) && !ROLES.has(role) && !node.isContentEditable) {
        const hasHandler = node.hasAttribute("onclick") || typeof node.onclick === "function";
        const style = window.getComputedStyle(node);
        const pointer = style.cursor === "pointer";
        if ((hasHandler || pointer) && style.display !== "none" && style.visibility !== "hidden" && style.opacity !== "0") {
          // Only pick compact leaf-like clickable widgets, not whole-page containers or children of semantic controls.
          if (!node.closest("a,button,label,[role='button'],[role='link'],[role='tab'],[role='menuitem']")) {
            const r = node.getBoundingClientRect();
            if (r.width >= 10 && r.height >= 10 && r.width <= 600 && r.height <= 140) {
              const name = clip(node.getAttribute("aria-label") || node.getAttribute("title") || node.innerText || "", 80);
              if (name && node.querySelectorAll("a,button,input,select,textarea,[role='button']").length === 0) {
                seq++;
                const key = "x" + seq;
                map.set(key, node);
                const inViewport = r.bottom > 0 && r.right > 0 && r.top < window.innerHeight && r.left < window.innerWidth;
                extras.push({ key, name, inViewport, box: { x: r.left, y: r.top, w: r.width, h: r.height } });
              }
            }
          }
        }
      }
      node = walker.nextNode();
    }
  }

  let text = "";
  if (includeText && document.body) {
    const parts = [String(document.body.innerText || "")];
    try {
      const iframes = document.querySelectorAll("iframe");
      for (let i = 0; i < Math.min(iframes.length, 6); i++) {
        try {
          const doc = iframes[i].contentDocument;
          if (doc && doc.body && doc.body.innerText) {
            const ft = String(doc.body.innerText).trim();
            if (ft) parts.push("[iframe] " + ft);
          }
        } catch {}
      }
    } catch {}
    text = parts.join("\n\n").replace(/\n{3,}/g, "\n\n").trim();
    if (text.length > 6000) text = text.slice(0, 6000) + "…";
  }

  return JSON.stringify({
    url: location.href || "",
    title: document.title || "",
    text,
    scrollX: window.scrollX || 0,
    scrollY: window.scrollY || 0,
    clickableExtras: extras
  });
})()`

// drawRefAnnotations renders high-contrast temporary Ref badges (e1, e2, …)
// over visible elements right before an annotated screenshot, returning a
// cleanup function that removes the overlay immediately.
func (c *cdpClient) drawRefAnnotations(ctx context.Context, elements []LookElement) func() {
	type badge struct {
		Ref string  `json:"ref"`
		X   float64 `json:"x"`
		Y   float64 `json:"y"`
		W   float64 `json:"w"`
		H   float64 `json:"h"`
	}
	c.refMu.Lock()
	badges := make([]badge, 0, len(elements))
	for _, el := range elements {
		if !el.InViewport {
			continue
		}
		rt, ok := c.refs[el.Ref]
		if !ok || rt.box == nil || rt.box.W <= 1 || rt.box.H <= 1 {
			continue
		}
		badges = append(badges, badge{
			Ref: el.Ref,
			X:   rt.box.X,
			Y:   rt.box.Y,
			W:   rt.box.W,
			H:   rt.box.H,
		})
		if len(badges) >= 80 {
			break
		}
	}
	c.refMu.Unlock()
	if len(badges) == 0 {
		return func() {}
	}
	payload, err := json.Marshal(badges)
	if err != nil {
		return func() {}
	}
	script := fmt.Sprintf(`(() => {
  const prev = document.getElementById("__lever_ref_annotations");
  if (prev) prev.remove();
  const root = document.createElement("div");
  root.id = "__lever_ref_annotations";
  root.style.cssText = "position:fixed;inset:0;pointer-events:none;z-index:2147483647;overflow:hidden;";
  const items = %s;
  for (const it of items) {
    const box = document.createElement("div");
    box.style.cssText = "position:fixed;box-sizing:border-box;border:1.5px solid #e11d48;background:rgba(225,29,72,0.06);border-radius:3px;";
    box.style.left = Math.max(0, it.x) + "px";
    box.style.top = Math.max(0, it.y) + "px";
    box.style.width = Math.max(4, it.w) + "px";
    box.style.height = Math.max(4, it.h) + "px";
    const tag = document.createElement("span");
    tag.textContent = it.ref;
    tag.style.cssText = "position:absolute;top:-1px;left:-1px;background:#e11d48;color:#fff;font:700 10px/12px ui-monospace,SFMono-Regular,Menlo,monospace;padding:1px 3px;border-radius:2px;white-space:nowrap;box-shadow:0 1px 2px rgba(0,0,0,0.35);";
    box.appendChild(tag);
    root.appendChild(box);
  }
  (document.documentElement || document.body).appendChild(root);
})()`, string(payload))
	_, _ = c.evalJSON(ctx, script)
	return func() {
		_, _ = c.evalJSON(ctx, `document.getElementById("__lever_ref_annotations")?.remove()`)
	}
}
