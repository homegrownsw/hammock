package agentview

// Pictures written into a message's Markdown (![chart](out/chart.png)). The
// agent view's page draws those whose address is a file's, asking for each by
// its message and the address as written; the daemon, which has the files,
// says which file that is. pictures.js (apple/Editor) reads the same addresses.

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

const pictureRef = "pic:"

// PictureRef reads the ref the page asks for a message's picture by:
// "pic:" the block's id (percent-encoded) ":" the address.
func PictureRef(ref string) (blockID, addr string, ok bool) {
	rest, ok := strings.CutPrefix(ref, pictureRef)
	if !ok {
		return "", "", false
	}
	id, addr, ok := strings.Cut(rest, ":")
	if !ok {
		return "", "", false
	}
	if blockID, err := url.PathUnescape(id); err == nil && blockID != "" && addr != "" {
		return blockID, addr, true
	}
	return "", "", false
}

// Placer is a parser that knows the folder a block's message was written in,
// when its session says ("" when it doesn't).
type Placer interface{ Dir(blockID string) string }

// blockMarkdown is what the page draws of b as Markdown.
func blockMarkdown(b *pb.AgentBlock) []string {
	switch b.Kind {
	case pb.AgentBlock_KIND_USER, pb.AgentBlock_KIND_TEXT, pb.AgentBlock_KIND_THINKING, pb.AgentBlock_KIND_PLAN:
		return []string{b.Text}
	case pb.AgentBlock_KIND_NOTE:
		return []string{b.Output}
	case pb.AgentBlock_KIND_SUBAGENT:
		return []string{b.Input, b.Output}
	case pb.AgentBlock_KIND_TOOL:
		if b.Tool == "SendUserFile" { // its caption
			return []string{b.Text}
		}
	}
	return nil
}

// hasPicture: b may show a Markdown picture.
func hasPicture(b *pb.AgentBlock) bool {
	return slices.ContainsFunc(blockMarkdown(b), func(md string) bool { return strings.Contains(md, "![") })
}

// maxMarkdown is the longest message read for its pictures: some Markdown
// takes time that grows with the square of its length, and an agent repeats
// what it reads.
const maxMarkdown = 32 << 10

// Pictures are the pictures messages show, each message read once.
type Pictures struct {
	mu   sync.Mutex
	read map[markdown]map[string]string // the addresses in it as written, by what they are decoded
}

// markdown is some text the page draws as Markdown: inline, without blocks (a
// message of yours).
type markdown struct {
	text   string
	inline bool
}

// Files is the files addr, a picture's address in b, may be: none when b
// shows no such picture, or it isn't a file's address. A relative one is
// tried in each of dirs, and one with a "%" as written too.
func (p *Pictures) Files(b *pb.AgentBlock, addr string, dirs []string, home string) []string {
	for _, md := range blockMarkdown(b) {
		if written, ok := p.in(markdown{md, b.Kind == pb.AgentBlock_KIND_USER})[unpercent(addr)]; ok {
			return pictureFiles(written, dirs, home)
		}
	}
	return nil
}

func (p *Pictures) in(md markdown) map[string]string {
	if len(md.text) > maxMarkdown || !strings.Contains(md.text, "![") {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if found, ok := p.read[md]; ok {
		return found
	}
	if p.read == nil || len(p.read) >= 64 {
		p.read = map[markdown]map[string]string{}
	}
	found := findPictures(md)
	p.read[md] = found
	return found
}

func pictureFiles(written string, dirs []string, home string) []string {
	path, ok := localAddress(written)
	if !ok {
		return nil
	}
	names := []string{unpercent(path)}
	if names[0] != path {
		names = append(names, path)
	}
	var out []string
	for _, n := range names {
		switch {
		case strings.ContainsRune(n, 0):
		case strings.HasPrefix(n, "/"):
			out = append(out, filepath.Clean(n))
		case strings.HasPrefix(n, "~/"):
			if home != "" {
				out = append(out, filepath.Join(home, n[2:]))
			}
		default:
			for _, d := range dirs {
				if filepath.IsAbs(d) {
					out = append(out, filepath.Join(d, n))
				}
			}
		}
	}
	return out
}

var scheme = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)

// localAddress is the path a picture's address gives, still percent-encoded:
// no web address, nor one that names a server (//host/x, file://host/x).
func localAddress(addr string) (string, bool) {
	if len(addr) > 5 && strings.EqualFold(addr[:5], "file:") {
		path := addr[5:]
		if rest, ok := strings.CutPrefix(path, "//"); ok {
			host, _, _ := strings.Cut(rest, "/")
			if host != "" && !strings.EqualFold(host, "localhost") {
				return "", false
			}
			path = rest[len(host):]
		}
		return path, strings.HasPrefix(path, "/")
	}
	if addr == "" || strings.ContainsRune("#?", rune(addr[0])) || scheme.MatchString(addr) {
		return "", false
	}
	if len(addr) > 1 && strings.ContainsRune(`/\`, rune(addr[0])) && strings.ContainsRune(`/\`, rune(addr[1])) {
		return "", false
	}
	return addr, true
}

var percent = regexp.MustCompile(`%[0-9a-fA-F]{2}`)

// unpercent decodes the %XX in s, leaving a "%" that isn't one's.
func unpercent(s string) string {
	return percent.ReplaceAllStringFunc(s, func(x string) string {
		if d, err := url.PathUnescape(x); err == nil {
			return d
		}
		return x
	})
}

// As the page reads Markdown: tags are text. Emphasis, which moves no
// picture, isn't read.
var (
	inlines = parser.WithInlineParsers(
		util.Prioritized(parser.NewCodeSpanParser(), 100),
		util.Prioritized(spacedPicture{}, 190),
		util.Prioritized(parser.NewLinkParser(), 200),
		util.Prioritized(parser.NewAutoLinkParser(), 300))
	blocksParser = parser.NewParser(inlines,
		parser.WithBlockParsers(
			util.Prioritized(parser.NewSetextHeadingParser(), 100),
			util.Prioritized(parser.NewThematicBreakParser(), 200),
			util.Prioritized(parser.NewListParser(), 300),
			util.Prioritized(parser.NewListItemParser(), 400),
			util.Prioritized(parser.NewCodeBlockParser(), 500),
			util.Prioritized(parser.NewATXHeadingParser(), 600),
			util.Prioritized(parser.NewFencedCodeBlockParser(), 700),
			util.Prioritized(parser.NewBlockquoteParser(), 800),
			util.Prioritized(parser.NewParagraphParser(), 1000)),
		parser.WithParagraphTransformers(parser.DefaultParagraphTransformers()...))
	inlineParser = parser.NewParser(inlines, parser.WithBlockParsers(util.Prioritized(parser.NewParagraphParser(), 1000)))
)

var indent = regexp.MustCompile(`(?m)^[ \t]+`)

// findPictures is the addresses of the pictures md shows, as written, by what
// they are decoded: the page asks with them percent-encoded.
func findPictures(md markdown) map[string]string {
	p, src := blocksParser, []byte(md.text)
	if md.inline {
		p, src = inlineParser, indent.ReplaceAll(src, nil)
	}
	found := map[string]string{}
	_ = ast.Walk(p.Parse(text.NewReader(src)), func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if img, ok := n.(*ast.Image); ok && entering {
			written := string(util.ResolveEntityNames(util.ResolveNumericReferences(util.UnescapePunctuations(img.Destination))))
			if key := unpercent(written); found[key] == "" {
				found[key] = written
			}
		}
		return ast.WalkContinue, nil
	})
	return found
}

// spacedPicture reads ![a](/path/My Shot.png), which isn't Markdown (a path
// with spaces goes in <>) but is what agents write: only a file's address,
// ending as a picture's does.
type spacedPicture struct{}

var spaced = regexp.MustCompile(`^!\[((?:[^\[\]\\\n]|\\[^\n])*)\]\([ \t]*((?:[^()<>"\n]|\([^()<>"\n]*\))+\.(?i:png|jpe?g|gif|webp|svg|heic|heif|avif|bmp|tiff?|ico))[ \t]*(?:"[^"\n]*"[ \t]*)?\)`)

func (spacedPicture) Trigger() []byte { return []byte{'!'} }

func (spacedPicture) Parse(_ ast.Node, block text.Reader, _ parser.Context) ast.Node {
	line, _ := block.PeekLine()
	m := spaced.FindSubmatch(line)
	if m == nil || !bytes.ContainsAny(m[2], " \t") {
		return nil
	}
	if _, ok := localAddress(string(m[2])); !ok {
		return nil
	}
	block.Advance(len(m[0]))
	link := ast.NewLink()
	link.Destination = m[2]
	return ast.NewImage(link)
}

// ImageType is the kind of picture data is, by its content, "" when it isn't
// one. data may be only its start (512 bytes), except an SVG's.
func ImageType(data []byte) string {
	if t := http.DetectContentType(data); strings.HasPrefix(t, "image/") && (t != "image/bmp" || isBMP(data)) {
		return t
	}
	if len(data) >= 12 && string(data[4:8]) == "ftyp" {
		switch string(data[8:12]) {
		case "heic", "heix", "heim", "heis", "mif1", "msf1":
			return "image/heic"
		case "avif", "avis":
			return "image/avif"
		}
	}
	if bytes.HasPrefix(data, []byte("II*\x00")) || bytes.HasPrefix(data, []byte("MM\x00*")) {
		return "image/tiff"
	}
	if MaybeSVG(data) && isSVG(data) {
		return "image/svg+xml"
	}
	return ""
}

// MaybeSVG: data starts as an SVG's text does.
func MaybeSVG(data []byte) bool {
	return bytes.HasPrefix(bytes.TrimLeft(bytes.TrimPrefix(data, []byte("\ufeff")), " \t\r\n"), []byte("<"))
}

// isBMP: what follows "BM" is a bitmap's header, by its length, not text.
func isBMP(data []byte) bool {
	return len(data) >= 18 && slices.Contains([]uint32{12, 40, 52, 56, 64, 108, 124}, binary.LittleEndian.Uint32(data[14:]))
}

// isSVG: data's outermost element is <svg>, with no words or instructions
// before it (a page's or a script's).
func isSVG(data []byte) bool {
	d := xml.NewDecoder(bytes.NewReader(data))
	d.Strict = false
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil } // only its tags' names are read
	for {
		tok, err := d.RawToken()
		if err != nil {
			return false
		}
		switch t := tok.(type) {
		case xml.StartElement:
			return t.Name.Local == "svg"
		case xml.CharData:
			if len(bytes.Trim(t, "\ufeff \t\r\n")) > 0 {
				return false
			}
		case xml.ProcInst:
			if t.Target != "xml" && t.Target != "xml-stylesheet" {
				return false
			}
		}
	}
}
