package handler

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"

	"koko-admin-bff/internal/config"
	"koko-admin-bff/internal/delta"
	"koko-admin-bff/internal/store"
)

func TestChannelNumberBinding(t *testing.T) {
	uri := os.Getenv("KOKO_TEST_MONGO_URI")
	if uri == "" {
		t.Skip("requires a local MongoDB instance")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	client, err := mongo.Connect(ctx, options.Client().ApplyURI(uri))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Disconnect(context.Background())
	dbName := "test_channel_numbers_" + time.Now().Format("150405000000000")
	db := client.Database(dbName)
	defer db.Drop(context.Background())

	const channelID = "0123456789ABCDEFGHJKMNPQRS"
	const tokenHeader = "X-Session-Token"
	const number = "8880520"
	const recipient = "0123456789ABCDEFGHJKMNPQRT"
	const disabled = "0123456789ABCDEFGHJKMNPQRV"
	var denyServiceInvite atomic.Bool
	deltaServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := r.Header.Get(tokenHeader)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/users/@me":
			_ = json.NewEncoder(w).Encode(map[string]string{"_id": token})
		case r.URL.Path == "/channels/"+channelID+"/invites" && (token == "owner" || (token == "service" && !denyServiceInvite.Load())) && r.Method == http.MethodPost:
			_ = json.NewEncoder(w).Encode(map[string]string{"_id": "hidden-native-code"})
		case r.URL.Path == "/invites/hidden-native-code" && token == "outsider" && r.Method == http.MethodPost:
			_ = json.NewEncoder(w).Encode(map[string]string{"type": "Server"})
		case r.URL.Path == "/channels/"+channelID && token != "outsider":
			_ = json.NewEncoder(w).Encode(map[string]string{"_id": channelID, "server": "server"})
		default:
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	defer deltaServer.Close()

	d := Deps{
		Mongo: client,
		Log:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		Cfg:   &config.Config{AdminDB: dbName, RevoltDB: dbName, DeltaTokenHeader: tokenHeader},
		Delta: delta.New(deltaServer.URL, "service", tokenHeader),
	}
	for col, doc := range map[string]bson.M{
		"channels":       {"_id": channelID, "channel_type": "TextChannel", "server": "server"},
		"servers":        {"_id": "server", "owner": "owner", "name": "测试空间", "default_permissions": int64(1 << 20)},
		"server_members": {"_id": bson.M{"server": "server", "user": "viewer"}},
	} {
		if _, err := db.Collection(col).InsertOne(ctx, doc); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.RevoltCol("users").InsertMany(ctx, []interface{}{
		bson.M{"_id": recipient}, bson.M{"_id": disabled},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.RevoltCol("accounts").InsertMany(ctx, []interface{}{
		bson.M{"_id": recipient}, bson.M{"_id": disabled, "disabled": true},
	}); err != nil {
		t.Fatal(err)
	}
	numbers := store.NewChannelNumbers(db)
	if err := numbers.Issue(ctx, number, "owner"); err != nil {
		t.Fatal(err)
	}
	if err := numbers.Issue(ctx, "8880521", "viewer"); err != nil {
		t.Fatal(err)
	}

	router := gin.New()
	router.PATCH("/numbers/:number", d.UpdateChannelNumberBinding)
	router.POST("/numbers/:number/transfer", d.TransferChannelNumber)
	router.GET("/channel/:channelID", d.ListBoundChannelNumbers)
	router.GET("/resolve", d.ResolveInviteCode)
	router.GET("/mine", d.ListOwnedChannelNumbers)
	router.POST("/join/:code", d.JoinInviteCode)
	request := func(method, path, user, body string, wantStatus int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(tokenHeader, user)
		resp := httptest.NewRecorder()
		router.ServeHTTP(resp, req)
		if resp.Code != wantStatus {
			t.Fatalf("%s %s for %s got %d, want %d: %s", method, path, user, resp.Code, wantStatus, resp.Body)
		}
		return resp
	}
	bind := `{"action":"bind","channel_id":"` + channelID + `"}`
	request(http.MethodPatch, "/numbers/8880521", "viewer", bind, http.StatusForbidden)
	request(http.MethodPatch, "/numbers/8880521", "owner", bind, http.StatusConflict)
	request(http.MethodPatch, "/numbers/"+number, "owner", bind, http.StatusNoContent)
	giftPath := "/numbers/" + number + "/transfer"
	gift := `{"recipient_id":"` + recipient + `"}`
	request(http.MethodPost, giftPath, "", gift, http.StatusUnauthorized)
	request(http.MethodPost, giftPath, "owner", gift, http.StatusConflict)

	request(http.MethodGet, "/channel/"+channelID, "", "", http.StatusUnauthorized)
	request(http.MethodGet, "/channel/"+channelID, "outsider", "", http.StatusNotFound)
	visible := request(http.MethodGet, "/channel/"+channelID, "viewer", "", http.StatusOK)
	if visible.Body.String() != `{"numbers":["8880520"]}` {
		t.Fatalf("unexpected binding view: %s", visible.Body)
	}

	preview := request(http.MethodGet, "/resolve?code="+number, "outsider", "", http.StatusOK)
	if !strings.Contains(preview.Body.String(), `"kind":"channel_number"`) ||
		strings.Contains(preview.Body.String(), "hidden-native-code") {
		t.Fatalf("unexpected public preview: %s", preview.Body)
	}
	joined := request(http.MethodPost, "/join/"+number, "outsider", "{}", http.StatusOK)
	if !strings.Contains(joined.Body.String(), `"server_id":"server"`) {
		t.Fatalf("unexpected join response: %s", joined.Body)
	}
	unbind := `{"action":"unbind","channel_id":"` + channelID + `"}`
	request(http.MethodPatch, "/numbers/"+number, "owner", unbind, http.StatusNoContent)
	request(http.MethodPost, "/join/"+number, "outsider", "{}", http.StatusConflict)
	if err := numbers.Bind(ctx, number, "owner", channelID); err != nil {
		t.Fatal(err)
	}
	request(http.MethodGet, "/resolve?code="+number, "outsider", "", http.StatusOK)
	request(http.MethodPost, "/join/"+number, "outsider", "{}", http.StatusOK)

	request(http.MethodPatch, "/numbers/"+number, "owner", unbind, http.StatusNoContent)
	if err := numbers.Bind(ctx, number, "owner", channelID); err != nil {
		t.Fatal(err)
	}
	denyServiceInvite.Store(true)
	request(http.MethodGet, "/resolve?code="+number, "outsider", "", http.StatusConflict)
	list := request(http.MethodGet, "/mine", "owner", "", http.StatusOK)
	if !strings.Contains(list.Body.String(), `"join_enabled":true`) ||
		strings.Contains(list.Body.String(), "hidden-native-code") {
		t.Fatalf("expected auto-repaired binding without exposing native invite: %s", list.Body)
	}
	request(http.MethodPost, "/join/"+number, "outsider", "{}", http.StatusOK)

	if _, err := db.Collection("servers").UpdateOne(ctx, bson.M{"_id": "server"},
		bson.M{"$set": bson.M{"owner": "another-owner"}}); err != nil {
		t.Fatal(err)
	}
	request(http.MethodPatch, "/numbers/"+number, "viewer", unbind, http.StatusConflict)
	request(http.MethodPatch, "/numbers/"+number, "owner", unbind, http.StatusNoContent)
	visible = request(http.MethodGet, "/channel/"+channelID, "viewer", "", http.StatusOK)
	if visible.Body.String() != `{"numbers":[]}` {
		t.Fatalf("expected no numbers after unbinding: %s", visible.Body)
	}
	request(http.MethodPost, "/join/"+number, "outsider", "{}", http.StatusConflict)
	owned, err := db.Collection("channel_numbers").CountDocuments(ctx, bson.M{"_id": number, "owner_id": "owner"})
	if err != nil || owned != 1 {
		t.Fatalf("expected unchanged ownership after unbinding, got %d (%v)", owned, err)
	}
	request(http.MethodPost, giftPath, "viewer", gift, http.StatusConflict)
	request(http.MethodPost, giftPath, "owner", `{"recipient_id":"`+disabled+`"}`, http.StatusNotFound)
	request(http.MethodPost, giftPath, "owner", gift, http.StatusNoContent)
	request(http.MethodPost, giftPath, "owner", gift, http.StatusConflict)
	request(http.MethodPost, giftPath, recipient, gift, http.StatusBadRequest)
	giverList := request(http.MethodGet, "/mine", "owner", "", http.StatusOK)
	recipientList := request(http.MethodGet, "/mine", recipient, "", http.StatusOK)
	if strings.Contains(giverList.Body.String(), number) ||
		!strings.Contains(recipientList.Body.String(), number) {
		t.Fatalf("unexpected transfer lists: giver %s, recipient %s", giverList.Body, recipientList.Body)
	}
	request(http.MethodPost, "/join/"+number, "outsider", "{}", http.StatusConflict)

}
