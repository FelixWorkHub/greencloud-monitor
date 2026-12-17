package parser

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"
	"greencloud-monitor/internal/model"
)

func parse(t *testing.T, body string) *model.ParseResult {
	t.Helper()
	r, err := ParseWHMCS(model.DefaultSourceURL, []byte(body))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func fixture(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../../testdata/budget_kvm_42.html")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestBudgetKVM(t *testing.T) {
	body := fixture(t)
	r := parse(t, body)
	if r.Title != "Budget KVM Sale" || len(r.Products) != 42 || r.ValidNumericCount != 41 || r.UnknownCount != 0 || r.StructureDrift || r.StrictCardCount != 42 || r.BroadCardCount != 42 {
		t.Fatalf("page counts: %+v", r)
	}
	ids := strings.Fields(`2623 2625 1177 1179 2125 2123 2017 2019 1541 1543 1331 1333 2431 2433 1587 1589 2105 2107 2257 2259 1021 1023 2405 2407 1243 1245 1975 1977 2581 2583 2925 2927 1353 1355 1429 1483 1303 1305 1513 1515 1983 1985`)
	byID := make(map[string]model.ParsedProduct)
	locations := make(map[string]int)
	prices := make(map[int64]int)
	var notes, liNotes int
	for i, p := range r.Products {
		if p.ExternalID != ids[i] || p.Name == "" || p.Slug == "" || p.OrderURL != model.DefaultSourceURL+"/"+p.Slug || p.ParseReason != "" {
			t.Errorf("identity %d: %+v", i, p)
		}
		byID[p.ExternalID] = p
		locations[p.LocationKey]++
		if p.ExternalID == "1245" {
			if p.Name != "BudgetKVMCUK-3" || p.StockState != model.StockStateUnmetered || p.Qty != nil || p.QtyRaw != "" || len(p.Notes) != 1 {
				t.Errorf("unmetered: %+v", p)
			}
		} else if p.StockState != model.StockStateOutOfStock || p.Qty == nil || *p.Qty != 0 || p.QtyRaw != "0 Available" {
			t.Errorf("sold out: %+v", p)
		}
		if p.PriceMinor == nil || p.Currency != "USD" || p.CycleRaw != "Annually" || p.Cycle != "annual" {
			t.Fatalf("price: %+v", p)
		}
		prices[*p.PriceMinor]++
		ram, disk, cores, price := 4096, 35, 2, int64(2500)
		if i%2 == 1 {
			ram, disk, cores, price = 8192, 60, 4, 4500
		}
		if p.RAMMB == nil || *p.RAMMB != ram || p.DiskGB == nil || *p.DiskGB != disk || p.Cores == nil || *p.Cores != cores || *p.PriceMinor != price {
			t.Errorf("specs: %+v", p)
		}
		notes += len(p.Notes)
		for _, f := range p.Features {
			if f.Label == "Note" {
				liNotes++
			}
			if p.ExternalID == "1985" && f.Label == "Backup/Snapshot" {
				t.Error("invented backup")
			}
		}
	}
	if len(byID) != 42 || len(locations) != 21 || prices[2500] != 21 || prices[4500] != 21 || liNotes != 6 || notes != 9 {
		t.Errorf("IDs %d, locations %v, prices %v, notes %d/%d", len(byID), locations, prices, liNotes, notes)
	}
	if byID["2125"].LocationDisplay != "Ogden, UT" || byID["2125"].LocationKey != "ogden, ut" || !slices.Contains(byID["1985"].Features, model.Feature{Label: "Control Panel", Value: "Virtfustion"}) {
		t.Error("location or control panel normalization")
	}
}

func TestShuffledCards(t *testing.T) {
	b := fixture(t)
	original := parse(t, b)
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	cards := doc.Find(".product").Remove()
	perm := rand.New(rand.NewPCG(1, 2)).Perm(cards.Length())
	doc.Find(".col-md-6").Each(func(i int, col *goquery.Selection) { col.AppendSelection(cards.Eq(perm[i])) })
	body, err := doc.Html()
	if err != nil {
		t.Fatal(err)
	}
	shuffled := parse(t, body)
	for i, k := range perm {
		if !reflect.DeepEqual(shuffled.Products[i], original.Products[k]) {
			t.Fatalf("card %d changed after shuffling", k)
		}
	}
}

const (
	qtyNode = `<span class="qty">3 Available</span>`
	path    = `/billing/store/budget-kvm-sale/item-1`
	start   = `<html lang="EN-US"><body><h1>Wrong</h1><section id="order-standard_cart"><section class="cart-body">
        <div class="header-lined"><h1> Sale &amp;   More </h1></div><div class="products" id="products"><div class="row row-eq-height">`
	end = `</div></div></section></section></body></html>`
)

func card(id int) string {
	return fmt.Sprintf(`<div class="col-md-6"><div id="product%[1]d" class="product clearfix">
        <header><span id="product%[1]d-name">Plan &lt;script&gt;alert(1)&lt;/script&gt;</span>%[2]s</header>
        <div class="product-desc"><p id="product%[1]d-description"><strong>A &amp; B</strong></p><ul>
        <li><span class="feature-value">8GB</span> ram</li><li><span class="feature-value">2 TB NVMe</span> Storage</li>
        <li><span class="feature-value">A &amp; B</span> Note</li><li><span class="feature-value">C</span> Note</li></ul></div>
        <footer><div id="product%[1]d-price" class="product-pricing"><span class="price">$3.07 USD</span><br>aNnUaLlY</div>
        <a class="btn-order-now" id="product%[1]d-order-button" href="/billing/store/budget-kvm-sale/item-%[1]d">Order Now</a></footer>
        </div></div>`, id, qtyNode)
}

func TestPositiveAndDrift(t *testing.T) {
	r := parse(t, start+card(1)+`<div class="product"></div>`+end)
	p := r.Products[0]
	if r.Title != "Sale & More" || !r.StructureDrift || r.StrictCardCount != 1 || r.BroadCardCount != 2 ||
		p.StockState != "in_stock" || p.Qty == nil || *p.Qty != 3 || p.Name != "Plan <script>alert(1)</script>" ||
		!slices.Equal(p.Notes, []string{"A & B", "C"}) || p.RAMMB == nil || *p.RAMMB != 8192 || p.DiskGB == nil ||
		*p.DiskGB != 2048 || p.PriceMinor == nil || *p.PriceMinor != 307 || p.Cycle != "annual" {
		t.Errorf("unexpected: %+v", r)
	}
	r = parse(t, start+strings.NewReplacer("$3.07 USD", "EUR 10", "aNnUaLlY", "Monthly", "3 Available", "2147483647&nbsp; Available").Replace(card(1))+end)
	p = r.Products[0]
	if p.PriceMinor != nil || p.Currency != "" || p.PriceRaw != "EUR 10" || p.Cycle != "" || p.CycleRaw != "Monthly" || p.Qty == nil || *p.Qty != 2147483647 {
		t.Errorf("unexpected: %+v", p)
	}
}

func TestCardAnomalies(t *testing.T) {
	// One unknown in five is accepted, with no fabricated numeric quantity.
	rest := card(2) + card(3) + card(4) + card(5) + end
	for _, tc := range []struct{ from, to, reason string }{
		{"3 Available", "-1 Available", "invalid_qty"}, {"3 Available", "", "invalid_qty"},
		{"3 Available", "2147483648 Available", "invalid_qty"}, {"3 Available", "+3 Available", "invalid_qty"},
		{qtyNode, qtyNode + qtyNode, "multiple_qty_nodes"}, {"product1-name", "other", "missing_name"},
		{"btn-order-now", "btn-order-now disabled", "button_stock_conflict"}, {"<a class", "<a disabled class", "button_stock_conflict"},
		{"Order Now", "Out of Stock", "button_stock_conflict"}, {"Order Now", "Sold OUT", "button_stock_conflict"}, {"Order Now", "Unavailable", "button_stock_conflict"},
		{"href=", "data-href=", "invalid_order_url"},
	} {
		p := parse(t, start+strings.Replace(card(1), tc.from, tc.to, 1)+rest).Products[0]
		if p.StockState != "unknown" || p.Qty != nil || p.ParseReason != tc.reason {
			t.Errorf("%+v: %+v", tc, p)
		}
	}
	for _, link := range []string{"javascript:alert(1)", "https://invalid.com" + path, "http://greencloudvps.com" + path, "https://user@greencloudvps.com" + path, "https://greencloudvps.com:443" + path, path + "?x", path + "?", path + "#hash", path + "/more", path + "A", path + "%2Fmore", "/other/slug", ""} {
		p := parse(t, start+strings.Replace(card(1), path, link, 1)+rest).Products[0]
		if p.StockState != "unknown" || p.ParseReason != "invalid_order_url" || p.Qty != nil || p.OrderURL != "" || p.Slug != "" {
			t.Errorf("%q: %+v", link, p)
		}
	}
	for _, missing := range []string{"$3.07 USD", "product-desc", "feature-value"} {
		first := strings.NewReplacer(qtyNode, "", missing, "").Replace(card(1))
		p := parse(t, start+first+rest).Products[0]
		if p.StockState != "unknown" || p.Qty != nil {
			t.Errorf("incomplete: %+v", p)
		}
	}
}

func TestQualityGates(t *testing.T) {
	valid := start + card(1) + end
	bad := strings.Replace(card(1), "3 Available", "-1 Available", 1)
	for _, tc := range []struct {
		body string
		want error
	}{
		{start + end, ErrZeroProducts}, {start + card(1) + card(1) + end, ErrDuplicatePID},
		{strings.Replace(valid, `id="product1"`, "", 1), ErrInvalidPID}, {start + card(0) + end, ErrInvalidPID},
		{strings.Replace(valid, "EN-US", "fr", 1), ErrInvalidStructure}, {strings.Replace(valid, "Sale &amp;   More", "", 1), ErrInvalidStructure},
		{strings.Replace(valid, "cart-body", "cart", 1), ErrInvalidStructure}, {"<html></html>", ErrInvalidStructure},
		{start + card(1) + `</div><!-- </div> --><script>"</div>"</script>`, ErrTruncatedHTML},
		{strings.Replace(valid, qtyNode, "", 1), ErrNoValidQty}, {start + bad + end, ErrNoValidQty},
		{strings.Replace(valid, "3 Available", "", 1), ErrNoValidQty},
		{start + bad + card(2) + card(3) + card(4) + end, ErrHighAnomalyRatio},
	} {
		if got, err := ParseWHMCS(model.DefaultSourceURL, []byte(tc.body)); got != nil || !errors.Is(err, tc.want) {
			t.Errorf("got %v, %v want %v", got, err, tc.want)
		}
	}
	for _, marker := range []string{"cf-browser-verification", "cf_chl_opt", "/cdn-cgi/challenge-platform", `<form method="post" id="challenge-form">`, "Just a moment...", "Attention Required! | Cloudflare"} {
		if got, err := ParseWHMCS(model.DefaultSourceURL, []byte(marker)); got != nil || !errors.Is(err, ErrChallengeDetected) {
			t.Errorf("challenge %s: %v", marker, err)
		}
	}
}

func TestOrderURLScope(t *testing.T) {
	body := []byte(start + strings.Replace(card(1), path, "item-1", 1) + end)
	for _, source := range []string{"http://greencloudvps.com/category/", "https://other.invalid/category/", "https://greencloudvps.com:443/category/"} {
		if got, err := ParseWHMCS(source, body); got != nil || !errors.Is(err, ErrNoValidQty) {
			t.Errorf("%s: %v, %v", source, got, err)
		}
	}
	r, err := ParseWHMCS("https://GREENcloudvps.com/category/", body)
	if err != nil {
		t.Fatal(err)
	}
	if p := r.Products[0]; p.Slug != "item-1" || p.OrderURL != "https://greencloudvps.com/category/item-1" {
		t.Fatal(p)
	}
}
