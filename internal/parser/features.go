package parser

import (
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/net/html"
	"greencloud-monitor/internal/model"
)

var (
	ramRE      = regexp.MustCompile(`(?i)^([0-9]+)\s*(MB|GB)$`)
	cpuRE      = regexp.MustCompile(`(?i)^([0-9]+)\s+cores?\s*@\s*(.+)$`)
	diskRE     = regexp.MustCompile(`(?i)^([0-9]+)\s*(GB|TB)`)
	locationRE = regexp.MustCompile(`(?i)^location:\s*`)
)

func clean(s string) string { return strings.Join(strings.Fields(s), " ") }

// Labels and billing cycles exclude descendant text (including the value or price).
func directText(s *goquery.Selection) string {
	var parts []string
	for _, node := range s.Contents().Nodes {
		if node.Type == html.TextNode {
			parts = append(parts, node.Data)
		}
	}
	return clean(strings.Join(parts, " "))
}

func parseFeatures(p *model.ParsedProduct, card *goquery.Selection, prefix string) {
	seen := make(map[string]bool)
	note := func(s string) {
		if s != "" && !seen[s] {
			p.Notes = append(p.Notes, s)
			seen[s] = true
		}
	}
	card.Find(".product-desc > p" + prefix + "-description, .product-desc > ul > li").Each(func(_ int, el *goquery.Selection) {
		if el.Is("p") {
			note(clean(el.Text()))
			return
		}
		f := model.Feature{Label: directText(el), Value: clean(el.Find("span.feature-value").Text())}
		p.Features = append(p.Features, f)
		switch strings.ToLower(f.Label) {
		case "ram":
			p.RAMMB = quantity(ramRE.FindStringSubmatch(f.Value), "GB")
		case "cpu":
			p.Cores = quantity(cpuRE.FindStringSubmatch(f.Value), "")
		case "hard drive", "disk", "storage":
			p.DiskGB = quantity(diskRE.FindStringSubmatch(f.Value), "TB")
		case "location":
			p.LocationDisplay = clean(locationRE.ReplaceAllString(f.Value, ""))
			p.LocationKey = strings.ToLower(p.LocationDisplay)
		case "note":
			note(f.Value)
		}
	})
}

func quantity(match []string, largerUnit string) *int {
	if match == nil {
		return nil
	}
	n, err := strconv.Atoi(match[1])
	if err != nil {
		return nil
	}
	if largerUnit != "" && strings.EqualFold(match[2], largerUnit) {
		if n > math.MaxInt/1024 {
			return nil
		}
		n *= 1024
	}
	return &n
}
