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

func TestC2COrdersBothSidesAndExactTotal(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/sapi/v1/c2c/orderMatch/listUserOrderHistory" {
			t.Fatal(r.URL.Path)
		}
		side := r.URL.Query().Get("tradeType")
		fmt.Fprintf(w, `{"code":"000000","total":1,"data":[{"orderNumber":"%s-id","tradeType":"%s","asset":"USDT","fiat":"CNY","amount":"3","totalPrice":"20","orderStatus":"COMPLETED","takerCommission":"0","createTime":1760000000000}]}`, side, side)
	}))
	defer server.Close()
	c := &BinanceClient{BaseURL: server.URL, APIKey: "key", APISecret: "secret", HTTPClient: server.Client()}
	tx, err := c.FetchC2COrders(context.Background(), time.UnixMilli(1760000000000), time.UnixMilli(1760000001000))
	if err != nil {
		t.Fatal(err)
	}
	if len(tx) != 2 {
		t.Fatalf("got %d", len(tx))
	}
	if !strings.Contains(RenderBinanceTransaction(tx[0]), "3 USDT @@ 20 CNY") || !strings.Contains(RenderBinanceTransaction(tx[1]), "-3 USDT @@ 20 CNY") {
		t.Fatal("incorrect amount or total price")
	}
	if !tx[0].Postings[1].Units.IsNegative() || !tx[1].Postings[1].Units.IsPositive() {
		t.Fatal("incorrect fiat direction")
	}
}

func TestC2CRejectsUnreconciledFees(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"code":"000000","data":[{"orderNumber":"1","tradeType":"BUY","asset":"USDT","fiat":"CNY","amount":"3","totalPrice":"20","orderStatus":"COMPLETED","takerCommission":"0.1","createTime":1760000000000}]}`)
	}))
	defer server.Close()
	c := &BinanceClient{BaseURL: server.URL, APIKey: "key", APISecret: "secret", HTTPClient: server.Client()}
	_, err := c.FetchC2COrders(context.Background(), time.UnixMilli(1760000000000), time.UnixMilli(1760000001000))
	if err == nil {
		t.Fatal("fee must require review")
	}
}
