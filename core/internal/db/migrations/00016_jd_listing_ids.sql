-- JD listings through 喵有券 were keyed on the API's itemId, which is new on
-- every call for the same listing: only the part after the last "_" stays. Each
-- refresh therefore stored every listing again. This merges the copies into the
-- oldest one (its price history starts earliest) and rekeys it as
-- "jd-<stable part>", the id the ecapi adapter now uses (listingID).
--
-- Copies move their trackers, alerts and price history onto the kept listing,
-- which takes the newest copy's price and link. Rows from the JD Union adapter
-- (numeric skuId, no "_") are left alone.

-- +goose Up
-- One DO block: sqlc reads migrations as the schema and would take the
-- working table for an app table; it does not look inside DO blocks.
-- +goose StatementBegin
DO $$
BEGIN
    CREATE TEMP TABLE jd_rekey ON COMMIT DROP AS
    SELECT id,
           'jd-' || substring(external_id FROM '_([^_]+)$') AS new_id,
           min(id) OVER listing AS keeper,
           first_value(id) OVER (listing ORDER BY last_seen_at DESC, id DESC) AS newest
    FROM app.offers
    WHERE source_id = 'jd' AND external_id ~ '_[^_]+$'
    WINDOW listing AS (PARTITION BY substring(external_id FROM '_([^_]+)$'));

    UPDATE app.watch_items w SET offer_id = r.keeper
    FROM jd_rekey r
    WHERE w.offer_id = r.id AND r.id <> r.keeper;

    -- At most one alert per tracker, listing, rule, channel and day: of alerts
    -- that would collide on the kept listing, keep the kept listing's own, else
    -- the first.
    DELETE FROM app.alerts a
    USING jd_rekey r
    WHERE a.offer_id = r.id AND r.id <> r.keeper
      AND EXISTS (
          SELECT 1 FROM app.alerts b
          JOIN jd_rekey rb ON rb.id = b.offer_id
          WHERE rb.keeper = r.keeper
            AND b.watch_item_id = a.watch_item_id AND b.rule = a.rule
            AND b.channel = a.channel AND b.alert_date = a.alert_date
            AND (rb.id = rb.keeper OR b.id < a.id));
    UPDATE app.alerts a SET offer_id = r.keeper
    FROM jd_rekey r
    WHERE a.offer_id = r.id AND r.id <> r.keeper;

    UPDATE app.price_points p SET offer_id = r.keeper
    FROM jd_rekey r
    WHERE p.offer_id = r.id AND r.id <> r.keeper;
    -- The copies recorded the same prices at interleaved times; keep only the
    -- points where something changed, as InsertPricePointIfChanged would have.
    DELETE FROM app.price_points p
    USING (
        SELECT id,
               price_minor = lag(price_minor) OVER w
                   AND currency = lag(currency) OVER w
                   AND in_stock IS NOT DISTINCT FROM lag(in_stock) OVER w AS unchanged
        FROM app.price_points
        WHERE offer_id IN (SELECT keeper FROM jd_rekey)
        WINDOW w AS (PARTITION BY offer_id ORDER BY observed_at, id)
    ) x
    WHERE p.id = x.id AND x.unchanged;

    UPDATE app.offers k
    SET url = n.url, title_original = n.title_original, price_minor = n.price_minor,
        currency = n.currency, shipping_minor = n.shipping_minor, availability = n.availability,
        seller_type = n.seller_type, raw = n.raw, price_unconfirmed = n.price_unconfirmed,
        last_seen_at = n.last_seen_at
    FROM jd_rekey r
    JOIN app.offers n ON n.id = r.newest
    WHERE k.id = r.id AND r.id = r.keeper AND r.newest <> r.keeper;

    DELETE FROM app.offers o
    USING jd_rekey r
    WHERE o.id = r.id AND r.id <> r.keeper;

    UPDATE app.offers o SET external_id = r.new_id
    FROM jd_rekey r
    WHERE o.id = r.id;
END
$$;
-- +goose StatementEnd

-- +goose Down
-- Merged copies cannot be split again; the rekeyed ids stay.
SELECT 1;
