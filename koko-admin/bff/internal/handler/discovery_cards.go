package handler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"regexp"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

type discoveryCard struct {
	Title string `json:"title" bson:"title"`
	Description string `json:"description" bson:"description"`
	Image string `json:"image" bson:"image"`
	Icon string `json:"icon,omitempty" bson:"icon,omitempty"`
	ChannelID string `json:"channel_id,omitempty" bson:"channel_id,omitempty"`
	SpaceID string `json:"space_id,omitempty" bson:"space_id,omitempty"`
	ChannelName string `json:"channel_name,omitempty" bson:"channel_name,omitempty"`
	CreatorID string `json:"creator_id,omitempty" bson:"creator_id,omitempty"`
	CreatorName string `json:"creator_name,omitempty" bson:"-"`
	CreatorAvatar string `json:"creator_avatar,omitempty" bson:"-"`
}

type discoveryCards map[string]discoveryCard

var discoveryCardKey = regexp.MustCompile(`^((official|popular|ecosystem|other)-([0-9]|[0-9]{13}-[a-f0-9]{32})|ecosystem-cover)$`)
var discoveryImagePath = regexp.MustCompile(`^/api/v1/public/discovery/images/[a-f0-9]{64}$`)
var discoveryImageID = regexp.MustCompile(`^[a-f0-9]{64}$`)

const maxDiscoveryImage = 2 << 20

type discoveryImage struct {
	ContentType string `bson:"content_type"`
	Data []byte `bson:"data"`
}

func (d Deps) UploadDiscoveryImage(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxDiscoveryImage + 65536)
	file, _, err := c.Request.FormFile("file")
	if c.Request.MultipartForm != nil {
		defer c.Request.MultipartForm.RemoveAll()
	}
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": "请选择不超过 2 MB 的图片"})
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxDiscoveryImage + 1))
	if err != nil || len(data) > maxDiscoveryImage {
		c.JSON(http.StatusBadRequest, gin.H{"message": "图片读取失败或超过 2 MB"})
		return
	}
	contentType := http.DetectContentType(data)
	switch contentType {
	case "image/png", "image/jpeg", "image/webp":
	default:
		c.JSON(http.StatusBadRequest, gin.H{"message": "只支持 PNG、JPEG 和 WebP 图片"})
		return
	}
	digest := sha256.Sum256(data)
	id := hex.EncodeToString(digest[:])
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	_, err = d.AdminCol("discovery_images").UpdateOne(ctx, bson.M{"_id": id},
		bson.M{"$setOnInsert": discoveryImage{ContentType: contentType, Data: data}}, options.Update().SetUpsert(true))
	if err != nil && !mongo.IsDuplicateKeyError(err) {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "图片上传失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"image": "/api/v1/public/discovery/images/" + id})
}

func (d Deps) GetDiscoveryImage(c *gin.Context) {
	id := c.Param("id")
	if !discoveryImageID.MatchString(id) {
		c.Status(http.StatusNotFound)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	var image discoveryImage
	err := d.AdminCol("discovery_images").FindOne(ctx, bson.M{"_id": id}).Decode(&image)
	if err == mongo.ErrNoDocuments {
		c.Status(http.StatusNotFound)
		return
	}
	if err != nil {
		c.Status(http.StatusInternalServerError)
		return
	}
	c.Header("Cache-Control", "public, max-age=31536000, immutable")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Data(http.StatusOK, image.ContentType, image.Data)
}


func (d Deps) GetDiscoveryCards(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	var doc struct {
		Cards discoveryCards `bson:"cards"`
	}
	err := d.AdminCol("discovery_config").FindOne(ctx, bson.M{"_id": "cards"}).Decode(&doc)
	if err != nil && err != mongo.ErrNoDocuments {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal", "message": "读取发现页卡片失败"})
		return
	}
	if doc.Cards == nil {
		doc.Cards = discoveryCards{}
	}
	spaceIDs := make([]string, 0)
	for key, card := range doc.Cards {
		if strings.HasPrefix(key, "ecosystem-") && key != "ecosystem-cover" && card.SpaceID != "" {
			spaceIDs = append(spaceIDs, card.SpaceID)
		}
	}
	creatorIDs := make([]string, 0)
	owners := make(map[string]string)
	if len(spaceIDs) > 0 {
		cursor, err := d.RevoltCol("servers").Find(ctx, bson.M{"_id": bson.M{"$in": spaceIDs}},
			options.Find().SetProjection(bson.M{"owner": 1}))
		if err == nil {
			defer cursor.Close(ctx)
			for cursor.Next(ctx) {
				var space struct {
					ID string `bson:"_id"`
					Owner string `bson:"owner"`
				}
				if cursor.Decode(&space) == nil && space.Owner != "" {
					owners[space.ID] = space.Owner
					creatorIDs = append(creatorIDs, space.Owner)
				}
			}
		}
	}
	if len(creatorIDs) > 0 {
		cursor, err := d.RevoltCol("users").Find(ctx, bson.M{"_id": bson.M{"$in": creatorIDs}},
			options.Find().SetProjection(bson.M{"username": 1, "display_name": 1, "avatar._id": 1}))
		if err == nil {
			defer cursor.Close(ctx)
			creators := make(map[string]struct{ name, avatar string })
			for cursor.Next(ctx) {
				var user struct {
					ID string `bson:"_id"`
					Username string `bson:"username"`
					DisplayName string `bson:"display_name"`
					Avatar struct { ID string `bson:"_id"` } `bson:"avatar"`
				}
				if cursor.Decode(&user) == nil {
					name := user.DisplayName
					if name == "" {
						name = user.Username
					}
					creators[user.ID] = struct{ name, avatar string }{name, user.Avatar.ID}
				}
			}
			for key, card := range doc.Cards {
				if !strings.HasPrefix(key, "ecosystem-") || key == "ecosystem-cover" {
					continue
				}
				creator := creators[owners[card.SpaceID]]
				card.CreatorName, card.CreatorAvatar = creator.name, creator.avatar
				doc.Cards[key] = card
			}
		}
	}
	c.JSON(http.StatusOK, doc.Cards)
}

func (d Deps) UpdateDiscoveryCards(c *gin.Context) {
	var cards map[string]*discoveryCard
	if err := c.ShouldBindJSON(&cards); err != nil || len(cards) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "bad_request", "message": "卡片配置格式错误"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()
	fields := bson.M{}
	removed := bson.M{}
	for key, card := range cards {
		if !discoveryCardKey.MatchString(key) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "bad_request", "message": "未知的卡片位置"})
			return
		}
		if card == nil {
			if key == "ecosystem-cover" {
				c.JSON(http.StatusBadRequest, gin.H{"message": "区块横幅只能清空图片"})
				return
			}
			removed["cards."+key] = ""
			continue
		}
		card.Title = strings.TrimSpace(card.Title)
		card.Description = strings.TrimSpace(card.Description)
		image, valid := normalizeSpaceHeaderLink(card.Image)
		validImage := valid && (image == "" || strings.HasPrefix(image, "https://"))
		if discoveryImagePath.MatchString(card.Image) {
			image, validImage = card.Image, true
		}
		if !validImage ||
			utf8.RuneCountInString(card.Title) > 60 || utf8.RuneCountInString(card.Description) > 160 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "bad_request", "message": "图片格式无效，标题最多 60 字，简介最多 160 字"})
			return
		}
		card.Icon = strings.TrimSpace(card.Icon)
		if card.Icon != "" && !discoveryImagePath.MatchString(card.Icon) {
			c.JSON(http.StatusBadRequest, gin.H{"message": "请上传有效的卡片图标"})
			return
		}
		card.Image = image
		card.SpaceID = strings.TrimSpace(card.SpaceID)
		card.ChannelID, card.ChannelName, card.CreatorID = "", "", ""
		if card.SpaceID != "" {
			if key == "ecosystem-cover" {
				c.JSON(http.StatusBadRequest, gin.H{"message": "区块横幅不支持绑定空间"})
				return
			}
			err := d.RevoltCol("servers").FindOne(ctx, bson.M{"_id": card.SpaceID},
				options.FindOne().SetProjection(bson.M{"_id": 1})).Err()
			if err == mongo.ErrNoDocuments {
				c.JSON(http.StatusBadRequest, gin.H{"message": "跳转空间不存在"})
				return
			}
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"message": "无法验证跳转空间"})
				return
			}
		}
		fields["cards."+key] = card
	}
	update := bson.M{}
	if len(fields) > 0 {
		update["$set"] = fields
	}
	if len(removed) > 0 {
		update["$unset"] = removed
	}
	_, err := d.AdminCol("discovery_config").UpdateOne(ctx, bson.M{"_id": "cards"},
		update, options.Update().SetUpsert(len(fields) > 0))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal", "message": "保存发现页卡片失败"})
		return
	}
	d.GetDiscoveryCards(c)
}
