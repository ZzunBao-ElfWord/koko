package handler

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"

	"koko-admin-bff/internal/store"
)

type channelNumberPermission struct {
	Allow int64 `bson:"a"`
	Deny  int64 `bson:"d"`
}

func (p channelNumberPermission) apply(bits int64) int64 {
	return (bits | p.Allow) &^ p.Deny
}

func (d Deps) canManageNumberChannel(ctx context.Context, uid, channelID string) (bool, error) {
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
	bits := channel.Default.apply(server.Default)
	for _, id := range member.Roles {
		if role, ok := server.Roles[id]; ok {
			bits = role.Permissions.apply(bits)
		}
	}
	for _, id := range member.Roles {
		if _, ok := server.Roles[id]; ok {
			bits = channel.Roles[id].apply(bits)
		}
	}
	const required = 1 | (1 << 20) // ManageChannel and ViewChannel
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
	allowed, err := d.canManageNumberChannel(ctx, uid, req.ChannelID)
	if err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
		c.JSON(http.StatusServiceUnavailable, gin.H{"message": "暂时无法核对频道权限"})
		return
	}
	if !allowed {
		c.JSON(http.StatusForbidden, gin.H{"message": "没有该频道的管理权限"})
		return
	}

	numbers := store.NewChannelNumbers(d.Mongo.Database(d.Cfg.AdminDB))
	number := c.Param("number")
	if req.Action == "bind" {
		err = numbers.Bind(ctx, number, uid, req.ChannelID)
	} else {
		err = numbers.Unbind(ctx, number, uid, req.ChannelID)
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
