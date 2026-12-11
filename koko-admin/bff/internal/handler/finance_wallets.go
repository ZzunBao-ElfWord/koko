package handler

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
)

// FinanceVoiceTips GET /api/v1/finance/voice-tips?ledger&status&user&from&to&page
// user 同时匹配打赏人与收款人。
func (d Deps) FinanceVoiceTips(c *gin.Context) {
	ledger := financeLedgerOf(c)
	filter := bson.M{}
	if s := c.Query("status"); s != "" {
		filter["status"] = s
	}
	if ids := d.financeUserIDs(c.Request.Context(), c.Query("user")); ids != nil {
		filter["$or"] = bson.A{bson.M{"sender_id": bson.M{"$in": ids}}, bson.M{"recipient_id": bson.M{"$in": ids}}}
	}
	d.financeList(c, d.RevoltCol(ledger.Tips), filter, []string{"sender_id", "recipient_id"}, func(doc bson.M, names map[string]string) gin.H {
		sender, recipient := financeStr(doc["sender_id"]), financeStr(doc["recipient_id"])
		return gin.H{
			"id": financeStr(doc["_id"]), "channel_id": financeStr(doc["channel_id"]),
			"sender_id": sender, "sender_name": names[sender],
			"recipient_id": recipient, "recipient_name": names[recipient],
			"coins": financeInt(doc["coins"]), "income_cents": financeInt(doc["income_cents"]),
			"recipient_share_bps": financeInt(doc["recipient_share_bps"]),
			"coins_per_yuan":      financeInt(doc["coins_per_yuan"]),
			"status":              financeStr(doc["status"]), "created_at": financeFloat(doc["created_at"]),
		}
	})
}

var financeWalletSorts = map[string]string{
	"kcoin": "kcoin", "available": "available", "frozen": "frozen", "total_income": "total_income", "updated_at": "updated_at",
}

// FinanceWallets GET /api/v1/finance/wallets?ledger&user&sort=kcoin&nonzero=1&page
func (d Deps) FinanceWallets(c *gin.Context) {
	ledger := financeLedgerOf(c)
	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()
	page, size := financePage(c)
	filter := bson.M{}
	if ids := d.financeUserIDs(ctx, c.Query("user")); ids != nil {
		filter["_id"] = bson.M{"$in": ids}
	}
	if c.Query("nonzero") == "1" {
		filter["$or"] = bson.A{
			bson.M{"kcoin": bson.M{"$ne": 0}}, bson.M{"available": bson.M{"$ne": 0}},
			bson.M{"frozen": bson.M{"$ne": 0}}, bson.M{"total_income": bson.M{"$ne": 0}},
		}
	}
	sortField, ok := financeWalletSorts[c.Query("sort")]
	if !ok {
		sortField = "kcoin"
	}
	col := d.RevoltCol(ledger.Wallets)
	total, err := col.CountDocuments(ctx, filter)
	if err != nil {
		d.financeFail(c, err)
		return
	}
	cur, err := col.Find(ctx, filter, financeFindOpts(page, size, bson.D{{Key: sortField, Value: -1}, {Key: "_id", Value: 1}}).
		SetProjection(bson.M{"apple_orders": 0, "voice_tip_debits": 0}))
	if err != nil {
		d.financeFail(c, err)
		return
	}
	var docs []bson.M
	if err := cur.All(ctx, &docs); err != nil {
		d.financeFail(c, err)
		return
	}
	ids := make([]string, 0, len(docs))
	for _, doc := range docs {
		ids = append(ids, financeStr(doc["_id"]))
	}
	names := d.financeUsernames(ctx, ids)
	items := make([]gin.H, 0, len(docs))
	for _, doc := range docs {
		uid := financeStr(doc["_id"])
		items = append(items, gin.H{
			"user_id": uid, "username": names[uid],
			"kcoin": financeInt(doc["kcoin"]), "available": financeInt(doc["available"]),
			"frozen": financeInt(doc["frozen"]), "total_income": financeInt(doc["total_income"]),
			"apple_refund_debt": financeInt(doc["apple_refund_debt"]), "updated_at": financeFloat(doc["updated_at"]),
		})
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "total": total, "page": page, "page_size": size})
}
