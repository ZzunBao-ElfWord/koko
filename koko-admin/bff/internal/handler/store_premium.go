package handler

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/options"
)

type premiumStoreNumber struct {
	Code               string `json:"code"`
	SpaceName          string `json:"space_name"`
	PartnerName        string `json:"partner_name"`
	Title              string `json:"title"`
	CoverURL           string `json:"cover_url"`
	ProjectName        string `json:"project_name,omitempty"`
	ProjectCoverURL    string `json:"project_cover_url,omitempty"`
	ProjectDescription string `json:"project_description,omitempty"`
}

// ListPremiumStoreNumbers displays gifted numbers independently of space storefronts.
func (d Deps) ListPremiumStoreNumbers(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()

	cur, err := d.AdminCol("invite_codes").Find(ctx, bson.M{
		"code":   bson.M{"$regex": "^[1-9][0-9]{2,3}$"},
		"status": bson.M{"$in": []string{"active", "used", "expired"}},
	}, options.Find().SetSort(bson.D{{Key: "created_at", Value: -1}, {Key: "code", Value: 1}}))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "查询超级靓号失败"})
		return
	}
	defer cur.Close(ctx)

	var docs []inviteCodeDoc
	if err := cur.All(ctx, &docs); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "解析超级靓号失败"})
		return
	}
	projects, err := d.loadStoreProjects(ctx)
	if err != nil {
		d.Log.Error("load premium store projects failed", "error", err)
	}

	items := make([]premiumStoreNumber, 0, len(docs))
	for _, doc := range docs {
		if inviteAllocationOf(doc) != inviteAllocationAirdrop || strings.TrimSpace(doc.Chain.TokenID) == "" ||
			(strings.TrimSpace(doc.Chain.TxHash) == "" && strings.TrimSpace(doc.Chain.OwnerAddress) == "") {
			continue
		}
		item := premiumStoreNumber{
			Code: doc.Code, SpaceName: doc.ServerName, PartnerName: doc.Partner.Name,
			Title: doc.Display.Title, CoverURL: doc.Display.CoverURL,
		}
		if project, ok := projects[doc.ServerID]; ok && project.Listed {
			item.ProjectName = project.Name
			item.ProjectCoverURL = project.CoverURL
			item.ProjectDescription = project.Description
		}
		items = append(items, item)
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}
