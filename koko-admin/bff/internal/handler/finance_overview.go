package handler

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

type financeGroupRow struct {
	Type        string `json:"type,omitempty"`
	Status      string `json:"status"`
	Count       int64  `json:"count"`
	AmountCents int64  `json:"amount_cents"`
	Coins       int64  `json:"coins"`
}

// FinanceOverview GET /api/v1/finance/overview?ledger=production|sandbox
// 总览：钱包存量、流水按类型/状态汇总、语音打赏、支付宝充值订单（仅正式账本）。
func (d Deps) FinanceOverview(c *gin.Context) {
	ledger := financeLedgerOf(c)
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()

	wallets := bson.M{}
	if rows, err := financeAggregate(ctx, d.RevoltCol(ledger.Wallets), mongo.Pipeline{
		{{Key: "$group", Value: bson.M{
			"_id": nil, "users": bson.M{"$sum": 1},
			"kcoin": bson.M{"$sum": "$kcoin"}, "available": bson.M{"$sum": "$available"},
			"frozen": bson.M{"$sum": "$frozen"}, "total_income": bson.M{"$sum": "$total_income"},
			"apple_refund_debt": bson.M{"$sum": "$apple_refund_debt"},
		}}},
	}); err != nil {
		d.financeFail(c, err)
		return
	} else if len(rows) > 0 {
		for _, k := range []string{"users", "kcoin", "available", "frozen", "total_income", "apple_refund_debt"} {
			wallets[k] = financeInt(rows[0][k])
		}
	}

	tx, err := financeGroups(ctx, d.RevoltCol(ledger.Transactions), bson.M{"type": "$type", "status": "$status"}, "$amount_cents", "$coin_delta")
	if err != nil {
		d.financeFail(c, err)
		return
	}
	tips, err := financeGroups(ctx, d.RevoltCol(ledger.Tips), bson.M{"status": "$status"}, "$income_cents", "$coins")
	if err != nil {
		d.financeFail(c, err)
		return
	}
	recharges := []financeGroupRow{}
	if !ledger.Sandbox {
		if recharges, err = financeGroups(ctx, d.RevoltCol("recharge_orders"), bson.M{"status": "$status"}, "$amount_cents", "$coins"); err != nil {
			d.financeFail(c, err)
			return
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"ledger":  map[bool]string{true: "sandbox", false: "production"}[ledger.Sandbox],
		"wallets": wallets, "transactions": tx, "voice_tips": tips, "recharges": recharges,
	})
}

func financeAggregate(ctx context.Context, col *mongo.Collection, p mongo.Pipeline) ([]bson.M, error) {
	cur, err := col.Aggregate(ctx, p)
	if err != nil {
		return nil, err
	}
	var rows []bson.M
	err = cur.All(ctx, &rows)
	return rows, err
}

func financeGroups(ctx context.Context, col *mongo.Collection, key bson.M, amountField, coinField string) ([]financeGroupRow, error) {
	rows, err := financeAggregate(ctx, col, mongo.Pipeline{
		{{Key: "$group", Value: bson.M{
			"_id": key, "count": bson.M{"$sum": 1},
			"amount": bson.M{"$sum": amountField}, "coins": bson.M{"$sum": coinField},
		}}},
		{{Key: "$sort", Value: bson.D{{Key: "_id.type", Value: 1}, {Key: "_id.status", Value: 1}}}},
	})
	if err != nil {
		return nil, err
	}
	out := make([]financeGroupRow, 0, len(rows))
	for _, r := range rows {
		id, _ := r["_id"].(bson.M)
		out = append(out, financeGroupRow{
			Type: financeStr(id["type"]), Status: financeStr(id["status"]),
			Count: financeInt(r["count"]), AmountCents: financeInt(r["amount"]), Coins: financeInt(r["coins"]),
		})
	}
	return out, nil
}

func (d Deps) financeFail(c *gin.Context, err error) {
	d.Log.Error("finance query failed", "path", c.FullPath(), "error", err)
	c.JSON(http.StatusInternalServerError, gin.H{"error": "internal", "message": "财务数据查询失败"})
}
