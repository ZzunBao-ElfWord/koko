package handler

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"go.mongodb.org/mongo-driver/mongo/writeconcern"

	"koko-admin-bff/internal/store"
)

// Featured suffixes in display order from KOKO-888-靓号清单.csv.
//
//go:embed store_888_featured.txt
var featured888Suffixes string

var public888Pattern = regexp.MustCompile(`^888[0-9]{4}$`)
var public888Query = regexp.MustCompile(`^[0-9]{0,7}$`)

var ordered888, featured888 = build888Catalog()

func build888Catalog() ([]string, map[string]bool) {
	codes := make([]string, 0, 10000)
	featured := make(map[string]bool)
	for _, suffix := range strings.Fields(featured888Suffixes) {
		code := "888" + suffix
		if !public888Pattern.MatchString(code) || featured[code] {
			panic("invalid featured 888 number: " + code)
		}
		featured[code] = true
		codes = append(codes, code)
	}
	for n := 8880000; n <= 8889999; n++ {
		code := strconv.Itoa(n)
		if !featured[code] {
			codes = append(codes, code)
		}
	}
	return codes, featured
}

func price888(code string) int64 {
	if featured888[code] {
		return 2980
	}
	return 1980
}

const inventory888Collection = "store_888_inventory"

type inventory888Item struct {
	Code     string `bson:"_id" json:"code"`
	Price    int64  `bson:"price" json:"price"`
	Sold     bool   `bson:"sold" json:"sold"`
	Position int    `bson:"position" json:"-"`
}

// Seed888Inventory inserts missing numbers without changing existing prices or sale status.
func (d Deps) Seed888Inventory(ctx context.Context) error {
	col := d.AdminCol(inventory888Collection)
	if _, err := col.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{{Key: "position", Value: 1}},
	}); err != nil {
		return err
	}
	updates := make([]mongo.WriteModel, 0, len(ordered888))
	for index, code := range ordered888 {
		updates = append(updates, mongo.NewUpdateOneModel().
			SetFilter(bson.M{"_id": code}).
			SetUpdate(bson.M{"$setOnInsert": bson.M{
				"price": price888(code), "position": index + 1, "sold": false,
			}}).
			SetUpsert(true))
	}
	_, err := col.BulkWrite(ctx, updates, options.BulkWrite().SetOrdered(false))
	return err
}

func (d Deps) list888Inventory(ctx context.Context, query string, offset int, includeSold bool) ([]inventory888Item, int, bool, error) {
	exact := ""
	if len(query) == 4 {
		exact = "888" + query
	}
	match := bson.M{"_id": bson.M{"$regex": query}, "sold": false}
	available := bson.M{"owned.0": bson.M{"$exists": false}, "legacy.0": bson.M{"$exists": false}}
	visible := available
	if includeSold {
		match["sold"] = bson.M{"$in": bson.A{false, true}}
		visible = bson.M{"$or": bson.A{bson.M{"sold": true}, available}}
	}
	pipeline := []bson.M{
		{"$match": match},
		{"$set": bson.M{"position": bson.M{"$cond": bson.A{
			bson.M{"$eq": bson.A{"$_id", exact}}, 0, "$position",
		}}}},
		{"$match": bson.M{"position": bson.M{"$gte": offset}}},
		{"$sort": bson.M{"position": 1}},
		{"$lookup": bson.M{"from": "channel_numbers", "localField": "_id", "foreignField": "_id", "as": "owned"}},
		{"$lookup": bson.M{"from": "invite_codes", "localField": "_id", "foreignField": "code", "as": "legacy"}},
		{"$match": visible},
		{"$limit": 25},
		{"$project": bson.M{"_id": 1, "price": 1, "position": 1, "sold": 1}},
	}
	cursor, err := d.AdminCol(inventory888Collection).Aggregate(ctx, pipeline)
	if err != nil {
		return nil, offset, false, err
	}
	items := []inventory888Item{}
	if err := cursor.All(ctx, &items); err != nil {
		return nil, offset, false, err
	}
	hasMore := len(items) > 24
	if hasMore {
		items = items[:24]
	}
	if len(items) > 0 {
		offset = items[len(items)-1].Position + 1
	}
	return items, offset, hasMore, nil
}

func (d Deps) List888Numbers(c *gin.Context) {
	d.respond888Inventory(c, c.Query("include_sold") == "true")
}

func (d Deps) ListAdmin888Numbers(c *gin.Context) {
	d.respond888Inventory(c, true)
}

func (d Deps) respond888Inventory(c *gin.Context, includeSold bool) {
	query := strings.TrimSpace(c.Query("q"))
	offset, err := strconv.Atoi(c.DefaultQuery("offset", "0"))
	if err != nil || offset < 0 || offset > 10001 || !public888Query.MatchString(query) {
		c.JSON(http.StatusBadRequest, gin.H{"message": "搜索参数不正确"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 8*time.Second)
	defer cancel()
	items, nextOffset, hasMore, err := d.list888Inventory(ctx, query, offset, includeSold)
	if err != nil {
		d.Log.Error("list 888 inventory failed", "error", err)
		c.JSON(http.StatusServiceUnavailable, gin.H{"message": "暂时无法加载靓号"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "next_offset": nextOffset, "has_more": hasMore})
}

// Update888Price changes a single unsold number and rejects stale edits.
func (d Deps) Update888Price(c *gin.Context) {
	code := c.Param("code")
	var req struct {
		Price         int64 `json:"price" binding:"required,gt=0,lte=9007199254740991"`
		ExpectedPrice int64 `json:"expected_price" binding:"required,gt=0,lte=9007199254740991"`
	}
	if !public888Pattern.MatchString(code) || c.ShouldBindJSON(&req) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": "号码或售价无效，售价必须为正整数"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 8*time.Second)
	defer cancel()
	col := d.AdminCol(inventory888Collection)
	result, err := col.UpdateOne(ctx,
		bson.M{"_id": code, "sold": false, "price": req.ExpectedPrice},
		bson.M{"$set": bson.M{"price": req.Price}})
	if err != nil {
		d.Log.Error("update 888 price failed", "error", err, "code", code)
		c.JSON(http.StatusServiceUnavailable, gin.H{"message": "暂时无法修改售价，请重试"})
		return
	}
	if result.MatchedCount == 0 {
		c.JSON(http.StatusConflict, gin.H{"message": "号码已售出、已变价或不存在，请刷新列表"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": code, "price": req.Price})
}

var err888Unavailable = errors.New("888 number unavailable")
var err888Insufficient = errors.New("wallet cannot pay")
var err888PriceChanged = errors.New("888 price changed")

func (d Deps) buy888(ctx context.Context, uid, code string, expectedPrice int64) (storePurchaseResult, error) {
	base := storePurchaseResult{Code: code, Project: "888 系列"}
	session, err := d.Mongo.StartSession()
	if err != nil {
		return base, err
	}
	defer session.EndSession(ctx)
	result, err := session.WithTransaction(ctx, func(sc mongo.SessionContext) (interface{}, error) {
		var owned store.ChannelNumber
		err := d.AdminCol("channel_numbers").FindOne(sc, bson.M{"_id": code}).Decode(&owned)
		switch {
		case err == nil:
			if owned.OwnerID != uid {
				return nil, err888Unavailable
			}
			receipt := base
			receipt.AlreadyOwn = true
			return receipt, nil
		case !errors.Is(err, mongo.ErrNoDocuments):
			return nil, err
		}
		legacy := d.AdminCol("invite_codes").FindOne(sc, bson.M{"code": code}).Err()
		if !errors.Is(legacy, mongo.ErrNoDocuments) {
			if legacy == nil {
				return nil, err888Unavailable
			}
			return nil, legacy
		}

		inventory := d.AdminCol(inventory888Collection)
		stockFilter := bson.M{"_id": code, "sold": false}
		var stock inventory888Item
		if err := inventory.FindOne(sc, stockFilter).Decode(&stock); err != nil {
			if errors.Is(err, mongo.ErrNoDocuments) {
				return nil, err888Unavailable
			}
			return nil, err
		}
		price := stock.Price
		if price != expectedPrice || price <= 0 {
			return nil, err888PriceChanged
		}
		now := time.Now()
		sale, err := inventory.UpdateOne(sc, stockFilter, bson.M{"$set": bson.M{
			"sold": true, "sold_at": now,
		}})
		if err != nil {
			return nil, err
		}
		if sale.MatchedCount == 0 {
			return nil, err888Unavailable
		}
		wallet, err := d.RevoltCol("wallets").UpdateOne(sc, bson.M{
			"_id": uid, "kcoin": bson.M{"$gte": price},
			"$or": []bson.M{{"apple_refund_debt": bson.M{"$exists": false}}, {"apple_refund_debt": 0}},
		}, bson.M{"$inc": bson.M{"kcoin": -price}, "$set": bson.M{"updated_at": now.Unix()}})
		if err != nil {
			return nil, err
		}
		if wallet.MatchedCount == 0 {
			return nil, err888Insufficient
		}

		numbers := store.NewChannelNumbers(d.Mongo.Database(d.Cfg.AdminDB))
		// Preserve the original MongoDB error labels for transaction retries.
		if err := numbers.IssueInTransaction(sc, code, uid); err != nil {
			return nil, err
		}
		_, err = d.RevoltCol("wallet_transactions").InsertOne(sc, bson.M{
			"_id": storeOrderKey(uid, code) + ":888_purchase", "user_id": uid,
			"type": "store_purchase", "title": "购买频道靓号", "subtitle": "888 系列 · " + code,
			"amount_cents": 0, "coin_delta": -price, "status": "success",
			"created_at": float64(now.UnixMilli()) / 1000,
		})
		receipt := base
		receipt.CoinsSpent = price
		return receipt, err
	}, options.Transaction().SetWriteConcern(writeconcern.Majority()))
	if err != nil {
		return base, err
	}
	return result.(storePurchaseResult), nil
}

func (d Deps) Purchase888Number(c *gin.Context) {
	code := c.Param("code")
	var req struct {
		Price int64 `json:"price" binding:"required"`
	}
	if !public888Pattern.MatchString(code) || c.ShouldBindJSON(&req) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": "靓号或确认价格无效"})
		return
	}
	if !d.Store888Purchases {
		c.JSON(http.StatusServiceUnavailable, gin.H{"message": "888 系列暂未开放购买"})
		return
	}
	uid := d.viewerUID(c)
	if uid == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"message": "请先登录"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()
	receipt, err := d.buy888(ctx, uid, code, req.Price)
	switch {
	case err == nil:
		c.JSON(http.StatusOK, receipt)
	case errors.Is(err, err888Unavailable):
		c.JSON(http.StatusConflict, gin.H{"message": "该靓号已被占用"})
	case errors.Is(err, err888PriceChanged):
		c.JSON(http.StatusConflict, gin.H{"message": "售价已更新，请刷新后确认"})
	case errors.Is(err, err888Insufficient):
		c.JSON(http.StatusPaymentRequired, gin.H{"message": "空空币不足或余额暂不可用"})
	default:
		d.Log.Error("888 purchase confirmation failed", "error", err, "code", code)
		c.JSON(http.StatusServiceUnavailable, gin.H{"message": fmt.Sprintf("暂时无法确认 %s 的购买结果，请查看「我的靓号」或重试", code)})
	}
}
