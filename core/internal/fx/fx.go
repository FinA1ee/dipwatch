// Package fx converts prices to CNY with daily reference rates (spec R3, R4).
// Rates come from the Frankfurter API (European Central Bank data), are stored
// once a day, and the latest stored rates are used when the API is unreachable.
package fx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/FinA1ee/dipwatch/core/internal/money"
	"github.com/FinA1ee/dipwatch/core/internal/store"
)

// Base is the currency every price is ranked in.
const Base = "CNY"

// DefaultURL serves rates against CNY. The older api.frankfurter.app host
// redirects here.
const DefaultURL = "https://api.frankfurter.dev/v1/latest?base=" + Base

// Rates holds how much of each currency one CNY buys, e.g. USD: 0.138.
type Rates struct {
	Date  time.Time
	Rates map[string]float64
}

// ErrUnknownCurrency means no rate is stored for a currency.
var ErrUnknownCurrency = errors.New("fx: no rate for currency")

// ToCNYMinor converts an amount in minor units of currency to CNY fen.
func (r Rates) ToCNYMinor(amountMinor int64, currency string) (int64, error) {
	currency = strings.ToUpper(currency)
	if currency == Base {
		return amountMinor, nil
	}
	rate, ok := r.Rates[currency]
	if !ok || rate <= 0 {
		return 0, fmt.Errorf("%w %s", ErrUnknownCurrency, currency)
	}
	major := float64(amountMinor) / math.Pow10(money.Exponent(currency))
	return int64(math.Round(major / rate * 100)), nil
}

// FromCNYMinor converts CNY fen to minor units of currency, for display.
func (r Rates) FromCNYMinor(fen int64, currency string) (int64, error) {
	currency = strings.ToUpper(currency)
	if currency == Base {
		return fen, nil
	}
	rate, ok := r.Rates[currency]
	if !ok || rate <= 0 {
		return 0, fmt.Errorf("%w %s", ErrUnknownCurrency, currency)
	}
	major := float64(fen) / 100 * rate
	return int64(math.Round(major * math.Pow10(money.Exponent(currency)))), nil
}

// Fetch downloads today's rates.
func Fetch(ctx context.Context, client *http.Client, url string) (Rates, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return Rates{}, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return Rates{}, fmt.Errorf("fx: fetch: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return Rates{}, fmt.Errorf("fx: fetch: HTTP %d", resp.StatusCode)
	}
	var body struct {
		Base  string             `json:"base"`
		Date  string             `json:"date"`
		Rates map[string]float64 `json:"rates"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return Rates{}, fmt.Errorf("fx: decode: %w", err)
	}
	if body.Base != Base || len(body.Rates) == 0 {
		return Rates{}, fmt.Errorf("fx: unexpected response (base %q, %d rates)", body.Base, len(body.Rates))
	}
	date, err := time.Parse(time.DateOnly, body.Date)
	if err != nil {
		return Rates{}, fmt.Errorf("fx: date %q: %w", body.Date, err)
	}
	return Rates{Date: date, Rates: body.Rates}, nil
}

// Save stores rates for their date.
func Save(ctx context.Context, q *store.Queries, r Rates) error {
	raw, err := json.Marshal(r.Rates)
	if err != nil {
		return err
	}
	return q.UpsertFXRates(ctx, store.UpsertFXRatesParams{
		Date:  pgtype.Date{Time: r.Date, Valid: true},
		Base:  Base,
		Rates: raw,
	})
}

// Latest loads the most recent stored rates.
func Latest(ctx context.Context, q *store.Queries) (Rates, error) {
	row, err := q.LatestFXRates(ctx, Base)
	if err != nil {
		return Rates{}, fmt.Errorf("fx: no stored rates: %w", err)
	}
	r := Rates{Date: row.Date.Time}
	if err := json.Unmarshal(row.Rates, &r.Rates); err != nil {
		return Rates{}, err
	}
	return r, nil
}

// Refresh fetches today's rates and stores them. If the fetch fails, it returns
// the latest stored rates with the fetch error, so callers can log and continue.
func Refresh(ctx context.Context, q *store.Queries, client *http.Client, url string) (Rates, error) {
	r, fetchErr := Fetch(ctx, client, url)
	if fetchErr == nil {
		if err := Save(ctx, q, r); err != nil {
			return r, err
		}
		return r, nil
	}
	stored, err := Latest(ctx, q)
	if err != nil {
		return Rates{}, errors.Join(fetchErr, err)
	}
	return stored, fetchErr
}

// Point is one observed price.
type Point struct {
	At       time.Time
	Minor    int64
	Currency string
	Offer    int64     // the listing the price is for; points of one listing share it
	GoneAt   time.Time // when the listing was last seen, if it is no longer listed; zero: still listed
}

// DayLow is the lowest price of one UTC day, in CNY minor units.
type DayLow struct {
	Day string // YYYY-MM-DD
	CNY int64
}

// DailyLows is the lowest CNY price on each UTC day, from the first point's
// day through until. Points are oldest first. A price is recorded only when it
// changes, so a listing keeps its last price on later days, through the day it
// was last seen: the low of a day is over every listing's price in effect then,
// not only the points recorded that day. A day when no listing is known keeps
// the day before's low. Today's rates are used for every day, so a line drawn
// from them shows price moves rather than exchange-rate moves. Points without
// a rate are left out.
func (r Rates) DailyLows(points []Point, until time.Time) []DayLow {
	type price struct {
		day, goneDay string // goneDay "": still listed
		offer, cny   int64
	}
	prices := make([]price, 0, len(points))
	for _, p := range points {
		cny, err := r.ToCNYMinor(p.Minor, p.Currency)
		if err != nil {
			continue
		}
		pr := price{day: p.At.UTC().Format(time.DateOnly), offer: p.Offer, cny: cny}
		if !p.GoneAt.IsZero() {
			pr.goneDay = p.GoneAt.UTC().Format(time.DateOnly)
		}
		prices = append(prices, pr)
	}
	if len(prices) == 0 {
		return nil
	}
	first, err := time.Parse(time.DateOnly, prices[0].day)
	if err != nil {
		return nil
	}
	last := until.UTC().Truncate(24 * time.Hour)
	current := map[int64]price{} // each listing's price in effect
	var out []DayLow
	next := 0
	for d := first; !d.After(last); d = d.AddDate(0, 0, 1) {
		day := d.Format(time.DateOnly)
		low, have := int64(0), false
		take := func(cny int64) {
			if !have || cny < low {
				low, have = cny, true
			}
		}
		// Prices carried from earlier days count on this one too, up to the
		// listing's change today: it had the old price until then.
		for _, c := range current {
			if c.goneDay == "" || day <= c.goneDay {
				take(c.cny)
			}
		}
		for ; next < len(prices) && prices[next].day <= day; next++ {
			take(prices[next].cny)
			current[prices[next].offer] = prices[next]
		}
		switch {
		case have:
			out = append(out, DayLow{Day: day, CNY: low})
		case len(out) > 0:
			out = append(out, DayLow{Day: day, CNY: out[len(out)-1].CNY})
		}
	}
	return out
}

// FillDays carries each day's price forward to the next one that has its own,
// through until: prices are recorded only when they change, so a day without
// a point kept the last price. Days are YYYY-MM-DD in UTC, oldest first.
func FillDays(lows []DayLow, until time.Time) []DayLow {
	if len(lows) == 0 {
		return lows
	}
	first, err := time.Parse(time.DateOnly, lows[0].Day)
	if err != nil {
		return lows
	}
	last := until.UTC().Truncate(24 * time.Hour)
	out := make([]DayLow, 0, len(lows))
	next, price := 0, lows[0].CNY
	for d := first; !d.After(last); d = d.AddDate(0, 0, 1) {
		day := d.Format(time.DateOnly)
		if next < len(lows) && lows[next].Day == day {
			price = lows[next].CNY
			next++
		}
		out = append(out, DayLow{Day: day, CNY: price})
	}
	return out
}
