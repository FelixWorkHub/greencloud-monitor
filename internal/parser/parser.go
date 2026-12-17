// Package parser validates WHMCS standard_cart pages before they reach the stock engine.
package parser

import (
	"bytes"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/net/html"
	"greencloud-monitor/internal/model"
)

var (
	ErrChallengeDetected = errors.New("WHMCS: challenge detected")
	ErrTruncatedHTML     = errors.New("WHMCS: unclosed products container")
	ErrInvalidStructure  = errors.New("WHMCS: invalid page structure")
	ErrZeroProducts      = errors.New("WHMCS: no product cards")
	ErrInvalidPID        = errors.New("WHMCS: invalid product ID")
	ErrDuplicatePID      = errors.New("WHMCS: duplicate product ID")
	ErrNoValidQty        = errors.New("WHMCS: no valid numeric stock")
	ErrHighAnomalyRatio  = errors.New("WHMCS: too many unknown products")

	pidRE     = regexp.MustCompile(`^product([1-9][0-9]*)$`)
	slugRE    = regexp.MustCompile(`^[a-z0-9-]+$`)
	qtyRE     = regexp.MustCompile(`^([0-9]+) Available$`)
	priceRE   = regexp.MustCompile(`^\$([0-9]+)\.([0-9]{2}) USD$`)
	soldOutRE = regexp.MustCompile(`(?i)out of stock|sold out|unavailable`)
)

// ParseWHMCS returns no partial snapshot on a page-level failure.
func ParseWHMCS(sourceURL string, htmlBytes []byte) (*model.ParseResult, error) {
	if err := checkEnvelope(htmlBytes); err != nil {
		return nil, err
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(htmlBytes))
	if err != nil {
		return nil, ErrInvalidStructure
	}
	lang := doc.Find("html[lang]").AttrOr("lang", "")
	cart := doc.Find("#order-standard_cart .cart-body")
	title := clean(cart.ChildrenFiltered(".header-lined").ChildrenFiltered("h1").First().Text())
	container := cart.ChildrenFiltered("div#products.products")
	if !strings.HasPrefix(strings.ToLower(lang), "en") || title == "" || container.Length() != 1 {
		return nil, ErrInvalidStructure
	}
	cards := container.ChildrenFiltered(".row.row-eq-height").ChildrenFiltered(".col-md-6").ChildrenFiltered("div.product.clearfix")
	if cards.Length() == 0 {
		return nil, ErrZeroProducts
	}
	result := &model.ParseResult{Title: title, StrictCardCount: cards.Length(), BroadCardCount: container.Find(".product").Length()}
	result.StructureDrift = result.BroadCardCount != result.StrictCardCount
	source, err := url.Parse(sourceURL)
	if err != nil {
		return nil, ErrInvalidStructure
	}
	seen := make(map[string]bool, cards.Length())
	for i := 0; i < cards.Length(); i++ {
		card := cards.Eq(i)
		match := pidRE.FindStringSubmatch(card.AttrOr("id", ""))
		if match == nil {
			return nil, ErrInvalidPID
		}
		id := match[1]
		if seen[id] {
			return nil, ErrDuplicatePID
		}
		seen[id] = true
		p := parseCard(source, card, id)
		switch p.StockState {
		case model.StockStateInStock, model.StockStateOutOfStock:
			result.ValidNumericCount++
		case model.StockStateUnknown:
			result.UnknownCount++
		}
		result.Products = append(result.Products, p)
	}
	if result.ValidNumericCount == 0 {
		return nil, ErrNoValidQty
	}
	if result.UnknownCount*5 > len(result.Products) {
		return nil, ErrHighAnomalyRatio
	}
	return result, nil
}

// The DOM parser repairs missing end tags. Check the original token stream first.
func checkEnvelope(body []byte) error {
	lower := bytes.ToLower(body)
	for _, marker := range []string{"cf-browser-verification", "cf_chl_opt", "/cdn-cgi/challenge-platform", "just a moment...", "attention required! | cloudflare"} {
		if bytes.Contains(lower, []byte(marker)) {
			return ErrChallengeDetected
		}
	}
	z := html.NewTokenizer(bytes.NewReader(body))
	depth, containers := 0, 0
	for {
		switch z.Next() {
		case html.ErrorToken:
			if depth > 0 {
				return ErrTruncatedHTML
			}
			if containers != 1 {
				return ErrInvalidStructure
			}
			return nil
		case html.StartTagToken, html.SelfClosingTagToken:
			name, more := z.TagName()
			div, form := string(name) == "div", string(name) == "form"
			if !div && !form {
				continue
			}
			isProducts := false
			for more {
				key, val, next := z.TagAttr()
				more = next
				if string(key) != "id" {
					continue
				}
				if form && strings.EqualFold(string(val), "challenge-form") {
					return ErrChallengeDetected
				}
				if div && string(val) == "products" {
					isProducts = true
				}
			}
			if isProducts {
				containers++
			}
			// A self-closing slash on a non-void HTML div does not close it.
			if div && (depth > 0 || isProducts) {
				depth++
			}
		case html.EndTagToken:
			name, _ := z.TagName()
			if depth > 0 && string(name) == "div" {
				depth--
			}
		}
	}
}

func parseCard(source *url.URL, card *goquery.Selection, id string) model.ParsedProduct {
	prefix := "#product" + id
	p := model.ParsedProduct{ExternalID: id, StockState: model.StockStateUnknown, Features: []model.Feature{}, Notes: []string{}}
	p.Name = clean(card.Find("header > span" + prefix + "-name").First().Text())
	button := card.Find("footer > a.btn-order-now" + prefix + "-order-button[href]")
	if button.Length() == 1 {
		p.OrderURL, p.Slug = orderURL(source, button.AttrOr("href", ""))
	}
	pricing := card.Find("footer > div.product-pricing" + prefix + "-price")
	p.PriceRaw = clean(pricing.ChildrenFiltered("span.price").Text())
	if m := priceRE.FindStringSubmatch(p.PriceRaw); m != nil {
		if cents, err := strconv.ParseInt(m[1]+m[2], 10, 64); err == nil {
			p.PriceMinor, p.Currency = &cents, "USD"
		}
	}
	p.CycleRaw = directText(pricing)
	if strings.EqualFold(p.CycleRaw, "Annually") {
		p.Cycle = "annual"
	}
	parseFeatures(&p, card, prefix)

	qty := card.Find("header > span.qty")
	p.QtyRaw = clean(qty.Text())
	switch {
	case p.Name == "":
		p.ParseReason = "missing_name"
	case p.OrderURL == "":
		p.ParseReason = "invalid_order_url"
	case qty.Length() > 1:
		p.ParseReason = "multiple_qty_nodes"
	case qty.Length() == 0:
		hasFeature := slices.ContainsFunc(p.Features, func(f model.Feature) bool {
			return f.Label != "" && f.Value != ""
		})
		if p.PriceRaw == "" || !hasFeature {
			p.ParseReason = "incomplete_unmetered"
		} else {
			p.StockState = model.StockStateUnmetered
		}
	default:
		match := qtyRE.FindStringSubmatch(p.QtyRaw)
		if match == nil {
			p.ParseReason = "invalid_qty"
			break
		}
		n, err := strconv.ParseInt(match[1], 10, 32)
		_, disabled := button.Attr("disabled")
		switch {
		case err != nil:
			p.ParseReason = "invalid_qty"
		case n == 0:
			p.StockState, p.Qty = model.StockStateOutOfStock, new(int)
		case disabled || button.HasClass("disabled") || soldOutRE.MatchString(clean(button.Text())):
			p.ParseReason = "button_stock_conflict"
		default:
			p.StockState, p.Qty = model.StockStateInStock, new(int(n))
		}
	}
	return p
}

func orderURL(source *url.URL, href string) (string, string) {
	if source == nil || source.Scheme != "https" || !strings.EqualFold(source.Host, model.DefaultSourceHost) || source.User != nil ||
		href == "" || strings.ContainsAny(href, "%?#\\") {
		return "", ""
	}
	u, err := source.Parse(href)
	if err != nil || u.Scheme != "https" || !strings.EqualFold(u.Host, source.Host) || u.User != nil || u.Opaque != "" ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawPath != "" {
		return "", ""
	}
	slug, ok := strings.CutPrefix(u.Path, strings.TrimRight(source.Path, "/")+"/")
	if !ok || !slugRE.MatchString(slug) {
		return "", ""
	}
	u.Host = model.DefaultSourceHost
	return u.String(), slug
}
