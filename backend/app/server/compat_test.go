package server_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/labstack/echo/v5"
	logtest "github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/bze-alphateam/bze-scan/backend/app/server"
	"github.com/bze-alphateam/bze-scan/backend/internal/coingecko"
)

// geckoDoer answers CoinGecko's simple price call with body until it is
// told to fail, and counts the calls.
type geckoDoer struct {
	mu    sync.Mutex
	body  string
	fail  bool
	calls int
	urls  []string
}

func (d *geckoDoer) Do(req *http.Request) (*http.Response, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.calls++
	d.urls = append(d.urls, req.URL.String())
	if d.fail {
		return nil, errors.New("connection refused")
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(d.body))}, nil
}

type compatClock struct{ now time.Time }

func (c *compatClock) Now() time.Time { return c.now }

// recordedGecko is CoinGecko's answer for mainnet's ids, in its own order.
const recordedGecko = `{"cosmos":{"usd":1.96},"osmosis":{"usd":0.03403806},"bzedge":{"usd":0.00016806}}`

// registryIDs lists mainnet's registry ids besides BZE's.
type registryIDs []string

func (r registryIDs) CoinGeckoIDs(context.Context) ([]string, error) { return r, nil }

func compatServer(t *testing.T, doer *geckoDoer, clock *compatClock) *echo.Echo {
	t.Helper()
	lg, _ := logtest.NewNullLogger()
	feed := coingecko.NewFeed(coingecko.FeedDeps{
		Source: coingecko.New(doer, "https://gecko.test/"), Log: lg, Clock: clock,
		IDs: registryIDs{"osmosis", "cosmos"}, Spawn: func(run func()) { run() },
	})
	return server.New(server.Deps{CompatPrices: feed})
}

func TestCompatPricesAnswerTheAggregatorsShapeBZEFirst(t *testing.T) {
	doer := &geckoDoer{body: recordedGecko}
	e := compatServer(t, doer, &compatClock{now: time.Unix(1000, 0)})

	rec := serve(t, e, http.MethodGet, "/aggregator/api/prices")
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, `[{"denom":"bzedge","price":0.00016806,"price_denom":"usd"},`+
		`{"denom":"cosmos","price":1.96,"price_denom":"usd"},{"denom":"osmosis","price":0.03403806,"price_denom":"usd"}]`+"\n",
		rec.Body.String())
	assert.Equal(t, []string{"https://gecko.test/api/v3/simple/price?ids=bzedge,cosmos,osmosis&vs_currencies=usd"}, doer.urls)
	assert.Empty(t, rec.Header().Get(echo.HeaderCacheControl), "the aggregator sends none")
}

func TestCompatPricesAreCachedThenBackedUp(t *testing.T) {
	doer := &geckoDoer{body: `{"bzedge":{"usd":0.0002}}`}
	clock := &compatClock{now: time.Unix(1000, 0)}
	e := compatServer(t, doer, clock)
	const first = `[{"denom":"bzedge","price":0.0002,"price_denom":"usd"}]` + "\n"

	assert.Equal(t, first, serve(t, e, http.MethodGet, "/aggregator/api/prices").Body.String())

	// Within 180 s CoinGecko is not asked again.
	doer.body = `{"bzedge":{"usd":0.0003}}`
	clock.now = clock.now.Add(coingecko.FreshFor - time.Second)
	assert.Equal(t, first, serve(t, e, http.MethodGet, "/aggregator/api/prices").Body.String())
	assert.Equal(t, 1, doer.calls)

	// After 180 s CoinGecko fails: the last read is served, and CoinGecko
	// is asked again in the background, at most every minute.
	doer.fail = true
	clock.now = clock.now.Add(time.Second)
	assert.Equal(t, first, serve(t, e, http.MethodGet, "/aggregator/api/prices").Body.String())
	clock.now = time.Unix(1000, 0).Add(coingecko.BackupFor - time.Second)
	assert.Equal(t, first, serve(t, e, http.MethodGet, "/aggregator/api/prices").Body.String())
	assert.Equal(t, 3, doer.calls)

	// 24 hours after the last read: nothing to serve, an empty list.
	clock.now = clock.now.Add(time.Second)
	rec := serve(t, e, http.MethodGet, "/aggregator/api/prices")
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "[]\n", rec.Body.String(), "[] where the aggregator answers null")

	// CoinGecko answers again: the new price, once a minute has passed
	// since the last failed read.
	doer.fail = false
	clock.now = clock.now.Add(coingecko.RetryAfter)
	assert.Equal(t, `[{"denom":"bzedge","price":0.0003,"price_denom":"usd"}]`+"\n",
		serve(t, e, http.MethodGet, "/aggregator/api/prices").Body.String())
}

func TestCompatPricesWithNothingReadAnswerAnEmptyList(t *testing.T) {
	rec := serve(t, compatServer(t, &geckoDoer{fail: true}, &compatClock{now: time.Unix(1000, 0)}), http.MethodGet, "/aggregator/api/prices")
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "[]\n", rec.Body.String())
}

func TestCompatPricesNeedAFeed(t *testing.T) {
	assert.Equal(t, http.StatusNotFound, serve(t, server.New(server.Deps{}), http.MethodGet, "/aggregator/api/prices").Code)
}

// corsRequest sends method to path from origin, a preflight for OPTIONS.
func corsRequest(e *echo.Echo, method, path, origin string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set(echo.HeaderOrigin, origin)
	if method == http.MethodOptions {
		req.Header.Set(echo.HeaderAccessControlRequestMethod, http.MethodGet)
	}
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec
}

// The backend sends no CORS headers on any route, preflights included:
// nginx in front of it owns CORS, and a second Access-Control-Allow-Origin
// would make browsers reject the answer.
func TestNoRouteSendsCORSHeaders(t *testing.T) {
	const origin = "https://dex.getbze.com"
	e := compatServer(t, &geckoDoer{body: recordedGecko}, &compatClock{now: time.Unix(1000, 0)})
	rec := corsRequest(e, http.MethodGet, server.CompatPrefix+"/prices", origin)
	require.Equal(t, http.StatusOK, rec.Code)
	assertNoCORS(t, rec, "compat GET")

	for _, path := range []string{server.CompatPrefix + "/prices", server.APIPrefix + "/blocks/x", server.RegistryPrefix + "/assets", "/health"} {
		for _, method := range []string{http.MethodGet, http.MethodOptions} {
			assertNoCORS(t, corsRequest(e, method, path, origin), method+" "+path)
		}
	}
}

// assertNoCORS fails when rec carries any Access-Control-* header.
func assertNoCORS(t *testing.T, rec *httptest.ResponseRecorder, msg string) {
	t.Helper()
	for name := range rec.Header() {
		assert.NotContains(t, strings.ToLower(name), "access-control-", "%s: %s", msg, name)
	}
}

func TestCompatRoutesLiveOnlyUnderTheAggregatorPrefix(t *testing.T) {
	e := compatServer(t, &geckoDoer{body: recordedGecko}, &compatClock{now: time.Unix(1000, 0)})
	assert.Equal(t, http.StatusOK, serve(t, e, http.MethodGet, server.CompatPrefix+"/prices").Code)

	// The aggregator's own path is not served: callers add /aggregator to the host.
	rec := corsRequest(e, http.MethodGet, "/api/prices", "https://app.getbze.com")
	assert.Equal(t, http.StatusNotFound, rec.Code)
}
