package handler

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func filterAndSortSpaceNumbers(docs []inviteCodeDoc, nowMS int64) []string {
	active := make([]inviteCodeDoc, 0, len(docs))
	for _, doc := range docs {
		code := strings.TrimSpace(doc.Code)
		if code == "" || doc.Status != "active" {
			continue
		}
		if doc.ExpiresAtMS > 0 && doc.ExpiresAtMS <= nowMS {
			continue
		}
		if doc.MaxUses > 0 && doc.UsedCount >= doc.MaxUses {
			continue
		}
		doc.Code = code
		active = append(active, doc)
	}

	sort.SliceStable(active, func(i, j int) bool {
		if len(active[i].Code) != len(active[j].Code) {
			return len(active[i].Code) < len(active[j].Code)
		}
		ai := inviteAllocationOf(active[i]) == inviteAllocationAirdrop
		aj := inviteAllocationOf(active[j]) == inviteAllocationAirdrop
		if ai != aj {
			return ai
		}
		if !active[i].CreatedAt.Equal(active[j].CreatedAt) {
			return active[i].CreatedAt.Before(active[j].CreatedAt)
		}
		return active[i].Code < active[j].Code
	})

	numbers := make([]string, 0, len(active))
	seen := make(map[string]struct{}, len(active))
	for _, doc := range active {
		if _, ok := seen[doc.Code]; ok {
			continue
		}
		seen[doc.Code] = struct{}{}
		numbers = append(numbers, doc.Code)
	}
	return numbers
}

// GetPublicSpaceNumbers GET /api/v1/public/spaces/:id/numbers
// 公开返回指定空间当前有效的靓号列表（短号/超级靓号优先）；无靓号返回空数组。
func (d Deps) GetPublicSpaceNumbers(c *gin.Context) {
	c.Header("Access-Control-Allow-Origin", "*")
	c.Header("Cache-Control", "public, max-age=60")

	spaceID := strings.TrimSpace(c.Param("id"))
	if spaceID == "" {
		c.JSON(http.StatusOK, gin.H{"numbers": []string{}})
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 8*time.Second)
	defer cancel()

	cur, err := d.AdminCol("invite_codes").Find(ctx, bson.M{
		"server_id": spaceID,
		"status":    "active",
	}, options.Find().SetProjection(bson.M{
		"code":          1,
		"status":        1,
		"allocation":    1,
		"max_uses":      1,
		"used_count":    1,
		"expires_at_ms": 1,
		"created_at":    1,
	}))
	if err != nil {
		d.Log.Error("public load space numbers failed", "error", err, "space", spaceID)
		c.JSON(http.StatusServiceUnavailable, gin.H{"message": "暂时无法加载空间靓号"})
		return
	}
	defer cur.Close(ctx)

	var docs []inviteCodeDoc
	if err := cur.All(ctx, &docs); err != nil {
		d.Log.Error("public decode space numbers failed", "error", err, "space", spaceID)
		c.JSON(http.StatusServiceUnavailable, gin.H{"message": "暂时无法加载空间靓号"})
		return
	}

	numbers := filterAndSortSpaceNumbers(docs, time.Now().UnixMilli())
	c.JSON(http.StatusOK, gin.H{"numbers": numbers})
}
