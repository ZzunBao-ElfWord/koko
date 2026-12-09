package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"

	"koko-admin-bff/internal/model"
	"koko-admin-bff/internal/store"
)

type channelNumberPermission struct {
	Allow int64 `bson:"a"`
	Deny  int64 `bson:"d"`
}

func (p channelNumberPermission) apply(bits int64) int64 {
	return (bits | p.Allow) &^ p.Deny
}

var channelNumberNativeInvite = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

var channelNumberReferenceID = regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{26}$`)

const (
	numberChannelManageAndView int64 = 1 | (1 << 20)
	numberChannelInviteOthers  int64 = 1 << 25
)

func (d Deps) hasNumberChannelPermissions(ctx context.Context, uid, channelID string, required int64, ownerOnly bool) (bool, error) {
	var channel struct {
		Server  string                             `bson:"server"`
		Type    string                             `bson:"channel_type"`
		Default channelNumberPermission            `bson:"default_permissions"`
		Roles   map[string]channelNumberPermission `bson:"role_permissions"`
	}
	if err := d.RevoltCol("channels").FindOne(ctx, bson.M{"_id": channelID}).Decode(&channel); err != nil {
		return false, err
	}
	if channel.Server == "" || (channel.Type != "TextChannel" && channel.Type != "VoiceChannel") {
		return false, nil
	}
	var server struct {
		Owner   string `bson:"owner"`
		Default int64  `bson:"default_permissions"`
		Roles   map[string]struct {
			Rank        int                     `bson:"rank"`
			Permissions channelNumberPermission `bson:"permissions"`
		} `bson:"roles"`
	}
	if err := d.RevoltCol("servers").FindOne(ctx, bson.M{"_id": channel.Server}).Decode(&server); err != nil {
		return false, err
	}
	if server.Owner == uid {
		return true, nil
	}
	if ownerOnly {
		return false, nil
	}
	var member struct {
		Roles   []string  `bson:"roles"`
		Timeout time.Time `bson:"timeout"`
	}
	if err := d.RevoltCol("server_members").FindOne(ctx, bson.M{
		"_id.server": channel.Server, "_id.user": uid,
	}).Decode(&member); err != nil {
		return false, err
	}
	if member.Timeout.After(time.Now()) {
		return false, nil
	}
	sort.SliceStable(member.Roles, func(i, j int) bool {
		return server.Roles[member.Roles[i]].Rank > server.Roles[member.Roles[j]].Rank
	})
	bits := server.Default
	for _, id := range member.Roles {
		if role, ok := server.Roles[id]; ok {
			bits = role.Permissions.apply(bits)
		}
	}
	bits = channel.Default.apply(bits)
	for _, id := range member.Roles {
		if _, ok := server.Roles[id]; ok {
			bits = channel.Roles[id].apply(bits)
		}
	}
	return bits&required == required, nil
}

func (d Deps) UpdateChannelNumberBinding(c *gin.Context) {
	uid := d.viewerUID(c)
	if uid == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"message": "请先登录"})
		return
	}

	var req struct {
		Action    string `json:"action"`
		ChannelID string `json:"channel_id"`
	}
	if c.ShouldBindJSON(&req) != nil || strings.TrimSpace(req.ChannelID) == "" ||
		(req.Action != "bind" && req.Action != "unbind") {
		c.JSON(http.StatusBadRequest, gin.H{"message": "请选择频道和有效操作"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 8*time.Second)
	defer cancel()
	var err error
	if req.Action == "bind" {
		allowed, permissionErr := d.hasNumberChannelPermissions(ctx, uid, req.ChannelID, numberChannelManageAndView, false)
		if permissionErr != nil && !errors.Is(permissionErr, mongo.ErrNoDocuments) {
			c.JSON(http.StatusServiceUnavailable, gin.H{"message": "暂时无法核对频道权限"})
			return
		}
		if !allowed {
			c.JSON(http.StatusForbidden, gin.H{"message": "没有该频道的管理权限"})
			return
		}
	}

	numbers := store.NewChannelNumbers(d.Mongo.Database(d.Cfg.AdminDB))
	number := c.Param("number")
	switch {
	case req.Action == "unbind":
		err = numbers.Unbind(ctx, number, uid, req.ChannelID)
	case !public888Pattern.MatchString(number):
		err = numbers.Bind(ctx, number, uid, req.ChannelID)
	default:
		var owned store.ChannelNumber
		err = d.AdminCol("channel_numbers").FindOne(ctx, bson.M{"_id": number, "owner_id": uid}).Decode(&owned)
		if errors.Is(err, mongo.ErrNoDocuments) {
			err = store.ErrChannelNumberConflict
		}
		if err != nil {
			break
		}
		if owned.ChannelID != "" && owned.ChannelID != req.ChannelID {
			err = store.ErrChannelNumberConflict
			break
		}
		if owned.ChannelID == req.ChannelID && owned.JoinInvite != "" {
			c.Status(http.StatusNoContent)
			return
		}
		if !channelNumberReferenceID.MatchString(req.ChannelID) {
			err = store.ErrInvalidChannelNumber
			break
		}
		token := strings.TrimSpace(c.GetHeader(d.Cfg.DeltaTokenHeader))
		invite, createErr := d.createNumberInvite(ctx, req.ChannelID, token)
		if errors.Is(createErr, errNumberInvitePermission) {
			c.JSON(http.StatusForbidden, gin.H{"message": "当前账号没有此频道的邀请权限，绑定未提交"})
			return
		}
		if createErr != nil {
			c.JSON(http.StatusBadGateway, gin.H{"message": "暂时无法创建频道邀请，绑定未提交，请稍后重试"})
			return
		}
		err = numbers.BindForJoining(ctx, number, uid, req.ChannelID, invite)
	}
	switch {
	case errors.Is(err, store.ErrInvalidChannelNumber):
		c.JSON(http.StatusBadRequest, gin.H{"message": "靓号格式不正确"})
	case errors.Is(err, store.ErrChannelNumberConflict):
		c.JSON(http.StatusConflict, gin.H{"message": "靓号不属于当前账号，或绑定状态已变更"})
	case err != nil:
		c.JSON(http.StatusServiceUnavailable, gin.H{"message": "暂时无法更新绑定"})
	default:
		c.Status(http.StatusNoContent)
	}
}

func (d Deps) TransferChannelNumber(c *gin.Context) {
	uid := d.viewerUID(c)
	if uid == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"message": "请先登录"})
		return
	}
	var req struct {
		RecipientID string `json:"recipient_id"`
	}
	if c.ShouldBindJSON(&req) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": "请输入有效的收件人用户 ID"})
		return
	}
	recipientID := strings.TrimSpace(req.RecipientID)
	if !channelNumberReferenceID.MatchString(recipientID) || recipientID == uid {
		c.JSON(http.StatusBadRequest, gin.H{"message": "请输入其他用户的有效 ID"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 8*time.Second)
	defer cancel()

	var recipient struct {
		Flags int32 `bson:"flags"`
	}
	err := d.RevoltCol("users").FindOne(ctx, bson.M{"_id": recipientID},
		options.FindOne().SetProjection(bson.M{"flags": 1})).Decode(&recipient)
	const unavailableFlags = model.FlagSuspended | model.FlagDeleted | model.FlagBanned
	if errors.Is(err, mongo.ErrNoDocuments) || (err == nil && recipient.Flags&unavailableFlags != 0) {
		c.JSON(http.StatusNotFound, gin.H{"message": "收件人不存在或暂时无法接收靓号"})
		return
	}
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"message": "暂时无法核对收件人"})
		return
	}
	err = d.RevoltCol("accounts").FindOne(ctx, bson.M{"_id": recipientID, "disabled": bson.M{"$ne": true}},
		options.FindOne().SetProjection(bson.M{"_id": 1})).Err()
	if errors.Is(err, mongo.ErrNoDocuments) {
		c.JSON(http.StatusNotFound, gin.H{"message": "收件人不存在或暂时无法接收靓号"})
		return
	}
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"message": "暂时无法核对收件人"})
		return
	}

	number := c.Param("number")
	numbers := store.NewChannelNumbers(d.Mongo.Database(d.Cfg.AdminDB))
	err = numbers.Transfer(ctx, number, uid, recipientID)
	switch {
	case err == nil:
		d.Log.Info("channel number transferred", "number", number, "from", uid, "to", recipientID)
		c.Status(http.StatusNoContent)
	case errors.Is(err, store.ErrInvalidChannelNumber):
		c.JSON(http.StatusBadRequest, gin.H{"message": "靓号格式不正确"})
	case errors.Is(err, store.ErrChannelNumberConflict):
		c.JSON(http.StatusConflict, gin.H{"message": "靓号归属或绑定状态已变更，请刷新后查看"})
	default:
		c.JSON(http.StatusServiceUnavailable, gin.H{"message": "暂时无法确认转赠结果，请刷新「我的靓号」"})
	}
}

// ListBoundChannelNumbers returns only the numbers visible in a channel.
func (d Deps) ListBoundChannelNumbers(c *gin.Context) {
	token := strings.TrimSpace(c.GetHeader(d.Cfg.DeltaTokenHeader))
	if token == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"message": "请先登录"})
		return
	}
	channelID := c.Param("channelID")
	if !channelNumberReferenceID.MatchString(channelID) {
		c.JSON(http.StatusNotFound, gin.H{"message": "频道不存在或不可查看"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 8*time.Second)
	defer cancel()
	// Delta evaluates channel visibility using the viewer's own session.
	resp, err := d.Delta.ForwardWithToken(ctx, http.MethodGet, "/channels/"+channelID, "", nil, "", token)
	if err != nil || resp.StatusCode >= 500 {
		c.JSON(http.StatusServiceUnavailable, gin.H{"message": "暂时无法核对频道权限"})
		return
	}
	if resp.StatusCode == http.StatusUnauthorized {
		c.JSON(http.StatusUnauthorized, gin.H{"message": "请先登录"})
		return
	}
	var channel struct {
		ID     string `json:"_id"`
		Server string `json:"server"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal(resp.Body, &channel) != nil ||
		channel.ID != channelID || channel.Server == "" {
		c.JSON(http.StatusNotFound, gin.H{"message": "频道不存在或不可查看"})
		return
	}
	cur, err := d.AdminCol("channel_numbers").Find(ctx, bson.M{"channel_id": channelID},
		options.Find().SetProjection(bson.M{"_id": 1}).SetSort(bson.D{{Key: "_id", Value: 1}}))
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"message": "暂时无法加载频道靓号"})
		return
	}
	defer cur.Close(ctx)
	var records []store.ChannelNumber
	if err := cur.All(ctx, &records); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"message": "暂时无法加载频道靓号"})
		return
	}
	numbers := make([]string, 0, len(records))
	for _, item := range records {
		numbers = append(numbers, item.Number)
	}
	c.JSON(http.StatusOK, gin.H{"numbers": numbers})
}

func (d Deps) ListOwnedChannelNumbers(c *gin.Context) {
	uid := d.viewerUID(c)
	if uid == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"message": "请先登录"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 8*time.Second)
	defer cancel()
	cur, err := d.AdminCol("channel_numbers").Find(ctx, bson.M{"owner_id": uid})
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"message": "暂时无法加载靓号"})
		return
	}
	defer cur.Close(ctx)
	items := []store.ChannelNumber{}
	if err := cur.All(ctx, &items); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"message": "暂时无法加载靓号"})
		return
	}
	token := strings.TrimSpace(c.GetHeader(d.Cfg.DeltaTokenHeader))
	for i := range items {
		item := &items[i]
		if ctx.Err() != nil {
			break
		}
		if public888Pattern.MatchString(item.Number) && item.ChannelID != "" && item.JoinInvite == "" {
			// A private channel may allow its owner to create invitations while
			// denying the service account. Use the owner's session when available.
			_ = d.repairNumberInvite(ctx, item, token)
		}
	}
	results := make([]gin.H, 0, len(items))
	for _, item := range items {
		results = append(results, gin.H{
			"number": item.Number, "channel_id": item.ChannelID,
			"join_enabled": item.JoinInvite != "",
		})
	}
	c.JSON(http.StatusOK, gin.H{"items": results})
}
