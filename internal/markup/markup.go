// Package markup flattens the HTML of forum posts into plain text.
package markup

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/net/html"
)

var (
	blankRuns = regexp.MustCompile(`\n{3,}`)
	spaceRuns = regexp.MustCompile(`[ \t\r\n\f]+`)
	lineEdges = regexp.MustCompile(`(?m)[ \t]+$`)
)

// renderer flattens post markup into plain text that keeps the structure a
// reader needs: quotes, code blocks, lists and link targets.
type renderer struct {
	base *url.URL
	out  strings.Builder
}

// Text renders the selected post markup, resolving links against base.
func Text(sel *goquery.Selection, base *url.URL) string {
	r := &renderer{base: base}
	for _, n := range sel.Nodes {
		r.children(n, false)
	}
	return tidy(r.out.String())
}

func tidy(s string) string {
	s = lineEdges.ReplaceAllString(s, "")
	s = blankRuns.ReplaceAllString(s, "\n\n")
	return strings.TrimSpace(s)
}

func (r *renderer) children(n *html.Node, pre bool) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		r.node(c, pre)
	}
}

func (r *renderer) node(n *html.Node, pre bool) {
	switch n.Type {
	case html.TextNode:
		if pre {
			r.out.WriteString(n.Data)
			return
		}
		text := spaceRuns.ReplaceAllString(n.Data, " ")
		if strings.HasSuffix(r.out.String(), "\n") || r.out.Len() == 0 {
			text = strings.TrimLeft(text, " ")
		}
		r.out.WriteString(text)
		return
	case html.ElementNode:
	default:
		return
	}

	switch n.Data {
	case "script", "style", "cite":
	case "br":
		r.out.WriteString("\n")
	case "blockquote":
		r.quote(n)
	case "div":
		if hasClass(n, "codebox") {
			r.code(n)
			return
		}
		r.block(n, pre)
	case "pre":
		r.block(n, true)
	case "p", "ul", "ol", "table", "tr", "h1", "h2", "h3", "h4", "dl", "dd", "dt":
		r.block(n, pre)
	case "li":
		r.newline()
		r.out.WriteString("- ")
		r.children(n, pre)
		r.newline()
	case "img":
		r.image(n)
	case "a":
		r.link(n, pre)
	default:
		r.children(n, pre)
	}
}

func (r *renderer) newline() {
	if r.out.Len() > 0 && !strings.HasSuffix(r.out.String(), "\n") {
		r.out.WriteString("\n")
	}
}

func (r *renderer) block(n *html.Node, pre bool) {
	r.newline()
	r.children(n, pre)
	r.newline()
}

func (r *renderer) quote(n *html.Node) {
	inner := &renderer{base: r.base}
	inner.children(n, false)
	who := ""
	if cite := goquery.NewDocumentFromNode(n).Find("cite").First(); cite.Length() > 0 && cite.Closest("blockquote").Get(0) == n {
		who = strings.TrimSpace(spaceRuns.ReplaceAllString(cite.Text(), " "))
	}
	r.newline()
	if who != "" {
		r.out.WriteString("> " + who + "\n")
	}
	for _, line := range strings.Split(tidy(inner.out.String()), "\n") {
		r.out.WriteString(strings.TrimRight("> "+line, " ") + "\n")
	}
}

func (r *renderer) code(n *html.Node) {
	code := goquery.NewDocumentFromNode(n).Find("code").First().Text()
	r.newline()
	r.out.WriteString("```\n" + strings.Trim(code, "\n") + "\n```\n")
}

func (r *renderer) image(n *html.Node) {
	alt := attr(n, "alt")
	if hasClass(n, "smilies") || hasClass(n, "emoji") {
		r.out.WriteString(alt)
		return
	}
	src := Abs(r.base, attr(n, "src"))
	if src == "" {
		return
	}
	r.out.WriteString("[image: " + src + "]")
}

func (r *renderer) link(n *html.Node, pre bool) {
	inner := &renderer{base: r.base}
	inner.children(n, pre)
	text := strings.TrimSpace(inner.out.String())
	href := Abs(r.base, attr(n, "href"))
	switch {
	case href == "" || strings.HasPrefix(attr(n, "href"), "#"):
		r.out.WriteString(text)
	case text == "" || text == href || text == strings.TrimSpace(attr(n, "href")):
		r.out.WriteString(href)
	case strings.Contains(text, "[image: "):
		r.out.WriteString(text + " " + href)
	// phpBB shortens long URLs in the link text; the target says it all.
	case strings.Contains(text, " ... ") && strings.HasPrefix(text, "http"):
		r.out.WriteString(href)
	default:
		r.out.WriteString(text + " (" + href + ")")
	}
}

// Abs resolves a link against the board and drops the session id phpBB
// appends for clients it has not seen a cookie from.
func Abs(base *url.URL, ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" || strings.HasPrefix(ref, "javascript:") || strings.HasPrefix(ref, "data:") {
		return ""
	}
	u, err := base.Parse(ref)
	if err != nil {
		return ref
	}
	if q := u.Query(); q.Has("sid") {
		q.Del("sid")
		u.RawQuery = q.Encode()
	}
	return u.String()
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func hasClass(n *html.Node, class string) bool {
	for _, c := range strings.Fields(attr(n, "class")) {
		if c == class {
			return true
		}
	}
	return false
}
