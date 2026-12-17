package notify

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

type Allowlist struct {
	Tags          []string            `json:"tags"`
	Attributes    map[string][]string `json:"attributes"`
	CSSProperties []string            `json:"css_properties"`
	DisplayValues []string            `json:"display_values"`
}

var tableAttrs = strings.Fields("cellpadding cellspacing border colspan rowspan width align valign")
var allow = Allowlist{
	Tags:       strings.Fields("div p span br hr h1 h2 h3 h4 strong b em i small code pre ul ol li table thead tbody tr th td a"),
	Attributes: map[string][]string{"*": {"style"}, "a": {"href", "title"}, "table": tableAttrs, "td": tableAttrs, "th": tableAttrs},
	CSSProperties: strings.Fields(`color background background-color font-size font-weight font-family
		line-height letter-spacing text-align text-decoration padding padding-top padding-right padding-bottom padding-left
		margin margin-top margin-right margin-bottom margin-left border border-top border-right border-bottom border-left border-radius
		width max-width min-width vertical-align white-space word-break border-collapse display`),
	DisplayValues: strings.Fields("block inline inline-block table table-row table-cell"),
}

var (
	decimal  = regexp.MustCompile(`^[0-9]+$`)
	length   = regexp.MustCompile(`^(?:0|(?:[0-9]+(?:\.[0-9]+)?|\.[0-9]+)(?:px|em|rem|pt|%))$`)
	number   = regexp.MustCompile(`^(?:[0-9]+(?:\.[0-9]+)?|\.[0-9]+)$`)
	fontName = regexp.MustCompile(`^[\p{L}0-9 _-]+$`)
	hexColor = regexp.MustCompile(`^#(?:[a-f0-9]{3,4}|[a-f0-9]{6}|[a-f0-9]{8})$`)
	rgbColor = regexp.MustCompile(`^rgb(a?)\( *([0-9]{1,3}) *, *([0-9]{1,3}) *, *([0-9]{1,3}) *(?:, *(0|1|0?\.[0-9]+) *)?\)$`)
)

func oneOf(v, list string) bool { return slices.Contains(strings.Fields(list), v) }

func validTableAttr(name, v string) bool {
	switch name {
	case "align":
		return oneOf(v, "left center right justify")
	case "valign":
		return oneOf(v, "top middle bottom baseline")
	case "width":
		if pct, ok := strings.CutSuffix(v, "%"); ok {
			n, err := strconv.ParseUint(pct, 10, 8)
			return decimal.MatchString(pct) && err == nil && n <= 100
		}
	case "colspan", "rowspan":
		return decimal.MatchString(v) && strings.Trim(v, "0") != ""
	}
	return decimal.MatchString(v)
}

func validColor(v string) bool {
	if hexColor.MatchString(v) || oneOf(v, "transparent currentcolor black silver gray grey white maroon red purple fuchsia green lime olive yellow navy blue teal aqua orange rebeccapurple") {
		return true
	}
	c := rgbColor.FindStringSubmatch(v)
	if c == nil || (c[1] == "") != (c[5] == "") {
		return false
	}
	for _, part := range c[2:5] {
		if n, _ := strconv.Atoi(part); n > 255 {
			return false
		}
	}
	return true
}

func validCSS(name, value string) bool {
	v := strings.ToLower(strings.TrimSpace(value))
	if v == "" || !slices.Contains(allow.CSSProperties, name) || strings.ContainsAny(v, `\<>`) || strings.IndexFunc(value, unicode.IsControl) >= 0 {
		return false
	}
	compact := strings.Join(strings.Fields(v), "")
	for _, bad := range []string{"url(", "expression(", "@import", "javascript:", "behavior", "/*"} {
		if strings.Contains(compact, bad) {
			return false
		}
	}
	switch name {
	case "color", "background", "background-color":
		return validColor(v)
	case "font-family":
		for _, font := range strings.Split(v, ",") {
			font = strings.TrimSpace(font)
			if len(font) >= 2 && (font[0] == '\'' || font[0] == '"') && font[0] == font[len(font)-1] {
				font = font[1 : len(font)-1]
			}
			if !fontName.MatchString(font) {
				return false
			}
		}
		return true
	case "font-weight":
		return oneOf(v, "normal bold lighter bolder 100 200 300 400 500 600 700 800 900")
	case "line-height":
		return v == "normal" || number.MatchString(v) || length.MatchString(v)
	case "letter-spacing":
		return v == "normal" || length.MatchString(strings.TrimPrefix(v, "-"))
	case "text-align":
		return oneOf(v, "left center right justify start end")
	case "text-decoration":
		return oneOf(v, "none underline overline line-through")
	case "vertical-align":
		return oneOf(v, "top middle bottom baseline sub super text-top text-bottom") || length.MatchString(v)
	case "white-space":
		return oneOf(v, "normal nowrap pre pre-wrap pre-line break-spaces")
	case "word-break":
		return oneOf(v, "normal break-all keep-all break-word")
	case "border-collapse":
		return oneOf(v, "collapse separate")
	case "display":
		return slices.Contains(allow.DisplayValues, v)
	case "border", "border-top", "border-right", "border-bottom", "border-left":
		if v == "none" || v == "0" {
			return true
		}
		parts := strings.Fields(v)
		return len(parts) >= 2 && length.MatchString(parts[0]) && oneOf(parts[1], "solid double dotted dashed") && (len(parts) == 2 || validColor(strings.Join(parts[2:], " ")))
	case "padding", "margin", "border-radius":
		parts := strings.Fields(v)
		for _, part := range parts {
			if !length.MatchString(part) && !(name == "margin" && part == "auto") {
				return false
			}
		}
		return len(parts) <= 4
	case "width", "max-width", "min-width":
		return v == "auto" || length.MatchString(v)
	default:
		return length.MatchString(v) || strings.HasPrefix(name, "margin-") && v == "auto"
	}
}

func cleanStyle(style string, w *warnings) string {
	var keep []string
	for declaration := range strings.SplitSeq(style, ";") {
		if strings.TrimSpace(declaration) == "" {
			continue
		}
		key, value, _ := strings.Cut(declaration, ":")
		key = strings.ToLower(strings.TrimSpace(key))
		if !validCSS(key, value) {
			w.removed("样式属性", key)
			continue
		}
		keep = append(keep, key+": "+strings.TrimSpace(value))
	}
	return strings.Join(keep, "; ")
}
