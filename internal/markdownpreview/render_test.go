package markdownpreview

import (
	"strings"
	"testing"
)

func TestRenderRichMarkdownWithHTMLAndImages(t *testing.T) {
	src := `<div align="center">

<p>
  <img src="./desktop/build/icon.png" alt="Lever" width="112" height="112" />
</p>

<p><strong>The Agent-first local AI workbench.</strong></p>

<p>
  <a href="LICENCE"><img src="https://img.shields.io/badge/License-Apache%202.0-18181b" alt="Apache 2.0 License" /></a>
  <img src="https://img.shields.io/badge/Go-1.27%2B-00ADD8" alt="Go 1.27+" />
</p>

<p>
  <strong>English</strong> · <a href="README.zh.md">简体中文</a> · <a href="#the-idea">The Idea</a>
</p>

</div>

![Lever Agents](./docs/images/agents.png)

<details>
<summary>View more screenshots</summary>

### Works

![Lever Works](./docs/images/works.png)

</details>

## The Idea

<table>
<tr>
<td width="50%" valign="top">

**Web UI**

` + "```sh" + `
make build
./bin/lever
` + "```" + `

</td>
<td width="50%" valign="top">

**Desktop App**

` + "```sh" + `
make desktop
` + "```" + `

</td>
</tr>
</table>
`

	out := Render(src, Options{
		DocumentPath: "README.md",
		RootPath:     "/workspace/lever",
	})

	checks := []string{
		`<div align="center">`,
		`src="lever-ws://file?path=desktop%2Fbuild%2Ficon.png"`,
		`width="112"`,
		`height="112"`,
		`src="https://img.shields.io/badge/Go-1.27%2B-00ADD8"`,
		`href="lever-ws-link://open?path=LICENCE"`,
		`href="lever-ws-link://open?path=README.zh.md"`,
		`href="#the-idea"`,
		`id="the-idea"`,
		`src="lever-ws://file?path=docs%2Fimages%2Fagents.png"`,
		`<details>`,
		`<summary>View more screenshots</summary>`,
		`src="lever-ws://file?path=docs%2Fimages%2Fworks.png"`,
		`<div class="md-table-wrap"><table>`,
		`<td width="50%" valign="top">`,
		`<div class="md-code-block">`,
		`<span class="md-code-lang">sh</span>`,
	}
	for _, want := range checks {
		if !strings.Contains(out, want) {
			t.Errorf("render missing %q\noutput:\n%s", want, out)
		}
	}
}

func TestRenderImagesHTMLAndSanitization(t *testing.T) {
	src := `---
title: Architecture Spec
author: Lever Team
---

<!-- hidden comment -->

# Overview 概览

![Relative](./images/my%20diagram.png#gh-dark-mode-only)
![Parent](../shared/logo.svg)
![Root](/assets/banner.webp)
![HostAbs](file:///repo/root/docs/local.jpg)
![Remote](https://example.com/pic.png)
![Data](data:image/png;base64,iVBORw0KGgo=)
![Escape](../../../etc/passwd)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="./dark.svg, ./dark-2x.svg 2x">
  <img src="./light.svg" alt="Theme Logo" style="max-width: 240px; background: url(https://evil.test/x); border-radius: 8px;" onclick="alert(1)">
</picture>

<kbd>⌘</kbd> + <kbd>K</kbd> · H<sub>2</sub>O · x<sup>2</sup> · <mark>important</mark>

> [!TIP]
> Helpful **tip** inside callout.

- [x] Done task
- [ ] Open task

<script>alert('xss')</script>
<iframe src="https://evil.test"></iframe>
<a href="javascript:alert(1)">bad link</a>
<a href="./guide.md#install">Install Guide</a>
<img src="x" onerror="alert(1)">
`

	out := Render(src, Options{
		DocumentPath: "docs/spec.md",
		RootPath:     "/repo/root",
	})

	wants := []string{
		`class="md-frontmatter"`,
		`Architecture Spec`,
		`id="overview-概览"`,
		`src="lever-ws://file?path=docs%2Fimages%2Fmy%20diagram.png#gh-dark-mode-only"`,
		`src="lever-ws://file?path=shared%2Flogo.svg"`,
		`src="lever-ws://file?path=assets%2Fbanner.webp"`,
		`src="lever-ws://file?path=docs%2Flocal.jpg"`,
		`src="https://example.com/pic.png"`,
		`src="data:image/png;base64,iVBORw0KGgo="`,
		`<picture>`,
		`srcset="lever-ws://file?path=docs%2Fdark.svg, lever-ws://file?path=docs%2Fdark-2x.svg 2x"`,
		`style="max-width: 240px; border-radius: 8px"`,
		`<kbd>⌘</kbd>`,
		`<sub>2</sub>`,
		`<sup>2</sup>`,
		`<mark>important</mark>`,
		`class="md-alert md-alert-tip"`,
		`<div class="md-alert-title">Tip</div>`,
		`class="md-task-checkbox"`,
		`href="lever-ws-link://open?path=docs%2Fguide.md&amp;fragment=install"`,
	}
	for _, want := range wants {
		if !strings.Contains(out, want) {
			t.Errorf("render missing %q\nfull output:\n%s", want, out)
		}
	}

	forbids := []string{
		"hidden comment",
		"<script",
		"alert(",
		"<iframe",
		"onclick",
		"onerror",
		"javascript:",
		"etc/passwd",
		"evil.test",
	}
	for _, forbid := range forbids {
		if strings.Contains(out, forbid) {
			t.Errorf("render unexpectedly contains %q\nfull output:\n%s", forbid, out)
		}
	}
}

func TestRenderMermaidAndLineSuffixLinks(t *testing.T) {
	src := "# Diagram\n\n```mermaid\ngraph LR\n  A --> B\n```\n\nSee [main.go](cmd/main.go:42) and [other](other.go:10:2) and [bad](javascript:123).\n"
	out := Render(src, Options{
		DocumentPath: "docs/arch.md",
		RootPath:     "/repo/root",
	})
	wants := []string{
		`class="md-code-block md-mermaid-block"`,
		`class="md-mermaid-stage"`,
		`class="md-code-action md-mermaid-toggle"`,
		`class="md-code-action md-mermaid-expand"`,
		`href="lever-ws-link://open?path=docs%2Fcmd%2Fmain.go&amp;fragment=L42"`,
		`href="lever-ws-link://open?path=docs%2Fother.go&amp;fragment=L10"`,
	}
	for _, want := range wants {
		if !strings.Contains(out, want) {
			t.Errorf("render missing %q\noutput:\n%s", want, out)
		}
	}
	if strings.Contains(out, "javascript") {
		t.Errorf("unsafe scheme leaked: %s", out)
	}
}

func TestRenderHostMarkdownPaths(t *testing.T) {
	hostSrc := `
![Abs](/fixtures/.gemini/antigravity-cli/brain/conv-1/arch.png)
![Rel](./diagram.png)
[Sibling](../conv-2/notes.md#L12)
[Repo](file:///fixtures/repo/internal/app.go#L10-L20)
[Home](~/docs/spec.md)
[Win](file:///C:/repo/main.ts:42)
`
	hostOut := Render(hostSrc, Options{
		DocumentPath:   "/fixtures/.gemini/antigravity-cli/brain/conv-1/plan.md",
		RootPath:       "/fixtures/.gemini/antigravity-cli/brain/conv-1",
		AllowHostPaths: true,
	})
	hostWants := []string{
		`src="lever-ws://file?path=%2Ffixtures%2F.gemini%2Fantigravity-cli%2Fbrain%2Fconv-1%2Farch.png"`,
		`src="lever-ws://file?path=%2Ffixtures%2F.gemini%2Fantigravity-cli%2Fbrain%2Fconv-1%2Fdiagram.png"`,
		`href="lever-ws-link://open?path=%2Ffixtures%2F.gemini%2Fantigravity-cli%2Fbrain%2Fconv-2%2Fnotes.md&amp;fragment=L12"`,
		`href="lever-ws-link://open?path=%2Ffixtures%2Frepo%2Finternal%2Fapp.go&amp;fragment=L10-L20"`,
		`href="lever-ws-link://open?path=~%2Fdocs%2Fspec.md"`,
		`href="lever-ws-link://open?path=C%3A%2Frepo%2Fmain.ts&amp;fragment=L42"`,
	}
	for _, want := range hostWants {
		if !strings.Contains(hostOut, want) {
			t.Errorf("host render missing %q\noutput:\n%s", want, hostOut)
		}
	}

	// Workspace docs with AllowHostPaths keep relative traversal bounded while permitting explicit file:// and ~/.
	wsSrc := `
![Root](/assets/banner.webp)
![Escape](../../../etc/passwd)
[Brain](file:///fixtures/.gemini/antigravity-cli/brain/conv-1/plan.md)
[Plan](~/.claude/plans/p.md)
[BadHome](~/../secret.txt)
`
	wsOut := Render(wsSrc, Options{
		DocumentPath:   "docs/spec.md",
		RootPath:       "/repo/root",
		AllowHostPaths: true,
	})
	for _, want := range []string{
		`src="lever-ws://file?path=assets%2Fbanner.webp"`,
		`href="lever-ws-link://open?path=%2Ffixtures%2F.gemini%2Fantigravity-cli%2Fbrain%2Fconv-1%2Fplan.md"`,
		`href="lever-ws-link://open?path=~%2F.claude%2Fplans%2Fp.md"`,
	} {
		if !strings.Contains(wsOut, want) {
			t.Errorf("workspace render missing %q\noutput:\n%s", want, wsOut)
		}
	}
	for _, forbid := range []string{"etc/passwd", "secret.txt"} {
		if strings.Contains(wsOut, forbid) {
			t.Errorf("workspace render unexpectedly allowed %q\noutput:\n%s", forbid, wsOut)
		}
	}
}

func TestRenderDoubleTildeStrikethroughOnly(t *testing.T) {
	src := "路径 `/tmp` 和 /Library/Mobile Documents/iCloud~md~obsidian/Notes\n\n大概 10~20 分钟，或者 30~40 分钟\n\n保留 ~单波浪~ 与 ~~~三波浪~~~，支持 ~~双波浪~~"
	out := Render(src, Options{
		DocumentPath: "notes.md",
		RootPath:     "/repo/root",
	})
	for _, want := range []string{
		"iCloud~md~obsidian",
		"大概 10~20 分钟，或者 30~40 分钟",
		"保留 ~单波浪~ 与 ~~~三波浪~~~",
		"<del>双波浪</del>",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("render missing %q\noutput:\n%s", want, out)
		}
	}
	if strings.Count(out, "<del>") != 1 {
		t.Errorf("expected exactly 1 <del> tag, got:\n%s", out)
	}
}
