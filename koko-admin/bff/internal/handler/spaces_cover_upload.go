package handler

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"koko-admin-bff/internal/delta"
	"koko-admin-bff/internal/middleware"
)

const maxSpaceCover = 7 << 20

type spaceCover struct {
	ID          string `bson:"id"`
	ContentType string `bson:"content_type"`
	Data        []byte `bson:"data"`
}

func spaceCoverPath(spaceID, id string) string {
	return "/api/v1/public/spaces/" + spaceID + "/cover/" + id
}

func (d Deps) PublishSpaceCover(c *gin.Context) {
	d.saveSpaceCover(c, true)
}

func (d Deps) SubmitSpaceCover(c *gin.Context) {
	d.saveSpaceCover(c, false)
}

func (d Deps) saveSpaceCover(c *gin.Context, publish bool) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()
	spaceID := c.Param("id")
	actor := c.GetString(middleware.CtxActorName)
	var space struct {
		Owner string `bson:"owner"`
	}
	if !publish {
		token := strings.TrimSpace(c.GetHeader("X-Session-Token"))
		if token == "" {
			c.JSON(http.StatusUnauthorized, gin.H{"message": "请先登录"})
			return
		}
		resp, err := delta.New(d.Cfg.DeltaBaseURL, token, "X-Session-Token").Forward(ctx, http.MethodGet, "/users/@me", "", nil, "")
		if err != nil || resp.StatusCode >= 500 {
			c.JSON(http.StatusBadGateway, gin.H{"message": "暂时无法验证登录"})
			return
		}
		var user struct {
			ID string `json:"_id"`
		}
		if resp.StatusCode != http.StatusOK || json.Unmarshal(resp.Body, &user) != nil || user.ID == "" {
			c.JSON(http.StatusUnauthorized, gin.H{"message": "请重新登录"})
			return
		}
		actor = user.ID
	}
	err := d.RevoltCol("servers").FindOne(ctx, bson.M{"_id": spaceID}, options.FindOne().SetProjection(bson.M{"owner": 1})).Decode(&space)
	if err != nil {
		d.writeBannerReadError(c, err)
		return
	}
	if !publish && actor != space.Owner {
		c.JSON(http.StatusForbidden, gin.H{"message": "只有空间所有者可以提交头图"})
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxSpaceCover+65536)
	file, header, err := c.Request.FormFile("file")
	if c.Request.MultipartForm != nil {
		defer c.Request.MultipartForm.RemoveAll()
	}
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": "请选择不超过 7 MB 的图片"})
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxSpaceCover+1))
	if err != nil || len(data) > maxSpaceCover {
		c.JSON(http.StatusBadRequest, gin.H{"message": "图片读取失败或超过 7 MB"})
		return
	}
	contentType := http.DetectContentType(data)
	if contentType != "image/png" && contentType != "image/jpeg" && contentType != "image/webp" {
		c.JSON(http.StatusBadRequest, gin.H{"message": "只支持 PNG、JPEG 和 WebP 图片"})
		return
	}
	var randomID [16]byte
	if _, err := rand.Read(randomID[:]); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "生成图片编号失败"})
		return
	}
	image := spaceCover{ID: hex.EncodeToString(randomID[:]), ContentType: contentType, Data: data}
	fields := bson.M{"published_cover": image}
	if !publish {
		fields = bson.M{"pending_cover": image, "attachment_id": image.ID, "filename": header.Filename,
			"status": bannerStatusPending, "note": "", "uploaded_at": time.Now().UTC(), "uploaded_by": actor,
			"reviewed_at": time.Time{}, "reviewed_by": "", "review_started_at": time.Time{}}
	}
	filter := bson.M{"_id": spaceID}
	if !publish {
		filter["status"] = bson.M{"$ne": bannerStatusReviewing}
	}
	_, err = d.AdminCol(spaceBannerCollection).UpdateOne(ctx, filter, bson.M{"$set": fields}, options.Update().SetUpsert(true))
	if mongo.IsDuplicateKeyError(err) {
		c.JSON(http.StatusConflict, gin.H{"message": "头图正在更新，请重试"})
		return
	}
	if err != nil {
		d.Log.Error("save space cover failed", "error", err, "space", spaceID)
		c.JSON(http.StatusInternalServerError, gin.H{"message": "保存头图失败"})
		return
	}
	c.Status(http.StatusNoContent)
}

func (d Deps) GetPendingSpaceCover(c *gin.Context) {
	d.serveSpaceCover(c, "pending_cover")
}

func (d Deps) GetPublishedSpaceCover(c *gin.Context) {
	d.serveSpaceCover(c, "published_cover")
}

func (d Deps) serveSpaceCover(c *gin.Context, field string) {
	spaceID := c.Param("id")
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	var doc struct {
		Pending   spaceCover `bson:"pending_cover"`
		Published spaceCover `bson:"published_cover"`
	}
	err := d.AdminCol(spaceBannerCollection).FindOne(ctx, bson.M{"_id": spaceID, field + ".id": c.Param("image")},
		options.FindOne().SetProjection(bson.M{field: 1})).Decode(&doc)
	if err == mongo.ErrNoDocuments {
		c.Status(http.StatusNotFound)
		return
	}
	if err != nil {
		c.Status(http.StatusInternalServerError)
		return
	}
	cover := doc.Published
	if field == "pending_cover" {
		cover = doc.Pending
	}
	c.Header("Cache-Control", "private, no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Data(http.StatusOK, cover.ContentType, cover.Data)
}

// GuardSpaceEdit is the public proxy for legacy space edits. It forwards the
// caller's session to Delta so Delta still enforces all space permissions.
func (d Deps) GuardSpaceEdit(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
	var patch map[string]json.RawMessage
	if c.ShouldBindJSON(&patch) != nil || patch == nil {
		c.JSON(http.StatusBadRequest, gin.H{"type": "InvalidOperation", "message": "空间设置格式无效"})
		return
	}
	for field, value := range patch {
		if strings.EqualFold(field, "banner") {
			c.JSON(http.StatusForbidden, gin.H{"type": "MissingPermission", "message": "空间头图须提交审核"})
			return
		}
		if strings.EqualFold(field, "remove") {
			var remove []string
			if json.Unmarshal(value, &remove) != nil {
				c.JSON(http.StatusBadRequest, gin.H{"type": "InvalidOperation", "message": "空间设置格式无效"})
				return
			}
			for _, item := range remove {
				if strings.EqualFold(item, "banner") {
					c.JSON(http.StatusForbidden, gin.H{"type": "MissingPermission", "message": "空间头图须由后台管理"})
					return
				}
			}
		}
	}
	payload, err := json.Marshal(patch)
	if err != nil {
		c.Status(http.StatusBadRequest)
		return
	}
	token := strings.TrimSpace(c.GetHeader("X-Session-Token"))
	if token == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"type": "InvalidSession"})
		return
	}
	spaceID := c.Param("id")
	if len(spaceID) != 26 || strings.IndexFunc(spaceID, func(r rune) bool {
		return !strings.ContainsRune("0123456789ABCDEFGHJKMNPQRSTVWXYZ", r)
	}) >= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"type": "InvalidOperation"})
		return
	}
	resp, err := delta.New(d.Cfg.DeltaBaseURL, token, "X-Session-Token").Forward(c.Request.Context(), http.MethodPatch, "/servers/"+spaceID, c.Request.URL.RawQuery, payload, "application/json")
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"type": "InternalError"})
		return
	}
	c.Data(resp.StatusCode, resp.ContentType, resp.Body)
}
