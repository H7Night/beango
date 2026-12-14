package service

import (
	"context"
	"fmt"
	"github.com/shopspring/decimal"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

type futuresIncome struct {
	Symbol     string `json:"symbol"`
	IncomeType string `json:"incomeType"`
	Income     string `json:"income"`
	Asset      string `json:"asset"`
	Time       int64  `json:"time"`
	TranID     int64  `json:"tranId"`
	TradeID    string `json:"tradeId"`
}
type futuresTrade struct {
	Symbol          string `json:"symbol"`
	ID              int64  `json:"id"`
	OrderID         int64  `json:"orderId"`
	Side            string `json:"side"`
	PositionSide    string `json:"positionSide"`
	Price           string `json:"price"`
	Qty             string `json:"qty"`
	RealizedPnl     string `json:"realizedPnl"`
	Commission      string `json:"commission"`
	CommissionAsset string `json:"commissionAsset"`
	Time            int64  `json:"time"`
}

// splitFuturesRange recursively splits saturated responses; no page can silently truncate.
func splitFuturesRange[T any](ctx context.Context, start, end int64, fetch func(context.Context, int64, int64) ([]T, error)) ([]T, error) {
	rows, err := fetch(ctx, start, end)
	if err != nil {
		return nil, err
	}
	if len(rows) < 1000 {
		return rows, nil
	}
	if start >= end {
		return nil, fmt.Errorf("合约接口在同一毫秒返回 1000 笔，无法保证完整")
	}
	mid := start + (end-start)/2
	a, err := splitFuturesRange(ctx, start, mid, fetch)
	if err != nil {
		return nil, err
	}
	b, err := splitFuturesRange(ctx, mid+1, end, fetch)
	if err != nil {
		return nil, err
	}
	return append(a, b...), nil
}

func (c *BinanceClient) FetchFuturesTransactions(ctx context.Context, from, to time.Time, symbols []string, transferAccount string) ([]GeneratedTransaction, error) {
	if from.IsZero() || to.IsZero() || to.Before(from) {
		return nil, fmt.Errorf("合约查询必须提供有效的起止日期")
	}
	fc := *c
	fc.BaseURL = strings.TrimRight(os.Getenv("BINANCE_FUTURES_BASE_URL"), "/")
	if fc.BaseURL == "" {
		fc.BaseURL = "https://fapi.binance.com"
	}
	lastRequest := time.Time{}
	throttle := func(ctx context.Context) error {
		wait := time.Until(lastRequest.Add(2 * time.Second))
		if wait > 0 {
			timer := time.NewTimer(wait)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-timer.C:
			}
		}
		lastRequest = time.Now()
		return nil
	}
	var incomes []futuresIncome
	var trades []futuresTrade
	symbolSet := map[string]bool{}
	for _, s := range symbols {
		symbolSet[strings.ToUpper(s)] = true
	}
	for start := from.UnixMilli(); start <= to.UnixMilli(); {
		end := start + int64(6*24*time.Hour/time.Millisecond) - 1
		if end > to.UnixMilli() {
			end = to.UnixMilli()
		}
		rows, err := splitFuturesRange(ctx, start, end, func(ctx context.Context, a, b int64) ([]futuresIncome, error) {
			var rows []futuresIncome
			if err := throttle(ctx); err != nil {
				return nil, err
			}
			err := fc.SignedGET(ctx, "/fapi/v1/income", url.Values{"startTime": {strconv.FormatInt(a, 10)}, "endTime": {strconv.FormatInt(b, 10)}, "limit": {"1000"}}, &rows)
			return rows, err
		})
		if err != nil {
			return nil, err
		}
		incomes = append(incomes, rows...)
		for _, row := range rows {
			if row.Symbol != "" {
				symbolSet[row.Symbol] = true
			}
		}
		start = end + 1
	}
	for symbol := range symbolSet {
		for start := from.UnixMilli(); start <= to.UnixMilli(); {
			end := start + int64(6*24*time.Hour/time.Millisecond) - 1
			if end > to.UnixMilli() {
				end = to.UnixMilli()
			}
			rows, err := splitFuturesRange(ctx, start, end, func(ctx context.Context, a, b int64) ([]futuresTrade, error) {
				var rows []futuresTrade
				if err := throttle(ctx); err != nil {
					return nil, err
				}
				err := fc.SignedGET(ctx, "/fapi/v1/userTrades", url.Values{"symbol": {symbol}, "startTime": {strconv.FormatInt(a, 10)}, "endTime": {strconv.FormatInt(b, 10)}, "limit": {"1000"}}, &rows)
				return rows, err
			})
			if err != nil {
				return nil, err
			}
			trades = append(trades, rows...)
			start = end + 1
		}
	}
	// Reconcile every fee and realised P&L entry to a fetched fill before emitting anything.
	expected := map[string]decimal.Decimal{}
	actual := map[string]decimal.Decimal{}
	for _, row := range incomes {
		if row.IncomeType != "COMMISSION" && row.IncomeType != "REALIZED_PNL" {
			continue
		}
		if row.TradeID == "" || row.TradeID == "0" || row.Symbol == "" {
			return nil, fmt.Errorf("合约收入流水缺少成交编号，无法对账")
		}
		n, err := decimal.NewFromString(row.Income)
		if err != nil {
			return nil, fmt.Errorf("合约收入金额无效")
		}
		key := row.Symbol + ":" + row.TradeID + ":" + row.IncomeType + ":" + row.Asset
		expected[key] = expected[key].Add(n)
	}
	for _, row := range trades {
		fee, err := decimal.NewFromString(row.Commission)
		if err != nil {
			return nil, err
		}
		pnl, err := decimal.NewFromString(row.RealizedPnl)
		if err != nil {
			return nil, err
		}
		prefix := row.Symbol + ":" + strconv.FormatInt(row.ID, 10) + ":"
		actual[prefix+"COMMISSION:"+row.CommissionAsset] = actual[prefix+"COMMISSION:"+row.CommissionAsset].Sub(fee)
		actual[prefix+"REALIZED_PNL:USDT"] = actual[prefix+"REALIZED_PNL:USDT"].Add(pnl)
	}
	for key, amount := range expected {
		if !amount.Equal(actual[key]) {
			return nil, fmt.Errorf("合约流水与成交无法对账: %s", key)
		}
	}
	for key, amount := range actual {
		if !amount.Equal(expected[key]) {
			return nil, fmt.Errorf("合约成交缺少匹配资金流水: %s", key)
		}
	}
	var unresolved []string
	for _, row := range incomes {
		if row.IncomeType != "TRANSFER" || transferAccount != "" {
			continue
		}
		unresolved = append(unresolved, fmt.Sprintf("%s %s %s id=%d", time.UnixMilli(row.Time).In(time.Local).Format("2006-01-02 15:04:05"), row.Income, row.Asset, row.TranID))
	}
	if len(unresolved) > 0 {
		return nil, fmt.Errorf("合约划转对方账户需要确认：\n%s", strings.Join(unresolved, "\n"))
	}
	var out []GeneratedTransaction
	incomeIDs := map[int64]string{}
	for _, row := range incomes {
		if row.IncomeType == "COMMISSION" || row.IncomeType == "REALIZED_PNL" {
			continue
		}
		if previous, exists := incomeIDs[row.TranID]; exists {
			return nil, fmt.Errorf("合约资金流水编号重复: %d (%s, %s)", row.TranID, previous, row.IncomeType)
		}
		incomeIDs[row.TranID] = row.IncomeType
		n, err := decimal.NewFromString(row.Income)
		if err != nil || row.TranID == 0 || row.Asset == "" {
			return nil, fmt.Errorf("合约资金流水字段无效")
		}
		if n.IsZero() {
			continue
		}
		when := time.UnixMilli(row.Time).In(time.Local)
		tx := GeneratedTransaction{Date: when, Time: when.Format("15:04:05"), Payee: "Binance", Narration: "usdm_" + strings.ToLower(row.IncomeType), Metadata: map[string]string{"bill": "binance", "source_id": fmt.Sprintf("usdm-income:%d", row.TranID), "income_type": row.IncomeType}}
		counter := ""
		switch row.IncomeType {
		case "TRANSFER":
			if row.Asset != "USDT" || transferAccount != "Assets:Binance:USDT" {
				return nil, fmt.Errorf("合约划转 %d 的对方账户或币种需要人工核对", row.TranID)
			}
			counter = transferAccount
		case "INSURANCE_CLEAR":
			if !n.IsNegative() {
				return nil, fmt.Errorf("清算费用 %d 的方向需要人工核对", row.TranID)
			}
			counter = "Expenses:Crypto:Fees:Liquidation"
		case "FUNDING_FEE":
			if n.IsPositive() {
				counter = "Income:Crypto:Funding"
			} else {
				counter = "Expenses:Crypto:Funding"
			}
		default:
			return nil, fmt.Errorf("合约资金流水类型 %s 需要人工确认", row.IncomeType)
		}
		if row.IncomeType == "TRANSFER" {
			if n.IsPositive() {
				tx.Metadata["chain"] = counter + " => Assets:Binance:Futures"
			} else {
				tx.Metadata["chain"] = "Assets:Binance:Futures => " + counter
			}
		}
		tx.Postings = []GeneratedPosting{{Account: "Assets:Binance:Futures", Currency: row.Asset, Units: n}, {Account: counter, Currency: row.Asset, Units: n.Neg()}}
		out = append(out, tx)
	}
	for _, row := range trades {
		fee, err := decimal.NewFromString(row.Commission)
		if err != nil || fee.IsNegative() || row.CommissionAsset == "" || row.ID == 0 {
			return nil, fmt.Errorf("合约成交手续费或编号无效")
		}
		pnl, err := decimal.NewFromString(row.RealizedPnl)
		if err != nil {
			return nil, fmt.Errorf("合约成交盈亏无效")
		}
		if row.CommissionAsset != "USDT" {
			return nil, fmt.Errorf("合约 %s 手续费币种需要人工核对", row.Symbol)
		}
		when := time.UnixMilli(row.Time).In(time.Local)
		tx := GeneratedTransaction{Date: when, Time: when.Format("15:04:05"), Payee: "Binance", Narration: fmt.Sprintf("usdm_%s %s %s %s @ %s USDT", strings.ToLower(row.Side), row.Symbol, row.PositionSide, row.Qty, row.Price), Metadata: map[string]string{"bill": "binance", "source_id": fmt.Sprintf("usdm:%s:%d", row.Symbol, row.ID), "order_id": strconv.FormatInt(row.OrderID, 10), "symbol": row.Symbol, "side": strings.ToLower(row.Side), "position_side": row.PositionSide, "quantity": row.Qty, "price": row.Price, "realized_pnl": row.RealizedPnl}}
		if !fee.IsZero() {
			tx.Postings = append(tx.Postings, GeneratedPosting{Account: "Expenses:Crypto:Fees:Trading", Currency: row.CommissionAsset, Units: fee}, GeneratedPosting{Account: "Assets:Binance:Futures", Currency: row.CommissionAsset, Units: fee.Neg()})
		}
		if !pnl.IsZero() {
			account := "Income:CapitalGains:Crypto"
			if pnl.IsNegative() {
				account = "Expenses:CapitalLoss:Crypto"
			}
			tx.Postings = append(tx.Postings, GeneratedPosting{Account: "Assets:Binance:Futures", Currency: "USDT", Units: pnl}, GeneratedPosting{Account: account, Currency: "USDT", Units: pnl.Neg()})
		}
		if len(tx.Postings) == 0 {
			return nil, fmt.Errorf("合约成交 %s:%d 没有费用或盈亏，需要人工核对", row.Symbol, row.ID)
		}
		out = append(out, tx)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Date.Before(out[j].Date) })
	return out, nil
}
