package handler

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

// financeList 通用分页查询：过滤 → 计数 → 按 created_at 倒序取一页 → 回填用户名。
func (d Deps) financeList(c *gin.Context, col *mongo.Collection, filter bson.M, userFields []string, row func(bson.M, map[string]string) gin.H) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()
	page, size := financePage(c)
	if r := financeTimeRange(c); r != nil {
		filter["created_at"] = r
	}
	total, err := col.CountDocuments(ctx, filter)
	if err != nil {
		d.financeFail(c, err)
		return
	}
	cur, err := col.Find(ctx, filter, financeFindOpts(page, size, bson.D{{Key: "created_at", Value: -1}, {Key: "_id", Value: -1}}))
	if err != nil {
		d.financeFail(c, err)
		return
	}
	var docs []bson.M
	if err := cur.All(ctx, &docs); err != nil {
		d.financeFail(c, err)
		return
	}
	ids := []string{}
	for _, doc := range docs {
		for _, f := range userFields {
			if s := financeStr(doc[f]); s != "" {
				ids = append(ids, s)
			}
		}
	}
	names := d.financeUsernames(ctx, ids)
	items := make([]gin.H, 0, len(docs))
	for _, doc := range docs {
		items = append(items, row(doc, names))
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "total": total, "page": page, "page_size": size})
}

// FinanceTransactions GET /api/v1/finance/transactions?ledger&type&status&user&from&to&page
func (d Deps) FinanceTransactions(c *gin.Context) {
	ledger := financeLedgerOf(c)
	filter := bson.M{}
	if t := c.Query("type"); t != "" {
		filter["type"] = t
	}
	if s := c.Query("status"); s != "" {
		filter["status"] = s
	}
	if ids := d.financeUserIDs(c.Request.Context(), c.Query("user")); ids != nil {
		filter["user_id"] = bson.M{"$in": ids}
	}
	d.financeList(c, d.RevoltCol(ledger.Transactions), filter, []string{"user_id"}, func(doc bson.M, names map[string]string) gin.H {
		uid := financeStr(doc["user_id"])
		return gin.H{
			"id": financeStr(doc["_id"]), "user_id": uid, "username": names[uid],
			"type": financeStr(doc["type"]), "title": financeStr(doc["title"]), "subtitle": financeStr(doc["subtitle"]),
			"amount_cents": financeInt(doc["amount_cents"]), "coin_delta": financeInt(doc["coin_delta"]),
			"status": financeStr(doc["status"]), "created_at": financeFloat(doc["created_at"]),
		}
	})
}

// FinanceRecharges GET /api/v1/finance/recharges?status&user&from&to&page
// 支付宝充值订单（正式账本；Apple 内购充值以 type=recharge 记在资金流水中）。
func (d Deps) FinanceRecharges(c *gin.Context) {
	filter := bson.M{}
	if s := c.Query("status"); s != "" {
		filter["status"] = s
	}
	if q := c.Query("user"); q != "" {
		ids := d.financeUserIDs(c.Request.Context(), q)
		filter["$or"] = bson.A{bson.M{"user_id": bson.M{"$in": ids}}, bson.M{"_id": q}, bson.M{"trade_no": q}}
	}
	d.financeList(c, d.RevoltCol("recharge_orders"), filter, []string{"user_id"}, func(doc bson.M, names map[string]string) gin.H {
		uid := financeStr(doc["user_id"])
		return gin.H{
			"id": financeStr(doc["_id"]), "user_id": uid, "username": names[uid],
			"channel": financeStr(doc["channel"]), "amount_cents": financeInt(doc["amount_cents"]),
			"coins": financeInt(doc["coins"]), "status": financeStr(doc["status"]),
			"trade_no":   financeStr(doc["trade_no"]),
			"created_at": financeFloat(doc["created_at"]), "paid_at": financeFloat(doc["paid_at"]),
		}
	})
}
