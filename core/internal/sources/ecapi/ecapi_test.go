package ecapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/FinA1ee/dipwatch/core/internal/sources"
)

// testdata/jd-rtx4090.json is a recorded answer for "RTX 4090 24G", trimmed to
// the fields the adapter reads; it holds no account identifiers.
func TestParseJD(t *testing.T) {
	body, err := os.ReadFile("testdata/jd-rtx4090.json")
	if err != nil {
		t.Fatal(err)
	}
	offers, err := parseJD(body, 30)
	if err != nil {
		t.Fatal(err)
	}
	if len(offers) != 5 {
		t.Fatalf("%d offers, want 5", len(offers))
	}
	first := offers[0]
	if first.PriceMinor != 3536600 || first.Currency != "CNY" || first.SellerType != "official" ||
		!strings.HasPrefix(first.URL, "https://jingfen.jd.com/detail/") || first.ExternalID == "" {
		t.Fatalf("first offer: %+v", first)
	}
	if offers[1].PriceMinor != 3294118 { // ¥32,941.18
		t.Fatalf("second price: %d", offers[1].PriceMinor)
	}
	if offers[3].SellerType != "third_party" {
		t.Fatalf("a POP seller: %+v", offers[3])
	}
}

func TestParseJDUsedAndErrors(t *testing.T) {
	used := `{"code":200,"msg":"suc","data":{"list":[{"itemId":"a","skuName":"【99成新】索尼 WF-1000XM5","owner":"g",
		"materialUrl":"jingfen.jd.com/detail/a.html","priceInfo":{"price":899,"lowestCouponPrice":799},
		"purchasePriceInfo":{"code":200,"purchasePrice":779},"categoryInfo":{"cid3Name":"二手耳机/耳麦"}}]}}`
	offers, err := parseJD([]byte(used), 5)
	if err != nil || len(offers) != 1 || offers[0].Condition != "used" || offers[0].PriceMinor != 77900 {
		t.Fatalf("used: %+v, %v", offers, err)
	}
	// Without a purchase price, the lowest coupon price is what a shopper pays.
	noPurchase := strings.Replace(used, `"code":200,"purchasePrice":779`, `"code":500`, 1)
	if offers, _ := parseJD([]byte(noPurchase), 5); len(offers) != 1 || offers[0].PriceMinor != 79900 {
		t.Fatalf("coupon price: %+v", offers)
	}
	if _, err := parseJD([]byte(`{"code":400,"data":{},"msg":"key_id必须填写"}`), 5); err == nil || !strings.Contains(err.Error(), "key_id") {
		t.Fatalf("api error: %v", err)
	}
	if offers, err := parseJD([]byte(`{"code":200,"msg":"suc","data":{}}`), 5); err != nil || len(offers) != 0 {
		t.Fatalf("no results: %+v, %v", offers, err)
	}
}

func TestJDRequestAndKeyNotInErrors(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.Path + "?" + r.URL.RawQuery
		_, _ = w.Write([]byte(`{"code":200,"msg":"suc","data":{"list":[]}}`))
	}))
	defer srv.Close()
	j := &JD{HTTP: srv.Client(), URL: srv.URL, APIKey: "secret-key", KeyID: "J1"}
	if _, err := j.Search(context.Background(), sources.Query{Product: "索尼 WF-1000XM5", Limit: 50}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"/jingdong/getJdUnionItems?", "key_id=J1", "pageSize=30", "sortName=inOrderCount30Days"} {
		if !strings.Contains(got, want) {
			t.Errorf("request %q lacks %q", got, want)
		}
	}

	srv.Close() // now the request fails at the transport
	_, err := j.Search(context.Background(), sources.Query{Product: "x", Limit: 1})
	if err == nil || strings.Contains(err.Error(), "secret-key") {
		t.Fatalf("transport error must not show the key: %v", err)
	}
}

// The API hands out a new itemId for the same listing on every call; only the
// part after the last "_" stays. Tokens below are from production (RTX 5090).
func TestJDExternalIDIsStable(t *testing.T) {
	item := func(id, title, price string) string {
		return `{"itemId":"` + id + `","skuName":"` + title + `","owner":"p","materialUrl":"jingfen.jd.com/detail/` + id + `.html",
			"priceInfo":{"price":` + price + `},"purchasePriceInfo":{"code":200,"purchasePrice":` + price + `},"shopInfo":{"shopName":"s"}}`
	}
	parse := func(items ...string) []sources.Offer {
		offers, err := parseJD([]byte(`{"code":200,"msg":"suc","data":{"list":[`+strings.Join(items, ",")+`]}}`), 10)
		if err != nil {
			t.Fatal(err)
		}
		return offers
	}
	a := parse(item("3o4JislqPR4F3lmul0IeF3lmul0Ie4_3cvPR8fblXsCx6OpPR", "RTX 5090", "33899"))[0]
	b := parse(item("3o4JislqPR4F3fJ1QlOJF3fJ1QlOJ4_3cvPR8fblXsCx6OpPR", "RTX 5090", "32000"))[0]
	if a.ExternalID != "jd-3cvPR8fblXsCx6OpPR" || b.ExternalID != a.ExternalID {
		t.Fatalf("same listing, new token: %q vs %q", a.ExternalID, b.ExternalID)
	}
	// Same shop and title, another item (another price): another listing.
	if c := parse(item("1Z4On3AUGPxdJ2eO3nkDdJ2eO3nkD4_3fgGzik0Lt3Sn07RC3", "RTX 5090", "35199"))[0]; c.ExternalID == a.ExternalID {
		t.Fatal("another item under the same title must be another listing")
	}
	// An id without the separator is kept whole.
	if o := parse(item("plain", "RTX 5090", "1"))[0]; o.ExternalID != "plain" {
		t.Fatalf("plain id: %q", o.ExternalID)
	}
	// The same listing twice in one answer collapses to the cheaper.
	got := parse(item("x1_3cvPR8fblXsCx6OpPR", "RTX 5090", "100"), item("x2_3cvPR8fblXsCx6OpPR", "RTX 5090", "90"))
	if len(got) != 1 || got[0].PriceMinor != 9000 || got[0].URL != "https://jingfen.jd.com/detail/x2_3cvPR8fblXsCx6OpPR.html" {
		t.Fatalf("duplicates in one answer: %+v", got)
	}
}

func TestJDLookup(t *testing.T) {
	item := func(id, title string) string {
		return `{"itemId":"` + id + `","skuName":"` + title + `","owner":"p","materialUrl":"jingfen.jd.com/detail/` + id + `.html",
			"priceInfo":{"price":36283.79},"purchasePriceInfo":{"code":200,"purchasePrice":36283.79},"shopInfo":{"shopName":"s"}}`
	}
	var answer string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("keyword") != "RTX 5090 32G" {
			t.Errorf("keyword %q, want the listing title", r.URL.Query().Get("keyword"))
		}
		_, _ = w.Write([]byte(answer))
	}))
	defer srv.Close()
	j := &JD{HTTP: srv.Client(), URL: srv.URL, APIKey: "k", KeyID: "J1"}
	stored := parseOne(t, item("old_3cvPR8fblXsCx6OpPR", "RTX 5090 32G")).ExternalID

	// Among several results, the one with the stored id is the listing.
	answer = `{"code":200,"msg":"suc","data":{"list":[` + item("x_other", "RTX 5090 32G D") + `,` + item("new_3cvPR8fblXsCx6OpPR", "RTX 5090 32G") + `]}}`
	o, ok, err := j.Lookup(context.Background(), stored, "RTX 5090 32G")
	if err != nil || !ok || o.ExternalID != stored || o.PriceMinor != 3628379 {
		t.Fatalf("found: %+v, %v, %v", o, ok, err)
	}
	// Results without the stored id: the listing is gone.
	answer = `{"code":200,"msg":"suc","data":{"list":[` + item("x_other", "RTX 5090 32G D") + `]}}`
	if _, ok, err := j.Lookup(context.Background(), stored, "RTX 5090 32G"); ok || err != nil {
		t.Fatalf("other listing: ok %v, %v", ok, err)
	}
	answer = `{"code":200,"msg":"suc","data":{"list":[]}}`
	if _, ok, err := j.Lookup(context.Background(), stored, "RTX 5090 32G"); ok || err != nil {
		t.Fatalf("gone: ok %v, %v", ok, err)
	}
}

func parseOne(t *testing.T, item string) sources.Offer {
	t.Helper()
	offers, err := parseJD([]byte(`{"code":200,"msg":"suc","data":{"list":[`+item+`]}}`), 1)
	if err != nil || len(offers) != 1 {
		t.Fatalf("parse: %+v, %v", offers, err)
	}
	return offers[0]
}
