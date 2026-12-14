package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestFuturesReconcilesAndGeneratesBalancedEntries(t *testing.T) {
	mismatch := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/fapi/v1/income":
			fee := "-1"
			if mismatch {
				fee = "-2"
			}
			fmt.Fprintf(w, `[{"symbol":"BTCUSDT","incomeType":"COMMISSION","income":%q,"asset":"USDT","time":1760000000000,"tranId":1,"tradeId":"12"},{"symbol":"BTCUSDT","incomeType":"REALIZED_PNL","income":"3","asset":"USDT","time":1760000000000,"tranId":2,"tradeId":"12"},{"incomeType":"FUNDING_FEE","income":"-0.1","asset":"USDT","time":1760000000000,"tranId":3}]`, fee)
		case "/fapi/v1/userTrades":
			fmt.Fprint(w, `[{"symbol":"BTCUSDT","id":12,"orderId":34,"side":"SELL","positionSide":"LONG","price":"100","qty":"1","realizedPnl":"3","commission":"1","commissionAsset":"USDT","time":1760000000000}]`)
		default:
			t.Fatal(r.URL.Path)
		}
	}))
	defer srv.Close()
	t.Setenv("BINANCE_FUTURES_BASE_URL", srv.URL)
	c := &BinanceClient{APIKey: "key", APISecret: "secret", HTTPClient: srv.Client()}
	from := time.UnixMilli(1760000000000)
	to := from.Add(time.Second)
	tx, err := c.FetchFuturesTransactions(context.Background(), from, to, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(tx) != 2 {
		t.Fatalf("entries=%d", len(tx))
	}
	rendered := RenderBinanceTransaction(tx[1])
	if !strings.Contains(rendered, "usdm:BTCUSDT:12") || !strings.Contains(rendered, "Income:CapitalGains:Crypto") {
		t.Fatal(rendered)
	}
	mismatch = true
	_, err = c.FetchFuturesTransactions(context.Background(), from, to, nil, "")
	if err == nil {
		t.Fatal("mismatched fee must fail")
	}
}
func TestFuturesSaturationSplitsAndRefusesSameMillisecond(t *testing.T) {
	calls := 0
	rows, err := splitFuturesRange(context.Background(), 0, 1, func(_ context.Context, a, b int64) ([]int, error) {
		calls++
		if a == b {
			return []int{int(a)}, nil
		}
		return make([]int, 1000), nil
	})
	if err != nil || len(rows) != 2 || calls != 3 {
		t.Fatalf("rows=%v calls=%d err=%v", rows, calls, err)
	}
	_, err = splitFuturesRange(context.Background(), 0, 0, func(_ context.Context, a, b int64) ([]int, error) { return make([]int, 1000), nil })
	if err == nil {
		t.Fatal("saturated millisecond must fail")
	}
}

func TestFuturesTransferNeedsConfirmedCounterparty(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/fapi/v1/income" {
			fmt.Fprint(w, `[{"incomeType":"TRANSFER","income":"12","asset":"USDT","time":1760000000000,"tranId":9},{"incomeType":"INSURANCE_CLEAR","income":"-0.5","asset":"USDT","time":1760000000001,"tranId":10}]`)
			return
		}
		t.Fatal(r.URL.Path)
	}))
	defer srv.Close()
	t.Setenv("BINANCE_FUTURES_BASE_URL", srv.URL)
	c := &BinanceClient{APIKey: "key", APISecret: "secret", HTTPClient: srv.Client()}
	from := time.UnixMilli(1760000000000)
	to := from.Add(time.Second)
	if _, err := c.FetchFuturesTransactions(context.Background(), from, to, nil, ""); err == nil {
		t.Fatal("unconfirmed transfer must fail")
	}
	tx, err := c.FetchFuturesTransactions(context.Background(), from, to, nil, "Assets:Binance:USDT")
	if err != nil || len(tx) != 2 {
		t.Fatalf("tx=%v err=%v", tx, err)
	}
	if tx[0].Metadata["chain"] != "Assets:Binance:USDT => Assets:Binance:Futures" || tx[1].Postings[1].Account != "Expenses:Crypto:Fees:Liquidation" {
		t.Fatal("incorrect transfer or liquidation postings")
	}
}
