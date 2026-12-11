package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"

	"koko-admin-bff/internal/delta"
	"koko-admin-bff/internal/store"
)

var errNumberInvitePermission = errors.New("channel invitation is not allowed")

func (d Deps) createNumberInvite(ctx context.Context, channelID, token string) (string, error) {
	if !channelNumberReferenceID.MatchString(channelID) {
		return "", store.ErrInvalidChannelNumber
	}
	path := "/channels/" + channelID + "/invites"
	var resp *delta.Response
	var err error
	if token == "" {
		resp, err = d.Delta.Forward(ctx, http.MethodPost, path, "", []byte("{}"), "application/json")
	} else {
		resp, err = d.Delta.ForwardWithToken(ctx, http.MethodPost, path, "", []byte("{}"), "application/json", token)
	}
	if err != nil {
		return "", err
	}
	if resp.StatusCode >= 500 {
		return "", errors.New("channel invitation service failed")
	}
	var native struct {
		Code string `json:"_id"`
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 ||
		json.Unmarshal(resp.Body, &native) != nil || !channelNumberNativeInvite.MatchString(native.Code) {
		return "", errNumberInvitePermission
	}
	return native.Code, nil
}

func (d Deps) repairNumberInvite(ctx context.Context, number *store.ChannelNumber, token string) error {
	allowed, err := d.hasNumberChannelPermissions(ctx, number.OwnerID, number.ChannelID,
		numberChannelManageAndView|numberChannelInviteOthers, token == "")
	if err != nil {
		return err
	}
	if !allowed {
		return errNumberInvitePermission
	}
	invite, err := d.createNumberInvite(ctx, number.ChannelID, token)
	if err != nil {
		return err
	}
	numbers := store.NewChannelNumbers(d.Mongo.Database(d.Cfg.AdminDB))
	err = numbers.BindForJoining(ctx, number.Number, number.OwnerID, number.ChannelID, invite)
	if errors.Is(err, store.ErrChannelNumberConflict) {
		// A concurrent request may already have repaired the same binding.
		return d.AdminCol("channel_numbers").FindOne(ctx, bson.M{
			"_id": number.Number, "owner_id": number.OwnerID, "channel_id": number.ChannelID,
			"join_invite": bson.M{"$regex": channelNumberNativeInvite.String()},
		}).Decode(number)
	}
	if err == nil {
		number.JoinInvite = invite
	}
	return err
}

// useChannelNumberInvite keeps the native invite code server-side and joins
// through Delta as the requesting user, with Delta enforcing invitation rules.
func (d Deps) useChannelNumberInvite(c *gin.Context, ctx context.Context, code, joinToken string) {
	if joinToken == "" && d.viewerUID(c) == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"message": "请先登录"})
		return
	}
	var number store.ChannelNumber
	err := d.AdminCol("channel_numbers").FindOne(ctx, bson.M{"_id": code}).Decode(&number)
	switch {
	case errors.Is(err, mongo.ErrNoDocuments):
		c.JSON(http.StatusNotFound, gin.H{"message": "该靓号暂未开放加入"})
		return
	case err != nil:
		c.JSON(http.StatusServiceUnavailable, gin.H{"message": "暂时无法查找靓号"})
		return
	case number.ChannelID == "":
		c.JSON(http.StatusConflict, gin.H{"message": "该靓号暂未绑定可加入的频道，请联系靓号持有人"})
		return
	}

	if !channelNumberNativeInvite.MatchString(number.JoinInvite) {
		if joinToken != "" && d.viewerUID(c) == "" {
			c.JSON(http.StatusUnauthorized, gin.H{"message": "请先登录"})
			return
		}
		if err := d.repairNumberInvite(ctx, &number, ""); err != nil {
			c.JSON(http.StatusConflict, gin.H{"message": "频道邀请暂不可用，请联系靓号持有人"})
			return
		}
	}

	var channel struct {
		ServerID string `bson:"server"`
	}
	err = d.RevoltCol("channels").FindOne(ctx, bson.M{
		"_id": number.ChannelID, "channel_type": bson.M{"$in": []string{"TextChannel", "VoiceChannel"}},
	}).Decode(&channel)
	if errors.Is(err, mongo.ErrNoDocuments) || (err == nil && channel.ServerID == "") {
		c.JSON(http.StatusGone, gin.H{"message": "靓号绑定的频道已失效"})
		return
	}
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"message": "暂时无法查找频道"})
		return
	}

	if joinToken == "" {
		var server struct {
			Name string `bson:"name"`
		}
		err := d.RevoltCol("servers").FindOne(ctx, bson.M{"_id": channel.ServerID}).Decode(&server)
		if errors.Is(err, mongo.ErrNoDocuments) {
			c.JSON(http.StatusGone, gin.H{"message": "靓号绑定的空间已失效"})
			return
		}
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"message": "暂时无法查找空间"})
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"code": code, "title": "通过频道靓号 " + code + " 加入空间",
			"server_name": server.Name, "kind": "channel_number",
		})
		return
	}

	resp, err := d.Delta.ForwardWithToken(ctx, http.MethodPost, "/invites/"+number.JoinInvite,
		"", []byte("{}"), "application/json", joinToken)
	switch {
	case err != nil || resp.StatusCode >= 500:
		c.JSON(http.StatusBadGateway, gin.H{"message": "加入空间失败，请稍后重试"})
	case resp.StatusCode == http.StatusUnauthorized:
		c.JSON(http.StatusUnauthorized, gin.H{"message": "请先登录"})
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		c.JSON(http.StatusGone, gin.H{"message": "该靓号的空间邀请已失效，请联系持有人重新绑定"})
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		c.JSON(resp.StatusCode, gin.H{"message": "空间未允许本次加入，请联系空间管理者"})
	default:
		c.JSON(http.StatusOK, gin.H{"ok": true, "server_id": channel.ServerID, "channel_id": number.ChannelID})
	}
}
