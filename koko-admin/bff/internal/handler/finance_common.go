package handler

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// 财务管理（只读对账）：仅 super_admin。数据全部来自 revolt 库中 koko-auth 写入的钱包集合。
// 正式账本与 Apple 沙盒账本物理隔离，通过 ?ledger=sandbox 切换。

const financeMaxPageSize = 100

type financeLedger struct {
	Sandbox      bool
	Wallets      string
	Transactions string
	Tips         string
}

func financeLedgerOf(c *gin.Context) financeLedger {
	if c.Query("ledger") == "sandbox" {
		return financeLedger{true, "wallets_apple_sandbox", "wallet_transactions_apple_sandbox", "voice_tip_orders_sandbox"}
	}
	return financeLedger{false, "wallets", "wallet_transactions", "voice_tip_orders"}
}

func financePage(c *gin.Context) (int64, int64) {
	page, _ := strconv.ParseInt(c.DefaultQuery("page", "1"), 10, 64)
	size, _ := strconv.ParseInt(c.DefaultQuery("page_size", "20"), 10, 64)
	if page < 1 {
		page = 1
	}
	if size < 1 || size > financeMaxPageSize {
		size = 20
	}
	return page, size
}

func financeFindOpts(page, size int64, sort bson.D) *options.FindOptions {
	return options.Find().SetSort(sort).SetSkip((page - 1) * size).SetLimit(size)
}

// financeInt 兼容 Mongo 中 int32 / int64 / float64 混存的数值字段。
func financeInt(v any) int64 {
	switch n := v.(type) {
	case int32:
		return int64(n)
	case int64:
		return n
	case float64:
		return int64(n)
	case float32:
		return int64(n)
	}
	return 0
}

func financeFloat(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int32:
		return float64(n)
	case int64:
		return float64(n)
	}
	return 0
}

func financeStr(v any) string {
	s, _ := v.(string)
	return s
}

var financeTZ = func() *time.Location {
	if loc, err := time.LoadLocation("Asia/Shanghai"); err == nil {
		return loc
	}
	return time.FixedZone("CST", 8*3600)
}()

// financeTimeRange 解析 from/to（YYYY-MM-DD，北京时间，含当天），返回 created_at（Unix 秒）过滤条件。
func financeTimeRange(c *gin.Context) bson.M {
	cond := bson.M{}
	if t, err := time.ParseInLocation("2006-01-02", c.Query("from"), financeTZ); err == nil {
		cond["$gte"] = float64(t.Unix())
	}
	if t, err := time.ParseInLocation("2006-01-02", c.Query("to"), financeTZ); err == nil {
		cond["$lt"] = float64(t.AddDate(0, 0, 1).Unix())
	}
	if len(cond) == 0 {
		return nil
	}
	return cond
}

// financeUserIDs 把搜索词解析为用户 ID 集合：原样作为 ID，并按用户名前缀（不区分大小写）匹配最多 50 个用户。
func (d Deps) financeUserIDs(ctx context.Context, q string) []string {
	q = strings.TrimSpace(q)
	if q == "" {
		return nil
	}
	ids := []string{q}
	cur, err := d.RevoltCol("users").Find(ctx,
		bson.M{"username": bson.M{"$regex": "^" + regexp.QuoteMeta(q), "$options": "i"}},
		options.Find().SetLimit(50).SetProjection(bson.M{"_id": 1}))
	if err != nil {
		return ids
	}
	defer cur.Close(ctx)
	for cur.Next(ctx) {
		var u struct {
			ID string `bson:"_id"`
		}
		if cur.Decode(&u) == nil && u.ID != q {
			ids = append(ids, u.ID)
		}
	}
	return ids
}

// financeUsernames 批量把用户 ID 映射成用户名，用于列表展示。
func (d Deps) financeUsernames(ctx context.Context, ids []string) map[string]string {
	names := map[string]string{}
	if len(ids) == 0 {
		return names
	}
	cur, err := d.RevoltCol("users").Find(ctx, bson.M{"_id": bson.M{"$in": ids}},
		options.Find().SetProjection(bson.M{"username": 1, "discriminator": 1}))
	if err != nil {
		return names
	}
	defer cur.Close(ctx)
	for cur.Next(ctx) {
		var u struct {
			ID            string `bson:"_id"`
			Username      string `bson:"username"`
			Discriminator string `bson:"discriminator"`
		}
		if cur.Decode(&u) == nil {
			if u.Discriminator != "" {
				names[u.ID] = u.Username + "#" + u.Discriminator
			} else {
				names[u.ID] = u.Username
			}
		}
	}
	return names
}
