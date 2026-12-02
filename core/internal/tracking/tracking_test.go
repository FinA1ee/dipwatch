package tracking

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/FinA1ee/dipwatch/core/internal/alerts"
	"github.com/FinA1ee/dipwatch/core/internal/db"
	"github.com/FinA1ee/dipwatch/core/internal/guard"
	"github.com/FinA1ee/dipwatch/core/internal/notify"
	"github.com/FinA1ee/dipwatch/core/internal/store"
)

func setup(t *testing.T) (context.Context, *pgxpool.Pool) {
	t.Helper()
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	if err := db.Migrate(ctx, url); err != nil {
		t.Fatal(err)
	}
	pool, err := db.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return ctx, pool
}

func products(t *testing.T, ctx context.Context, q *store.Queries, n int) []int64 {
	t.Helper()
	suffix := fmt.Sprint(time.Now().UnixNano())
	ids := make([]int64, n)
	for i := range ids {
		p, err := q.UpsertProduct(ctx, store.UpsertProductParams{CanonicalName: fmt.Sprintf("Track Test %s %d", suffix, i)})
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = p.ID
	}
	return ids
}

var anyStock = []alerts.Rule{{Type: alerts.RuleBackInStock}}

func TestTrackingLimitsAndUpdates(t *testing.T) {
	ctx, pool := setup(t)
	s := &Service{DB: pool} // default limits: 3 products, 2 stores, invite-only
	id := fmt.Sprintf("track-%d", time.Now().UnixNano())
	v := guard.Viewer{UserID: id, Email: id + "@example.test"}
	if _, err := s.Save(ctx, v, products(t, ctx, store.New(pool), 1)[0], "", anyStock, []string{"kakaku"}, nil, "", 0); !errors.Is(err, guard.ErrInviteOnly) {
		t.Fatalf("uninvited member: %v", err)
	}
	v.Admin = true // admins need no invite
	t.Cleanup(func() { _ = store.New(pool).DeleteUser(context.Background(), id) })
	ids := products(t, ctx, store.New(pool), 4)
	at := []string{"kakaku"}

	if _, err := s.Save(ctx, guard.Viewer{}, ids[0], "", anyStock, at, nil, "", 0); !errors.Is(err, ErrNotMember) {
		t.Fatalf("visitor: %v", err)
	}
	if _, err := s.Save(ctx, v, ids[0], strings.Repeat("备", MaxNoteRune+1), anyStock, at, nil, "", 0); !errors.Is(err, ErrNoteTooLong) {
		t.Fatalf("long note: %v", err)
	}
	if _, err := s.Save(ctx, v, ids[0], "", []alerts.Rule{{Type: alerts.RuleDrop}}, at, nil, "", 0); err == nil {
		t.Fatal("invalid rule accepted")
	}
	if _, err := s.Save(ctx, v, ids[0], "", anyStock, nil, nil, "", 0); !errors.Is(err, ErrStores) {
		t.Fatalf("no store: %v", err)
	}
	if _, err := s.Save(ctx, v, ids[0], "", anyStock, []string{"kakaku", "smzdm", "jd"}, nil, "", 0); !errors.Is(err, ErrStores) {
		t.Fatalf("three stores with a limit of two: %v", err)
	}
	if _, err := s.Save(ctx, v, ids[0], strings.Repeat("备", MaxNoteRune), anyStock, at, nil, "", 0); err != nil {
		t.Fatal(err)
	}
	for _, id := range ids[1:3] {
		if _, err := s.Save(ctx, v, id, "", anyStock, at, nil, "", 0); err != nil {
			t.Fatal(err)
		}
	}
	var limit *LimitError
	if _, err := s.Save(ctx, v, ids[3], "", anyStock, at, nil, "", 0); !errors.As(err, &limit) || limit.Limit != 3 {
		t.Fatalf("fourth product: %v (limit 3)", err)
	}
	// Changing an existing tracker is not a new one, and keeps its store.
	item, err := s.Save(ctx, v, ids[0], "upgrade", []alerts.Rule{{Type: alerts.RuleDrop, Percent: 10}}, nil, nil, "", 0)
	if err != nil || item.Note != "upgrade" || item.Rules[0].Percent != 10 || len(item.Stores) != 1 || item.Stores[0] != "kakaku" {
		t.Fatalf("update: %+v, %v", item, err)
	}
	if err := s.Delete(ctx, v, ids[0]); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, v, ids[0]); !errors.Is(err, ErrNotTracked) {
		t.Fatalf("second delete: %v", err)
	}
	if _, err := s.Save(ctx, v, ids[3], "", anyStock, at, nil, "", 0); err != nil {
		t.Fatalf("after stopping the first: %v", err)
	}
}

func TestSettingsCheckTheWebhookHost(t *testing.T) {
	ctx, pool := setup(t)
	s := &Service{DB: pool}
	id := fmt.Sprintf("settings-%d", time.Now().UnixNano())
	v := guard.Viewer{UserID: id, Email: id + "@example.test"}
	t.Cleanup(func() { _ = store.New(pool).DeleteUser(context.Background(), id) })

	if _, err := s.SaveSettings(ctx, v, "https://evil.example/open-apis/bot/v2/hook/x", "", true); !errors.Is(err, notify.ErrWebhookHost) {
		t.Fatalf("other host: %v (T6)", err)
	}
	if _, err := s.SaveSettings(ctx, v, "", "https://bark.evil.example/examplexxkey0000/", true); !errors.Is(err, notify.ErrBarkKey) {
		t.Fatalf("other Bark server: %v", err)
	}
	if err := s.TestChannels(ctx, v); !errors.Is(err, ErrNoWebhook) {
		t.Fatalf("test without a channel: %v", err)
	}
	set, err := s.SaveSettings(ctx, v, "https://open.feishu.cn/open-apis/bot/v2/hook/abc", "https://api.day.app/examplexxkey0000/", false)
	if err != nil || set.FeishuWebhook == "" || set.BarkKey != "examplexxkey0000" || set.EmailAlerts {
		t.Fatalf("saved: %+v, %v", set, err)
	}
}

func TestPinningAListing(t *testing.T) {
	ctx, pool := setup(t)
	s := &Service{DB: pool}
	id := fmt.Sprintf("pin-%d", time.Now().UnixNano())
	v := guard.Viewer{UserID: id, Email: id + "@example.test", Admin: true}
	t.Cleanup(func() { _ = store.New(pool).DeleteUser(context.Background(), id) })
	q := store.New(pool)
	ids := products(t, ctx, q, 2)
	offer := func(product int64, ext string, price int64) int64 {
		oid, err := q.UpsertOffer(ctx, store.UpsertOfferParams{
			ProductID: product, SourceID: "smzdm", ExternalID: ext, Url: "https://example.test/" + ext, TitleOriginal: ext,
			PriceMinor: price, Currency: "CNY", Condition: "new", Availability: "in_stock", SellerType: "unknown",
		})
		if err != nil {
			t.Fatal(err)
		}
		return oid
	}
	suffix := fmt.Sprint(time.Now().UnixNano())
	cheap := offer(ids[0], "pin-cheap-"+suffix, 1_200_000)
	founders := offer(ids[0], "pin-fe-"+suffix, 1_499_900)
	other := offer(ids[1], "pin-other-"+suffix, 100)

	if _, err := s.Save(ctx, v, ids[0], "", anyStock, nil, &other, "", 0); !errors.Is(err, ErrListing) {
		t.Fatalf("another product's listing: %v", err)
	}
	// Pinning needs no store choice: the listing's store is the tracker's store,
	// and the baseline is the listing's price, not the product's cheapest.
	item, err := s.Save(ctx, v, ids[0], "", anyStock, nil, &founders, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if item.Listing == nil || item.Listing.OfferID != founders || item.Listing.Gone ||
		len(item.Stores) != 1 || item.Stores[0] != "smzdm" || item.Baseline == nil || item.Baseline.Minor != 1_499_900 {
		t.Fatalf("pinned: %+v listing %+v", item, item.Listing)
	}
	// The history starts on the day tracking started, at the listing's price.
	today := time.Now().UTC().Format(time.DateOnly)
	if len(item.History) != 1 || item.History[0].Day != today || item.History[0].Price.Minor != 1_499_900 {
		t.Fatalf("history: %+v", item.History)
	}
	var every *CheckEveryError
	if _, err := s.Save(ctx, v, ids[0], "", anyStock, nil, &founders, "", 200); !errors.As(err, &every) {
		t.Fatalf("200 hours: %v", err)
	}
	if item, err := s.Save(ctx, v, ids[0], "", anyStock, nil, &founders, "", 6); err != nil || item.CheckEveryHours != 6 {
		t.Fatalf("every 6 hours: %+v, %v", item, err)
	}
	// Unpinning goes back to the cheapest offer at the same store.
	item, err = s.Save(ctx, v, ids[0], "", anyStock, nil, nil, "", 0)
	if err != nil || item.Listing != nil || item.Baseline == nil || item.Baseline.Minor != 1_200_000 {
		t.Fatalf("unpinned: %+v, %v", item, err)
	}
	_ = cheap
}

// A tracker's line is the lowest price in effect each day: a listing whose
// price last changed before tracking started still counts, and a listing the
// store no longer returns stops counting after the day it was last seen.
func TestHistoryCarriesUnchangedListings(t *testing.T) {
	ctx, pool := setup(t)
	s := &Service{DB: pool}
	id := fmt.Sprintf("hist-%d", time.Now().UnixNano())
	v := guard.Viewer{UserID: id, Email: id + "@example.test", Admin: true}
	t.Cleanup(func() { _ = store.New(pool).DeleteUser(context.Background(), id) })
	q := store.New(pool)
	product := products(t, ctx, q, 1)[0]
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	// History is drawn in CNY from stored rates; a fresh database has none.
	exec(`INSERT INTO app.fx_rates (date, base, rates) SELECT current_date, 'CNY', '{"USD": 0.14}'
	      WHERE NOT EXISTS (SELECT 1 FROM app.fx_rates WHERE base = 'CNY')`)
	today := time.Now().UTC().Truncate(24 * time.Hour)
	offer := func(ext string, price int64) int64 {
		oid, err := q.UpsertOffer(ctx, store.UpsertOfferParams{
			ProductID: product, SourceID: "smzdm", ExternalID: ext + id, Url: "https://example.test/" + ext, TitleOriginal: ext,
			PriceMinor: price, Currency: "CNY", Condition: "new", Availability: "in_stock", SellerType: "unknown",
		})
		if err != nil {
			t.Fatal(err)
		}
		return oid
	}
	cheap := offer("cheap", 1_000_000)
	pricey := offer("pricey", 1_900_000)
	gone := offer("gone", 500_000)
	// The latest refresh saw cheap and pricey; gone was last seen two days ago.
	exec(`UPDATE app.offers SET last_seen_at = $2 WHERE id = ANY($1)`, []int64{cheap, pricey}, today.Add(time.Second))
	exec(`UPDATE app.offers SET last_seen_at = $2 WHERE id = $1`, gone, today.AddDate(0, 0, -2).Add(2*time.Hour))
	point := func(offer, price int64, at time.Time) {
		exec(`INSERT INTO app.price_points (offer_id, observed_at, price_minor, currency) VALUES ($1, $2, $3, 'CNY')`, offer, at, price)
	}
	point(cheap, 1_000_000, today.AddDate(0, 0, -10)) // unchanged since before tracking started
	point(pricey, 2_000_000, today.AddDate(0, 0, -10))
	point(gone, 500_000, today.AddDate(0, 0, -2).Add(time.Hour))
	point(pricey, 1_900_000, today.Add(time.Second)) // changed today

	if _, err := s.Save(ctx, v, product, "", anyStock, []string{"smzdm"}, nil, "", 0); err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE app.watch_items SET created_at = $2 WHERE user_id = $1`, id, today.AddDate(0, 0, -3).Add(time.Hour))

	items, err := s.List(ctx, v)
	if err != nil || len(items) != 1 {
		t.Fatalf("list: %+v, %v", items, err)
	}
	want := []int64{1_000_000, 500_000, 1_000_000, 1_000_000}
	got := items[0].History
	if len(got) != len(want) || got[0].Day != today.AddDate(0, 0, -3).Format(time.DateOnly) {
		t.Fatalf("history %+v, want %v from 3 days ago", got, want)
	}
	for i, w := range want {
		if got[i].Price.Minor != w {
			t.Fatalf("day %d (%s): %d, want %d; history %+v", i, got[i].Day, got[i].Price.Minor, w, got)
		}
	}
}
