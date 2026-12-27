package trading212

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const defaultBaseURL = "https://live.trading212.com/api/v0"

// historyPath is the cash/transaction history endpoint. Verified 2026-07-03
// against the published Trading 212 OpenAPI spec (docs.trading212.com) — the
// original Slice 2 path (`/history/transactions`, missing the `/equity`
// segment) was an unverified guess that 404s against the real API. Isolated
// here so a path or field rename is a one-line fix.
const historyPath = "/equity/history/transactions"

// accountSummaryPath is a lightweight authenticated endpoint used only to
// validate an API key (Probe). Deliberately not historyPath: probing
// shouldn't require the `history:transactions` scope just to confirm the key
// works.
const accountSummaryPath = "/equity/account/summary"

// ordersPath and dividendsPath (B-T212-INVST/Slice 4b) were verified
// 2026-07-03 against the published Trading 212 OpenAPI spec, the same pass
// that caught historyPath's missing /equity segment — these were never
// guessed against an unverified assumption the way the original Slice 2
// cash-history path was.
const ordersPath = "/equity/history/orders"
const dividendsPath = "/equity/history/dividends"

// firstPageQuery asks for the most rows the history endpoints give in one page;
// the default is 20 (published OpenAPI spec, read 2026-12-25). Requests are what
// the provider limits, so larger pages make a long history faster
// (https://github.com/Rekenraam/rekenraam/issues/335). Later pages use the
// provider's nextPagePath, which repeats the limit.
const firstPageQuery = "?limit=50"

// maxPages bounds a single Fetch call so a misbehaving cursor (or an
// adversarial nextPagePath) can't loop forever; the durable queue's
// continuation payload (Slice 3) is the mechanism for fetching more than
// this many pages in one logical refresh (FetchResult.HasMore signals it).
// A var, not a const, so fetcher_test.go can exercise the >maxPages path
// without an actual 50-page fake server.
var maxPages = 50

// The history endpoints allow 20 requests a minute (published OpenAPI spec,
// read 2026-12-25), so a long history meets a 429 in the middle of a call.
// defaultRetryAfter is used when a 429 does not say when to ask again;
// maxRetryAfter bounds what the provider may ask for.
const (
	defaultRetryAfter = time.Minute
	maxRetryAfter     = 15 * time.Minute
)

// Fetcher talks HTTP to the Trading 212 public API. It holds no secret and
// no DB handle: the caller supplies the API key per call and persists
// nothing here.
type Fetcher struct {
	client  *http.Client
	baseURL string
	// readPage is a page an earlier call of the same download already read.
	readPage string
}

// AfterPage tells the fetcher about one page an earlier call of the same
// download already read. A provider that offers it again is repeating itself,
// and the fetch ends with ErrPageLoop. Empty means there is none.
func (f *Fetcher) AfterPage(path string) *Fetcher {
	next := *f
	next.readPage = path
	return &next
}

// SetMaxPagesForTest overrides maxPages for the duration of a test and
// returns a restore function. Lets callers outside this package (the
// app-level fetch worker tests) exercise the pagination-continuation path
// without standing up a real 50+ page fake server.
func SetMaxPagesForTest(n int) (restore func()) {
	old := maxPages
	maxPages = n
	return func() { maxPages = old }
}

func NewFetcher(client *http.Client, baseURL string) *Fetcher {
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	baseURL = strings.TrimSpace(baseURL)
	if baseURL == "" {
		baseURL = defaultBaseURL
	}
	baseURL = strings.TrimRight(baseURL, "/")
	return &Fetcher{client: client, baseURL: baseURL}
}

// Probe makes one lightweight authenticated call to confirm the API key is
// valid, without paging through history. Used by ImportConnectionService at
// connection create/rotate time.
func (f *Fetcher) Probe(ctx context.Context, apiKey string) error {
	// The response shape doesn't matter — Probe only cares whether the
	// request succeeds or the provider rejects the key — so any item type
	// works here; json.RawMessage avoids committing to a schema for a
	// response this code never actually reads.
	// A throttled answer says nothing about the key, so it is an error too.
	_, _, err := fetchRawPage[json.RawMessage](ctx, f, apiKey, accountSummaryPath, accountSummaryPath)
	return err
}

// Fetch pages through transaction history and returns all movements seen
// plus the new incremental cursor.
//
// cursor is the incremental boundary: pagination stops once a movement
// strictly older than cursor is reached (empty = full history, never stops
// early). It is fixed for a whole logical fetch — pass the same value again
// on every continuation call (see HasMore/NextPageToken below); it is not
// something to advance chunk-to-chunk.
//
// resumeFrom is which page to start turning from: empty starts at page 1
// (the provider's newest data). Pass FetchResult.NextPageToken here on a
// follow-up call to continue exactly where the previous call's page budget
// (maxPages) cut it off, without re-scanning everything already seen.
func (f *Fetcher) Fetch(ctx context.Context, apiKey string, cursor string, resumeFrom string) (FetchResult, error) {
	items, maxSeen, hasMore, nextToken, retryAfter, err := fetchPaginated(
		ctx, apiKey, historyPath, resumeFrom, f.readPage, cursor,
		func(m Movement) string { return m.Timestamp },
		f.fetchTransactionsPage,
	)
	if err != nil {
		return FetchResult{}, err
	}
	return FetchResult{Movements: items, Cursor: maxSeen, HasMore: hasMore, NextPageToken: nextToken, RetryAfter: retryAfter}, nil
}

// FetchOrders pages through order-fill history exactly like Fetch, but
// against /equity/history/orders and returning []OrderFill. See Fetch's doc
// comment for what cursor/resumeFrom mean — identical contract, reusing the
// same maxPages/continuation machinery (T-14) rather than duplicating it.
func (f *Fetcher) FetchOrders(ctx context.Context, apiKey string, cursor string, resumeFrom string) (OrdersFetchResult, error) {
	items, maxSeen, hasMore, nextToken, retryAfter, err := fetchPaginated(
		ctx, apiKey, ordersPath, resumeFrom, f.readPage, cursor,
		func(o OrderFill) string { return o.FilledAt },
		f.fetchOrdersPage,
	)
	if err != nil {
		return OrdersFetchResult{}, err
	}
	return OrdersFetchResult{Fills: items, Cursor: maxSeen, HasMore: hasMore, NextPageToken: nextToken, RetryAfter: retryAfter}, nil
}

// FetchDividends pages through dividend history exactly like Fetch, but
// against /equity/history/dividends and returning []Dividend.
func (f *Fetcher) FetchDividends(ctx context.Context, apiKey string, cursor string, resumeFrom string) (DividendsFetchResult, error) {
	items, maxSeen, hasMore, nextToken, retryAfter, err := fetchPaginated(
		ctx, apiKey, dividendsPath, resumeFrom, f.readPage, cursor,
		func(d Dividend) string { return d.PaidOn },
		f.fetchDividendsPage,
	)
	if err != nil {
		return DividendsFetchResult{}, err
	}
	return DividendsFetchResult{Dividends: items, Cursor: maxSeen, HasMore: hasMore, NextPageToken: nextToken, RetryAfter: retryAfter}, nil
}

// fetchOnePage is the shape every endpoint-specific page fetcher
// (fetchTransactionsPage/fetchOrdersPage/fetchDividendsPage) implements:
// one HTTP GET decoded into that endpoint's item type and the next page path
// (empty if exhausted). A 429 is a RateLimitError.
type fetchOnePage[T any] func(ctx context.Context, apiKey string, path string) (items []T, nextPagePath string, err error)

// fetchPaginated is the shared pagination/incremental-cursor/continuation
// engine behind Fetch, FetchOrders, and FetchDividends. It is generic over
// the item type so the three endpoints (which only differ in JSON shape and
// which field carries the item's timestamp) share one page-budget,
// same-timestamp-rescan, and continuation-token implementation rather than
// tripling it — see docs/plans/trading212-import-plan.md Slice 4b, which calls
// this machinery out by name as something to reuse, not duplicate.
//
// It never waits for a rate limit: the durable worker runs one item at a time,
// so a wait here holds up every other import
// (https://github.com/Rekenraam/rekenraam/issues/333). Pages already read are
// returned with the page to continue from and the time to wait first. A 429 on
// the first page is a failed attempt, not a chunk to continue from.
func fetchPaginated[T any](
	ctx context.Context,
	apiKey string,
	startPath string,
	resumeFrom string,
	readPage string,
	cursor string,
	timestampOf func(T) string,
	fetchPage fetchOnePage[T],
) (items []T, maxSeen string, hasMore bool, nextPageToken string, retryAfter time.Duration, err error) {
	nextPath := startPath + firstPageQuery
	if resumeFrom != "" {
		nextPath = resumeFrom
	}
	maxSeen = cursor
	read := map[string]bool{readPage: readPage != ""}

	for page := 0; page < maxPages; page++ {
		if nextPath == "" {
			break
		}
		pageItems, next, pageErr := fetchPage(ctx, apiKey, nextPath)
		var limited RateLimitError
		if page > 0 && errors.As(pageErr, &limited) {
			return items, maxSeen, true, nextPath, limited.RetryAfter, nil
		}
		if pageErr != nil {
			return nil, "", false, "", 0, pageErr
		}

		stop := false
		for _, item := range pageItems {
			ts := timestampOf(item)
			// Strictly less-than: an item whose timestamp equals the cursor
			// is re-scanned rather than dropped — see Fetch's doc comment
			// for why (two items can legitimately share a cursor value;
			// dedupe keys on provider ID, not timestamp, so re-scanning is
			// idempotent and safe).
			if cursor != "" && ts < cursor {
				stop = true
				continue
			}
			items = append(items, item)
			maxSeen = max(maxSeen, ts)
		}
		if stop {
			nextPath = ""
			break
		}
		read[nextPath] = true
		if read[next] {
			return nil, "", false, "", 0, ErrPageLoop
		}
		nextPath = next
	}

	// nextPath is non-empty here only if the loop ran out of page budget
	// while the provider still had a next page to offer — both "natural"
	// exit paths (exhaustion, incremental stop) explicitly clear it above.
	return items, maxSeen, nextPath != "", nextPath, 0, nil
}

// paginatedResponse is the common wire shape for every Trading 212 history
// endpoint used here: {"items": [...], "nextPagePath": "..."}. Verified
// 2026-07-03 against the published OpenAPI spec.
type paginatedResponse[T any] struct {
	Items        []T    `json:"items"`
	NextPagePath string `json:"nextPagePath"`
}

// rawTransactionItem mirrors one /equity/history/transactions item.
type rawTransactionItem struct {
	ID        json.Number `json:"id"`
	Type      string      `json:"type"`
	DateTime  string      `json:"dateTime"`
	Amount    json.Number `json:"amount"`
	Currency  string      `json:"currency"`
	Reference string      `json:"reference"`
	Notes     string      `json:"notes"`
}

// rawInstrument mirrors the shared "Instrument" schema (ticker/isin/name/currency).
type rawInstrument struct {
	Ticker   string `json:"ticker"`
	ISIN     string `json:"isin"`
	Name     string `json:"name"`
	Currency string `json:"currency"`
}

// rawFillWalletImpact mirrors Fill.walletImpact — netValue is the fill's
// actual net cash effect. FXRate and Taxes are evidence only and stay
// undecoded: unknown names, extra fields and exact number text survive, and an
// unexpected shape cannot stop the page's trades from importing.
type rawFillWalletImpact struct {
	Currency string          `json:"currency"`
	NetValue json.Number     `json:"netValue"`
	FXRate   json.RawMessage `json:"fxRate"`
	Taxes    json.RawMessage `json:"taxes"`
}

// sentJSONText returns the compact text of a JSON value, or "" when the field
// was absent or null.
func sentJSONText(value json.RawMessage) (string, error) {
	var compact bytes.Buffer
	if len(value) == 0 {
		return "", nil
	}
	if err := json.Compact(&compact, value); err != nil {
		return "", err
	}
	if compact.String() == "null" {
		return "", nil
	}
	return compact.String(), nil
}

// rawFill mirrors one order's "fill" object (/equity/history/orders).
type rawFill struct {
	Type         string              `json:"type"`
	ID           json.Number         `json:"id"`
	FilledAt     string              `json:"filledAt"`
	Price        json.Number         `json:"price"`
	Quantity     json.Number         `json:"quantity"`
	WalletImpact rawFillWalletImpact `json:"walletImpact"`
}

// rawOrder mirrors one order's "order" object (/equity/history/orders).
type rawOrder struct {
	Status     string        `json:"status"`
	ID         json.Number   `json:"id"`
	Ticker     string        `json:"ticker"`
	Instrument rawInstrument `json:"instrument"`
	Side       string        `json:"side"`
	Currency   string        `json:"currency"`
}

// rawHistoricalOrder mirrors one /equity/history/orders item: {order, fill}.
type rawHistoricalOrder struct {
	Order rawOrder `json:"order"`
	Fill  rawFill  `json:"fill"`
}

// rawDividendItem mirrors one /equity/history/dividends item.
type rawDividendItem struct {
	Ticker     string        `json:"ticker"`
	Instrument rawInstrument `json:"instrument"`
	Quantity   json.Number   `json:"quantity"`
	Amount     json.Number   `json:"amount"`
	Currency   string        `json:"currency"`
	PaidOn     string        `json:"paidOn"`
	Reference  string        `json:"reference"`
	Type       string        `json:"type"`
}

func (f *Fetcher) fetchTransactionsPage(ctx context.Context, apiKey string, path string) ([]Movement, string, error) {
	raw, next, err := fetchRawPage[rawTransactionItem](ctx, f, apiKey, path, historyPath)
	if err != nil {
		return nil, "", err
	}
	out := make([]Movement, 0, len(raw))
	for _, item := range raw {
		id := item.Reference
		if id == "" {
			id = item.ID.String()
		}
		out = append(out, Movement{
			ID:        id,
			Type:      item.Type,
			Timestamp: item.DateTime,
			Amount:    item.Amount.String(),
			Currency:  item.Currency,
			Notes:     item.Notes,
		})
	}
	return out, next, nil
}

func (f *Fetcher) fetchOrdersPage(ctx context.Context, apiKey string, path string) ([]OrderFill, string, error) {
	raw, next, err := fetchRawPage[rawHistoricalOrder](ctx, f, apiKey, path, ordersPath)
	if err != nil {
		return nil, "", err
	}
	out := make([]OrderFill, 0, len(raw))
	for _, item := range raw {
		ticker := item.Order.Ticker
		if ticker == "" {
			ticker = item.Order.Instrument.Ticker
		}
		fxRate, err := sentJSONText(item.Fill.WalletImpact.FXRate)
		if err != nil {
			return nil, "", fmt.Errorf("trading212: read fill exchange rate: %w", err)
		}
		taxes, err := sentJSONText(item.Fill.WalletImpact.Taxes)
		if err != nil {
			return nil, "", fmt.Errorf("trading212: read fill taxes: %w", err)
		}
		out = append(out, OrderFill{
			FillID:           item.Fill.ID.String(),
			FillType:         item.Fill.Type,
			OrderStatus:      item.Order.Status,
			OrderID:          item.Order.ID.String(),
			Ticker:           ticker,
			ISIN:             item.Order.Instrument.ISIN,
			Side:             item.Order.Side,
			Quantity:         item.Fill.Quantity.String(),
			Price:            item.Fill.Price.String(),
			Currency:         item.Order.Currency,
			FilledAt:         item.Fill.FilledAt,
			NetValue:         item.Fill.WalletImpact.NetValue.String(),
			NetValueCurrency: item.Fill.WalletImpact.Currency,
			FXRate:           fxRate,
			Taxes:            taxes,
		})
	}
	return out, next, nil
}

func (f *Fetcher) fetchDividendsPage(ctx context.Context, apiKey string, path string) ([]Dividend, string, error) {
	raw, next, err := fetchRawPage[rawDividendItem](ctx, f, apiKey, path, dividendsPath)
	if err != nil {
		return nil, "", err
	}
	out := make([]Dividend, 0, len(raw))
	for _, item := range raw {
		ticker := item.Ticker
		if ticker == "" {
			ticker = item.Instrument.Ticker
		}
		out = append(out, Dividend{
			Reference: item.Reference,
			Ticker:    ticker,
			ISIN:      item.Instrument.ISIN,
			Quantity:  item.Quantity.String(),
			Amount:    item.Amount.String(),
			Currency:  item.Currency,
			PaidOn:    item.PaidOn,
			Type:      item.Type,
		})
	}
	return out, next, nil
}

// pageURL is the address of one page. After the first page, path is the
// provider's own nextPagePath, documented as a path from the host that repeats
// the base URL's: "/api/v0/equity/history/orders?limit=2&cursor=1"
// (docs.trading212.com, read 2026-12-27). Our own paths leave the base out.
//
// The request carries the owner's real API key, so a hostile or broken
// response must not choose the host. Everything that does not start with "/" is
// refused: an absolute URL, and "@host/" or ".host/", which would change the
// host of a base URL without a path.
func (f *Fetcher) pageURL(path string) (string, error) {
	if !strings.HasPrefix(path, "/") {
		return "", fmt.Errorf("trading212: refusing to follow nextPagePath %q; only paths on the configured host are trusted with the API key", path)
	}
	base, err := url.Parse(f.baseURL)
	if err != nil {
		return "", fmt.Errorf("trading212: read base URL: %w", err)
	}
	if strings.HasPrefix(path, base.Path+"/") {
		path = strings.TrimPrefix(path, base.Path)
	}
	return f.baseURL + path, nil
}

// fetchRawPage performs one HTTP GET against path (defaulting to
// defaultPath when empty) and decodes the response as
// paginatedResponse[T] — the HTTP/auth/status/size-limit mechanics shared by
// every history endpoint. A 429 is a RateLimitError.
func fetchRawPage[T any](ctx context.Context, f *Fetcher, apiKey string, path string, defaultPath string) (items []T, nextPagePath string, err error) {
	if path == "" {
		path = defaultPath
	}
	pageURL, err := f.pageURL(path)
	if err != nil {
		return nil, "", err
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, pageURL, nil)
	if err != nil {
		return nil, "", fmt.Errorf("trading212: build request: %w", err)
	}
	request.Header.Set("Authorization", apiKey)
	request.Header.Set("Accept", "application/json")

	response, err := f.client.Do(request)
	if err != nil {
		return nil, "", fmt.Errorf("trading212: request failed: %w", err)
	}
	defer response.Body.Close()

	if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
		return nil, "", ErrUnauthorized
	}
	if response.StatusCode == http.StatusTooManyRequests {
		return nil, "", RateLimitError{RetryAfter: retryDelay(response.Header, time.Now())}
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, "", fmt.Errorf("trading212: unexpected status %s", response.Status)
	}

	body, err := io.ReadAll(io.LimitReader(response.Body, 10<<20))
	if err != nil {
		return nil, "", fmt.Errorf("trading212: read response: %w", err)
	}

	var parsed paginatedResponse[T]
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, "", fmt.Errorf("trading212: parse response: %w", err)
	}

	return parsed.Items, parsed.NextPagePath, nil
}

// retryDelay reads from a 429 how long to wait, between zero and
// maxRetryAfter. Trading 212 documents only x-ratelimit-reset, a Unix time; the
// standard Retry-After, in seconds, is read first in case it is sent. The reset
// is compared with the provider's own Date, so a wrong clock on this machine
// does not change the wait; now is used only when there is no Date.
func retryDelay(header http.Header, now time.Time) time.Duration {
	delay := defaultRetryAfter
	if seconds, ok := parseSeconds(header.Get("Retry-After")); ok {
		delay = time.Duration(min(seconds, int64(maxRetryAfter/time.Second))) * time.Second
	} else if reset, ok := parseSeconds(header.Get("x-ratelimit-reset")); ok {
		if date, err := http.ParseTime(header.Get("Date")); err == nil {
			now = date
		}
		delay = time.Unix(reset, 0).Sub(now)
	}
	return min(max(delay, 0), maxRetryAfter)
}

func parseSeconds(value string) (seconds int64, ok bool) {
	seconds, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	return seconds, err == nil && seconds >= 0
}
