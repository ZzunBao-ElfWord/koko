package handler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"

	"koko-admin-bff/internal/config"
)

func Test888Catalog(t *testing.T) {
	if len(ordered888) != 10000 || len(featured888) != 1599 {
		t.Fatal("unexpected pool size")
	}
	for _, code := range []string{"8880520", "8880521"} {
		if price888(code) != 2980 {
			t.Fatalf("expected featured price for %s", code)
		}
	}
	if price888("8880247") != 1980 {
		t.Fatal("ordinary number did not receive the standard price")
	}
}

func Test888Settlement(t *testing.T) {
	uri := os.Getenv("KOKO_TEST_MONGO_URI")
	if uri == "" {
		t.Skip("requires a local MongoDB replica set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	client, err := mongo.Connect(ctx, options.Client().ApplyURI(uri))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Disconnect(context.Background())
	suffix := time.Now().Format("150405.000000000")
	cfg := &config.Config{AdminDB: "test888_admin_" + suffix[:6] + suffix[7:], RevoltDB: "test888_wallet_" + suffix[:6] + suffix[7:]}
	d := Deps{Mongo: client, Cfg: cfg}
	defer client.Database(cfg.AdminDB).Drop(context.Background())
	defer client.Database(cfg.RevoltDB).Drop(context.Background())
	if err := d.Seed888Inventory(ctx); err != nil {
		t.Fatal(err)
	}
	items, _, _, err := d.list888Inventory(ctx, "0520", 0, true)
	if err != nil || len(items) == 0 || items[0].Code != "8880520" {
		t.Fatalf("missing exact result: %v (%v)", items, err)
	}
	for _, uid := range []string{"buyer", "rival"} {
		if _, err := d.RevoltCol("wallets").InsertOne(ctx, bson.M{"_id": uid, "kcoin": 6000}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.buy888(ctx, "buyer", "8880520", 1980); !errors.Is(err, err888PriceChanged) {
		t.Fatalf("unexpected price mismatch response: %v", err)
	}
	type attempt struct {
		result storePurchaseResult
		err    error
	}
	attempts := make(chan attempt, 2)
	for i := 0; i < 2; i++ {
		go func() {
			receipt, err := d.buy888(ctx, "buyer", "8880520", 2980)
			attempts <- attempt{receipt, err}
		}()
	}
	var spent int64
	for i := 0; i < 2; i++ {
		got := <-attempts
		if got.err != nil || (got.result.CoinsSpent == 0 && !got.result.AlreadyOwn) {
			t.Fatalf("unexpected receipt: %+v", got)
		}
		spent += got.result.CoinsSpent
	}
	if spent != 2980 {
		t.Fatalf("duplicate requests spent %d", spent)
	}
	if _, err := d.buy888(ctx, "rival", "8880520", 2980); !errors.Is(err, err888Unavailable) {
		t.Fatalf("unexpected rival purchase response: %v", err)
	}
	if _, err := d.buy888(ctx, "buyer", "8880247", 1980); err != nil {
		t.Fatal(err)
	}
	if _, err := d.buy888(ctx, "buyer", "8880521", 2980); !errors.Is(err, err888Insufficient) {
		t.Fatalf("unexpected insufficient funds response: %v", err)
	}
	if err := d.Seed888Inventory(ctx); err != nil {
		t.Fatal(err)
	}
	items, _, _, err = d.list888Inventory(ctx, "8880520", 0, false)
	if err != nil || len(items) != 0 {
		t.Fatalf("sold number returned after seeding: %v (%v)", items, err)
	}
	items, _, _, err = d.list888Inventory(ctx, "0520", 0, true)
	if err != nil || len(items) == 0 || items[0].Code != "8880520" || !items[0].Sold {
		t.Fatalf("sold number did not retain its search position after seeding: %v (%v)", items, err)
	}
	items, _, _, err = d.list888Inventory(ctx, "8880521", 0, true)
	if err != nil || len(items) != 1 || items[0].Sold {
		t.Fatalf("insufficient funds removed available number: %v (%v)", items, err)
	}
	router := gin.New()
	router.PATCH("/store-888/:code/price", d.Update888Price)
	for _, change := range []struct {
		code string
		body string
		want int
	}{
		{"8880521", `{"price":3400,"expected_price":2980}`, http.StatusOK},
		{"8880521", `{"price":3500,"expected_price":2980}`, http.StatusConflict},
		{"8880520", `{"price":3500,"expected_price":2980}`, http.StatusConflict},
		{"8880521", `{"price":0,"expected_price":3400}`, http.StatusBadRequest},
		{"8880521", `{"price":123.45,"expected_price":3400}`, http.StatusBadRequest},
	} {
		request := httptest.NewRequest(http.MethodPatch, "/store-888/"+change.code+"/price", strings.NewReader(change.body))
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		if response.Code != change.want {
			t.Fatalf("change price for %s: got %d, want %d (%s)", change.code, response.Code, change.want, response.Body)
		}
	}
	if err := d.Seed888Inventory(ctx); err != nil {
		t.Fatal(err)
	}
	items, _, _, err = d.list888Inventory(ctx, "8880521", 0, false)
	if err != nil || len(items) != 1 || items[0].Price != 3400 {
		t.Fatalf("updated price missing from public catalog: %v (%v)", items, err)
	}
	if _, err := d.buy888(ctx, "rival", "8880521", 2980); !errors.Is(err, err888PriceChanged) {
		t.Fatalf("purchase accepted stale price: %v", err)
	}

	for _, check := range []struct {
		col    *mongo.Collection
		filter bson.M
		want   int64
	}{
		{d.AdminCol("channel_numbers"), bson.M{"owner_id": "buyer", "_id": bson.M{"$in": []string{"8880520", "8880247"}}}, 2},
		{d.AdminCol("channel_numbers"), bson.M{}, 2},
		{d.RevoltCol("wallet_transactions"), bson.M{"user_id": "buyer"}, 2},
		{d.RevoltCol("wallets"), bson.M{"_id": "buyer", "kcoin": 1040}, 1},
		{d.RevoltCol("wallets"), bson.M{"_id": "rival", "kcoin": 6000}, 1},
	} {
		count, err := check.col.CountDocuments(ctx, check.filter)
		if err != nil || count != check.want {
			t.Fatalf("%s %v: got %d, want %d (%v)", check.col.Name(), check.filter, count, check.want, err)
		}
	}
}
