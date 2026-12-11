package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"

	"koko-admin-bff/internal/config"
)

func TestPremiumStoreShowsGiftedNumbersIndividually(t *testing.T) {
	uri := os.Getenv("KOKO_TEST_MONGO_URI")
	if uri == "" {
		t.Skip("requires a local MongoDB instance")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	client, err := mongo.Connect(ctx, options.Client().ApplyURI(uri))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Disconnect(context.Background())
	cfg := &config.Config{AdminDB: fmt.Sprintf("test_premium_%d", time.Now().UnixNano())}
	defer client.Database(cfg.AdminDB).Drop(context.Background())
	d := Deps{Mongo: client, Cfg: cfg}

	issued := bson.M{"token_id": "1", "tx_hash": "tx", "owner_address": "private"}
	now := time.Now()
	_, err = d.AdminCol("invite_codes").InsertMany(ctx, []interface{}{
		bson.M{"code": "1111", "status": "active", "allocation": "airdrop", "chain": issued, "created_at": now, "server_name": "官方空间", "server_id": "space"},
		bson.M{"code": "1566", "status": "used", "allocation": "airdrop", "chain": issued, "created_at": now.Add(time.Second), "server_name": "官方空间", "server_id": "space", "partner": bson.M{"name": "cash"}},
		bson.M{"code": "1103", "status": "active", "chain": issued, "created_at": now.Add(-time.Second)},
		bson.M{"code": "777", "status": "expired", "allocation": "airdrop", "chain": issued, "created_at": now.Add(-2 * time.Second), "server_id": "unlisted"},
		bson.M{"code": "8888888", "status": "active", "chain": issued},
		bson.M{"code": "456", "status": "revoked", "chain": issued},
		bson.M{"code": "567", "status": "active", "allocation": "sale", "chain": issued},
		bson.M{"code": "678", "status": "active", "allocation": "airdrop", "chain": bson.M{"token_id": "2"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = d.AdminCol("store_projects").InsertMany(ctx, []interface{}{
		storeProjectDoc{
			ID: "space", ServerID: "space", Listed: true, Name: "官方首发",
			CoverURL: "https://example.com/cover.png", Description: "官方靓号介绍",
		},
		storeProjectDoc{
			ID: "unlisted", ServerID: "unlisted", Listed: false,
			Name: "隐藏项目", Description: "该介绍不应返回",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.GET("/premium", d.ListPremiumStoreNumbers)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/premium", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var response struct {
		Items []map[string]string `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	var codes []string
	for _, item := range response.Items {
		codes = append(codes, item["code"])
		switch item["code"] {
		case "1111", "1566":
			if len(item) != 8 || item["project_name"] != "官方首发" ||
				item["project_cover_url"] != "https://example.com/cover.png" ||
				item["project_description"] != "官方靓号介绍" {
				t.Fatalf("expected shared project details: %v", item)
			}
		default:
			if len(item) != 5 {
				t.Fatalf("unexpected public fields: %v", item)
			}
		}
	}
	if !reflect.DeepEqual(codes, []string{"1566", "1111", "1103", "777"}) {
		t.Fatalf("unexpected catalog: %v", codes)
	}
	if response.Items[0]["space_name"] != "官方空间" || response.Items[0]["partner_name"] != "cash" {
		t.Fatalf("missing number details: %v", response.Items[0])
	}
}
