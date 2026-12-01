package db

import (
	"context"
	"database/sql"
	"io/fs"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pressly/goose/v3"
)

// migrateTo applies the migrations up to and including version.
func migrateTo(t *testing.T, url string, version int64) {
	t.Helper()
	sqlDB, err := sql.Open("pgx", url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sqlDB.Close() }()
	fsys, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, fsys)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = provider.Close() }()
	if _, err := provider.UpTo(context.Background(), version); err != nil {
		t.Fatalf("migrate to %d: %v", version, err)
	}
}

// 00016 merges JD listings stored once per refresh under rotating itemIds.
func TestMigrationMergesJDListingCopies(t *testing.T) {
	url := freshDatabase(t)
	ctx := context.Background()
	migrateTo(t, url, 15)
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}

	exec(`INSERT INTO app.users (id, email) VALUES ('u', 'u@example.com')`)
	exec(`INSERT INTO app.products (canonical_name) VALUES ('RTX 5090')`)
	// a and b are one listing (same part after "_"), b seen last; c is another
	// listing; d is from the JD Union adapter and keeps its id.
	exec(`INSERT INTO app.offers (product_id, source_id, external_id, url, title_original, price_minor, currency, last_seen_at)
	      VALUES (1, 'jd', 'tokA_SUF1', 'url-a', 'RTX 5090', 10000, 'CNY', '2026-11-01'),
	             (1, 'jd', 'tokB_SUF1', 'url-b', 'RTX 5090', 9000, 'CNY', '2026-11-03'),
	             (1, 'jd', 'tokC_SUF2', 'url-c', 'RTX 5090 D', 8000, 'CNY', '2026-11-03'),
	             (1, 'jd', '12345', 'url-d', 'RTX 5090', 9500, 'CNY', '2026-11-03')`)
	exec(`INSERT INTO app.price_points (offer_id, observed_at, price_minor, currency, in_stock)
	      VALUES (1, '2026-11-01', 10000, 'CNY', true),
	             (2, '2026-11-02', 10000, 'CNY', true),
	             (2, '2026-11-03', 9000, 'CNY', true)`)
	exec(`INSERT INTO app.watch_items (user_id, product_id, offer_id) VALUES ('u', 1, 2)`)
	exec(`INSERT INTO app.alerts (watch_item_id, offer_id, rule, channel, alert_date)
	      VALUES (1, 1, 'drop', 'email', '2026-11-03'),
	             (1, 2, 'drop', 'email', '2026-11-03'),
	             (1, 2, 'change', 'email', '2026-11-03')`)

	migrateTo(t, url, 16)

	rows, err := pool.Query(ctx, `SELECT id, external_id, url, price_minor FROM app.offers ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	type offer struct {
		id         int64
		externalID string
		url        string
		price      int64
	}
	var got []offer
	for rows.Next() {
		var o offer
		if err := rows.Scan(&o.id, &o.externalID, &o.url, &o.price); err != nil {
			t.Fatal(err)
		}
		got = append(got, o)
	}
	want := []offer{
		{1, "jd-SUF1", "url-b", 9000}, // the oldest copy, with the newest price and link
		{3, "jd-SUF2", "url-c", 8000},
		{4, "12345", "url-d", 9500},
	}
	if len(got) != len(want) {
		t.Fatalf("offers %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("offer %d: %+v, want %+v", i, got[i], want[i])
		}
	}

	var pinned int64
	if err := pool.QueryRow(ctx, `SELECT offer_id FROM app.watch_items`).Scan(&pinned); err != nil || pinned != 1 {
		t.Fatalf("tracker pinned to %d, want 1 (%v)", pinned, err)
	}
	var alerts, onKept int
	if err := pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE offer_id = 1) FROM app.alerts`).Scan(&alerts, &onKept); err != nil {
		t.Fatal(err)
	}
	if alerts != 2 || onKept != 2 {
		t.Fatalf("alerts %d (%d on kept listing), want 2 and 2", alerts, onKept)
	}
	var points []int64
	prow, err := pool.Query(ctx, `SELECT price_minor FROM app.price_points WHERE offer_id = 1 ORDER BY observed_at`)
	if err != nil {
		t.Fatal(err)
	}
	for prow.Next() {
		var p int64
		if err := prow.Scan(&p); err != nil {
			t.Fatal(err)
		}
		points = append(points, p)
	}
	if len(points) != 2 || points[0] != 10000 || points[1] != 9000 {
		t.Fatalf("price history %v, want [10000 9000]", points)
	}
}
