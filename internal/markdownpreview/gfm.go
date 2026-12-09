package markdownpreview

import (
	"github.com/yuin/goldmark"
	gast "github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

type doubleTildeDelimiterProcessor struct{}

func (p *doubleTildeDelimiterProcessor) IsDelimiter(b byte) bool {
	return b == '~'
}

func (p *doubleTildeDelimiterProcessor) CanOpenCloser(opener, closer *parser.Delimiter) bool {
	return opener.Char == closer.Char && opener.OriginalLength == 2 && closer.OriginalLength == 2
}

func (p *doubleTildeDelimiterProcessor) OnMatch(consumes int) gast.Node {
	return extast.NewStrikethrough()
}

var defaultDoubleTildeProcessor = &doubleTildeDelimiterProcessor{}

type doubleTildeStrikethroughParser struct{}

var defaultDoubleTildeParser = &doubleTildeStrikethroughParser{}

func (s *doubleTildeStrikethroughParser) Trigger() []byte {
	return []byte{'~'}
}

func (s *doubleTildeStrikethroughParser) Parse(parent gast.Node, block text.Reader, pc parser.Context) gast.Node {
	before := block.PrecendingCharacter()
	line, segment := block.PeekLine()
	node := parser.ScanDelimiter(line, before, 2, defaultDoubleTildeProcessor)
	if node == nil || node.OriginalLength > 2 || before == '~' {
		return nil
	}
	node.Segment = segment.WithStop(segment.Start + node.OriginalLength)
	block.Advance(node.OriginalLength)
	pc.PushDelimiter(node)
	return node
}

func (s *doubleTildeStrikethroughParser) CloseBlock(parent gast.Node, pc parser.Context) {}

type doubleTildeStrikethrough struct{}

// Strikethrough matches only standard double-tilde (`~~text~~`) spans so paths
// (`iCloud~md~obsidian`) and numeric ranges (`10~20 ... 30~40`) stay literal.
var Strikethrough goldmark.Extender = &doubleTildeStrikethrough{}

func (e *doubleTildeStrikethrough) Extend(m goldmark.Markdown) {
	m.Parser().AddOptions(parser.WithInlineParsers(
		util.Prioritized(defaultDoubleTildeParser, 500),
	))
	m.Renderer().AddOptions(renderer.WithNodeRenderers(
		util.Prioritized(extension.NewStrikethroughHTMLRenderer(), 500),
	))
}

type gfmExtension struct{}

// GFM matches goldmark's extension.GFM except strikethrough requires `~~text~~`.
var GFM goldmark.Extender = &gfmExtension{}

func (e *gfmExtension) Extend(m goldmark.Markdown) {
	extension.Linkify.Extend(m)
	extension.Table.Extend(m)
	Strikethrough.Extend(m)
	extension.TaskList.Extend(m)
}
