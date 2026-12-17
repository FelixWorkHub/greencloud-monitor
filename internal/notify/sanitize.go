package notify

import (
	"errors"
	"html"
	"io"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

type warnings struct {
	list []string
	seen map[string]bool
}

func newWarnings() *warnings { return &warnings{list: []string{}, seen: make(map[string]bool)} }
func (w *warnings) add(msg string) {
	if !w.seen[msg] {
		w.seen[msg] = true
		w.list = append(w.list, msg)
	}
}

var safeName = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]{0,48}$`)

func (w *warnings) removed(what, name string) {
	if safeName.MatchString(name) {
		what += " " + name
	}
	w.add("已移除不安全或不支持的" + what)
}

const badLink = "已移除无效链接，仅支持无用户信息的 HTTPS 地址"

func validLink(v string) bool {
	if strings.ContainsAny(v, `\{}<>"`) || strings.IndexFunc(v, unicode.IsControl) >= 0 || strings.IndexFunc(v, unicode.IsSpace) >= 0 {
		return false
	}
	u, err := url.Parse(v)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.HasSuffix(u.Host, ":") {
		return false
	}
	if port := u.Port(); port != "" {
		if _, err := strconv.ParseUint(port, 10, 16); err != nil {
			return false
		}
	}
	return true
}

// ParseFragment loses attribute quote delimiters. Mark unquoted substitutions
// while token boundaries are available. Nothing from this pass is trusted HTML.
var attrValue = regexp.MustCompile(`=\s*(?:"[^"]*"|'[^']*'|[^\s>]+)`)

const unquoted = "\x01unquoted\x01"

func markUnquoted(src string) (string, error) {
	z := xhtml.NewTokenizer(strings.NewReader(src))
	var b strings.Builder
	for {
		kind := z.Next()
		if kind == xhtml.ErrorToken {
			if z.Err() != io.EOF {
				return "", errors.New("无法解析邮件 HTML")
			}
			return b.String(), nil
		}
		raw := string(z.Raw())
		if kind == xhtml.StartTagToken || kind == xhtml.SelfClosingTagToken {
			raw = attrValue.ReplaceAllStringFunc(raw, func(match string) string {
				v := strings.TrimSpace(match[1:])
				if !strings.HasPrefix(v, `"`) && !strings.HasPrefix(v, "'") && strings.Contains(html.UnescapeString(v), "{{") {
					return "=" + unquoted
				}
				return match
			})
		}
		b.WriteString(raw)
	}
}

func (r *renderer) attributes(n *xhtml.Node) ([]xhtml.Attribute, string) {
	var attrs []xhtml.Attribute
	var href string
	seen := map[string]bool{}
	for _, a := range n.Attr {
		key, v := a.Key, a.Val
		if n.Data == "a" && (key == "target" && v == "_blank" || key == "rel" && v == "noopener noreferrer") {
			continue
		}
		if a.Namespace != "" || seen[key] || v == unquoted || !(slices.Contains(allow.Attributes["*"], key) || slices.Contains(allow.Attributes[n.Data], key)) {
			r.w.removed("属性", key)
			continue
		}
		seen[key] = true
		switch key {
		case "style":
			a.Val = cleanStyle(v, r.w)
			if a.Val == "" {
				if strings.TrimSpace(v) == "" {
					r.w.removed("属性", key)
				}
				continue
			}
		case "title":
			a.Val = r.expand(v)
		case "href":
			dynamic := v == "{{source_url}}" || v == "{{order_url}}" && r.kind == "stock"
			if strings.Contains(v, "{{") {
				a.Val = r.expand(v)
				if !dynamic {
					r.w.add(badLink)
					continue
				}
			}
			if !(dynamic && r.draft) && !validLink(a.Val) {
				r.w.add(badLink)
				continue
			}
			href = a.Val
		default:
			if !validTableAttr(key, v) {
				r.w.removed("属性", key)
				continue
			}
		}
		attrs = append(attrs, a)
	}
	if n.Data == "a" {
		attrs = append(attrs, xhtml.Attribute{Key: "target", Val: "_blank"}, xhtml.Attribute{Key: "rel", Val: "noopener noreferrer"})
	}
	return attrs, href
}

// Rebuild only allowed elements. Values enter text or attributes as data and
// are escaped exactly once by the serializer. Generate plain text from the same walk.
func (r *renderer) sanitize(src string) (string, string, error) {
	marked, err := markUnquoted(src)
	if err != nil {
		return "", "", err
	}
	nodes, err := xhtml.ParseFragment(strings.NewReader(marked), &xhtml.Node{Type: xhtml.ElementNode, Data: "div", DataAtom: atom.Div})
	if err != nil {
		return "", "", errors.New("无法解析邮件 HTML")
	}
	var out, plain strings.Builder
	var walk func(*xhtml.Node)
	walk = func(n *xhtml.Node) {
		switch n.Type {
		case xhtml.TextNode:
			text := r.expand(n.Data)
			out.WriteString(html.EscapeString(text))
			plain.WriteString(text)
			return
		case xhtml.ElementNode:
		default:
			return
		}
		tag := n.Data
		if n.Namespace != "" || oneOf(tag, "script style iframe svg object embed") {
			r.w.removed("标签", tag)
			return
		}
		if !slices.Contains(allow.Tags, tag) {
			r.w.removed("标签", tag)
			for child := range n.ChildNodes() {
				walk(child)
			}
			return
		}
		attrs, href := r.attributes(n)
		out.WriteString("<" + tag)
		for _, a := range attrs {
			out.WriteString(` ` + a.Key + `="` + html.EscapeString(a.Val) + `"`)
		}
		out.WriteByte('>')
		if tag == "br" || tag == "hr" {
			plain.WriteByte('\n')
			return
		}
		block := oneOf(tag, "div p h1 h2 h3 h4 pre li table tr")
		if block {
			plain.WriteByte('\n')
		}
		for child := range n.ChildNodes() {
			walk(child)
		}
		out.WriteString("</" + tag + ">")
		if href != "" {
			plain.WriteString(" (" + href + ")")
		}
		if tag == "td" || tag == "th" {
			plain.WriteByte('\t')
		}
		if block {
			plain.WriteByte('\n')
		}
	}
	for _, n := range nodes {
		walk(n)
	}
	var lines []string
	for line := range strings.SplitSeq(plain.String(), "\n") {
		if text := strings.TrimSpace(line); text != "" {
			lines = append(lines, text)
		}
	}
	return out.String(), strings.Join(lines, "\n"), nil
}
