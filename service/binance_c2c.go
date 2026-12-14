package service

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

type c2cOrder struct {
	OrderNumber     string `json:"orderNumber"`
	TradeType       string `json:"tradeType"`
	Asset           string `json:"asset"`
	Fiat            string `json:"fiat"`
	Amount          string `json:"amount"`
	TotalPrice      string `json:"totalPrice"`
	OrderStatus     string `json:"orderStatus"`
	TakerCommission string `json:"takerCommission"`
	Commission      string `json:"commission"`
	PayMethodName   string `json:"payMethodName"`
	CreateTime      int64  `json:"createTime"`
}

// FetchC2COrders fetches both sides and all pages. Binance bounds C2C queries to 30 days.
func (c *BinanceClient) FetchC2COrders(ctx context.Context, from, to time.Time) ([]GeneratedTransaction, error) {
	if from.IsZero() || to.IsZero() || to.Before(from) {
		return nil, fmt.Errorf("C2C 查询必须提供有效的起止日期")
	}
	var result []GeneratedTransaction
	seen := map[string]bool{}
	for start := from; !start.After(to); {
		end := start.Add(30*24*time.Hour - time.Millisecond)
		if end.After(to) {
			end = to
		}
		for _, side := range []string{"BUY", "SELL"} {
			for page := 1; ; page++ {
				q := url.Values{"tradeType": {side}, "startTimestamp": {strconv.FormatInt(start.UnixMilli(), 10)}, "endTimestamp": {strconv.FormatInt(end.UnixMilli(), 10)}, "page": {strconv.Itoa(page)}, "rows": {"100"}}
				var response struct {
					Code    string     `json:"code"`
					Message string     `json:"message"`
					Data    []c2cOrder `json:"data"`
					Total   int        `json:"total"`
					Success bool       `json:"success"`
				}
				if err := c.SignedGET(ctx, "/sapi/v1/c2c/orderMatch/listUserOrderHistory", q, &response); err != nil {
					return nil, err
				}
				if response.Code != "000000" {
					return nil, fmt.Errorf("C2C API: %s %s", response.Code, response.Message)
				}
				for _, o := range response.Data {
					if o.OrderStatus != "COMPLETED" {
						continue
					}
					if seen[o.OrderNumber] {
						return nil, fmt.Errorf("C2C API 返回重复订单 %s，分页无法确认", o.OrderNumber)
					}
					seen[o.OrderNumber] = true
					if o.TradeType != side || o.OrderNumber == "" || o.CreateTime == 0 {
						return nil, fmt.Errorf("C2C 订单字段不完整")
					}
					amount, err := decimal.NewFromString(o.Amount)
					if err != nil || !amount.IsPositive() {
						return nil, fmt.Errorf("C2C %s 数量无效", o.OrderNumber)
					}
					total, err := decimal.NewFromString(o.TotalPrice)
					if err != nil || !total.IsPositive() {
						return nil, fmt.Errorf("C2C %s 金额无效", o.OrderNumber)
					}
					for _, feeText := range []string{o.TakerCommission, o.Commission} {
						if feeText == "" {
							continue
						}
						fee, err := decimal.NewFromString(feeText)
						if err != nil || !fee.IsZero() {
							return nil, fmt.Errorf("C2C %s 存在需要人工核对的手续费", o.OrderNumber)
						}
					}
					asset, fiat := strings.ToUpper(o.Asset), strings.ToUpper(o.Fiat)
					if !isCashLikeAsset(asset) || fiat != "CNY" {
						return nil, fmt.Errorf("C2C %s 的币种需要人工核对", o.OrderNumber)
					}
					when := time.UnixMilli(o.CreateTime).In(time.Local)
					txn := GeneratedTransaction{Date: when, Time: when.Format("15:04:05"), Payee: "Binance", Narration: "fiat_buy", Metadata: map[string]string{"bill": "binance", "source_id": o.OrderNumber, "payment_method": o.PayMethodName}}
					if side == "SELL" {
						amount = amount.Neg()
						total = total.Neg()
						txn.Narration = "fiat_sell"
					}
					txn.Postings = []GeneratedPosting{{Account: cryptoAccount(asset), Currency: asset, Units: amount, Price: total.Abs(), PriceCurrency: fiat, HasPrice: true, TotalPrice: true}, {Account: "Assets:Crypto", Currency: fiat, Units: total.Neg()}}
					result = append(result, txn)
				}
				if len(response.Data) < 100 {
					if response.Total > page*100 {
						return nil, fmt.Errorf("C2C API 返回不完整的分页")
					}
					break
				}
				if page >= 10000 {
					return nil, fmt.Errorf("C2C 分页超过上限")
				}
			}
		}
		start = end.Add(time.Millisecond)
	}
	sort.SliceStable(result, func(i, j int) bool { return result[i].Date.Before(result[j].Date) })
	return result, nil
}
