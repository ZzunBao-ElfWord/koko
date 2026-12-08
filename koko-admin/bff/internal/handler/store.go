package handler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"koko-admin-bff/internal/middleware"
)

// 商店 = 空间靓号项目商店。
// 一个「项目」= 一个空间（靓号 ID 空间），项目底下挂该空间创建的全部靓号 ID 凭证；
// 凭证按获取方式分为「空投」（直接发给主播）与「售卖」（用空空币购买）。
// 对外不出现 NFT / 区块链 / 铸造 等字样。

const (
	inviteAllocationAirdrop = "airdrop" // 空投给主播
	inviteAllocationSale    = "sale"    // 上架售卖

	storeHotLimit    = 6
	storeLatestLimit = 6
	storeShelfLimit  = 12
	// 购买占位有效期：超过该时长仍未完成，允许其他用户重新认领，避免进程中断把靓号永久锁死。
	storeClaimTTL = 180 * time.Second
)

var inviteAllocationNames = map[string]string{
	inviteAllocationAirdrop: "空投",
	inviteAllocationSale:    "售卖",
}

func normalizeInviteAllocation(raw string) string {
	if strings.TrimSpace(raw) == inviteAllocationSale {
		return inviteAllocationSale
	}
	return inviteAllocationAirdrop
}

func inviteAllocationOf(doc inviteCodeDoc) string {
	return normalizeInviteAllocation(doc.Allocation)
}

// ---------- 项目配置 ----------

// storeProjectDoc 空间级商店配置，_id 即 server_id（一个空间只出现一次）。
type storeProjectDoc struct {
	ID          string    `bson:"_id" json:"id"`
	ServerID    string    `bson:"server_id" json:"server_id"`
	PID         string    `bson:"pid" json:"pid"` // 对外不透明项目 ID
	Name        string    `bson:"name" json:"name"`
	Description string    `bson:"description" json:"description"`
	CoverURL    string    `bson:"cover_url" json:"cover_url"`
	Category    string    `bson:"category" json:"category"`
	Listed      bool      `bson:"listed" json:"listed"`
	Sort        int64     `bson:"sort" json:"sort"`
	CreatedAt   time.Time `bson:"created_at" json:"created_at"`
	UpdatedAt   time.Time `bson:"updated_at" json:"updated_at"`
}

// publicProjectID 对外项目 ID：由空间 ID 派生但不可反解，避免泄漏内部空间 ID。
func publicProjectID(serverID string) string {
	sum := sha256.Sum256([]byte("koko-store-project:" + serverID))
	return hex.EncodeToString(sum[:])[:16]
}

// ---------- 对外视图 ----------

type storeItemView struct {
	Code           string `json:"code"`
	Title          string `json:"title"`
	PartnerName    string `json:"partner_name"`
	CoverURL       string `json:"cover_url"`
	Allocation     string `json:"allocation"`
	AllocationName string `json:"allocation_name"`
	PriceCents     int64  `json:"price_cents"`
	Sold           bool   `json:"sold"`
	Mine           bool   `json:"mine"`
	Available      bool   `json:"available"` // 可购买
	Status         string `json:"status"`
	ExpiresAtMS    int64  `json:"expires_at_ms"`
	UsedCount      int64  `json:"used_count"`
	MaxUses        int64  `json:"max_uses"`
}

type storeProjectView struct {
	ID             string          `json:"id"`
	Name           string          `json:"name"`
	Description    string          `json:"description"`
	CoverURL       string          `json:"cover_url"`
	Category       string          `json:"category"`
	CategoryName   string          `json:"category_name"`
	Configured     bool            `json:"configured"`
	ItemCount      int             `json:"item_count"`
	AvailableCount int             `json:"available_count"`
	SaleCount      int             `json:"sale_count"`
	AirdropCount   int             `json:"airdrop_count"`
	TotalUsed      int64           `json:"total_used"`
	PublishAtMS    int64           `json:"publish_at_ms"`
	SortWeight     int64           `json:"-"`
	Items          []storeItemView `json:"items"`
}

// ---------- 聚合 ----------

func storeItemOf(doc inviteCodeDoc, viewerUID string) storeItemView {
	title := strings.TrimSpace(doc.Display.Title)
	if title == "" {
		title = defaultInviteTitle(doc.Partner.Name, doc.ServerName, doc.Code)
	}
	partner := strings.TrimSpace(doc.Partner.Name)
	if partner == "" {
		partner = doc.ServerName
	}
	allocation := inviteAllocationOf(doc)
	sold := strings.TrimSpace(doc.Sale.BuyerUID) != ""
	available := allocation == inviteAllocationSale && !sold && doc.Status == "active" &&
		doc.Sale.PriceCents > 0
	if doc.ExpiresAtMS > 0 && time.Now().UnixMilli() > doc.ExpiresAtMS {
		available = false
	}
	if doc.MaxUses > 0 && doc.UsedCount >= doc.MaxUses {
		available = false
	}
	return storeItemView{
		Code: doc.Code, Title: title, PartnerName: partner, CoverURL: doc.Display.CoverURL,
		Allocation: allocation, AllocationName: inviteAllocationNames[allocation],
		PriceCents: doc.Sale.PriceCents, Sold: sold,
		Mine:      sold && viewerUID != "" && doc.Sale.BuyerUID == viewerUID,
		Available: available, Status: doc.Status, ExpiresAtMS: doc.ExpiresAtMS,
		UsedCount: doc.UsedCount, MaxUses: doc.MaxUses,
	}
}

// deriveProjectCategory 项目分类优先取项目配置；未配置时按项目内靓号推断，
// 有主播信息算主播产品，否则算社区产品（历史数据兼容）。
func deriveProjectCategory(project *storeProjectDoc, docs []inviteCodeDoc) string {
	if project != nil && strings.TrimSpace(project.Category) != "" {
		return normalizeInviteCategory(project.Category)
	}
	best := ""
	rank := map[string]int{inviteCategoryCommunity: 1, inviteCategoryAnchor: 2, inviteCategoryOfficial: 3}
	for _, doc := range docs {
		c := strings.TrimSpace(doc.Category)
		if c == "" {
			continue
		}
		c = normalizeInviteCategory(c)
		if rank[c] > rank[best] {
			best = c
		}
	}
	if best != "" {
		return best
	}
	for _, doc := range docs {
		if strings.TrimSpace(doc.Partner.Name) != "" || strings.TrimSpace(doc.Partner.KokoUserID) != "" {
			return inviteCategoryAnchor
		}
	}
	return inviteCategoryCommunity
}

// buildStoreProjects 把邀请函按空间聚合成项目，保持入参 created_at 升序。
func buildStoreProjects(docs []inviteCodeDoc, projects map[string]storeProjectDoc, viewerUID string) []storeProjectView {
	order := make([]string, 0, len(docs))
	grouped := make(map[string][]inviteCodeDoc, len(docs))
	for _, doc := range docs {
		if _, ok := grouped[doc.ServerID]; !ok {
			order = append(order, doc.ServerID)
		}
		grouped[doc.ServerID] = append(grouped[doc.ServerID], doc)
	}
	// 已配置但暂时没有靓号的项目也要出现（仍可在后台看到配置）
	configuredOnly := make([]string, 0)
	for serverID := range projects {
		if _, ok := grouped[serverID]; !ok {
			configuredOnly = append(configuredOnly, serverID)
		}
	}
	sort.Strings(configuredOnly)
	order = append(order, configuredOnly...)

	out := make([]storeProjectView, 0, len(order))
	for _, serverID := range order {
		items := grouped[serverID]
		var cfg *storeProjectDoc
		if p, ok := projects[serverID]; ok {
			cp := p
			cfg = &cp
		}
		name := ""
		desc, cover := "", ""
		listed := true
		sortOrder := int64(0)
		publishAt := int64(0)
		if cfg != nil {
			name, desc, cover = strings.TrimSpace(cfg.Name), strings.TrimSpace(cfg.Description), strings.TrimSpace(cfg.CoverURL)
			listed, sortOrder = cfg.Listed, cfg.Sort
			if !cfg.CreatedAt.IsZero() {
				publishAt = cfg.CreatedAt.UnixMilli()
			}
		}
		if name == "" && len(items) > 0 {
			name = strings.TrimSpace(items[0].ServerName)
		}
		if name == "" {
			name = "空空空间"
		}
		view := storeProjectView{
			ID: publicProjectID(serverID), Name: name, Description: desc, CoverURL: cover,
			Category: deriveProjectCategory(cfg, items), Configured: cfg != nil,
			PublishAtMS: publishAt, SortWeight: sortOrder,
		}
		view.CategoryName = inviteCategoryNames[view.Category]
		for _, doc := range items {
			item := storeItemOf(doc, viewerUID)
			view.Items = append(view.Items, item)
			view.ItemCount++
			view.TotalUsed += doc.UsedCount
			if item.Sold || item.Allocation == inviteAllocationSale {
				view.SaleCount++
			} else {
				view.AirdropCount++
			}
			if item.Available {
				view.AvailableCount++
			}
			if view.CoverURL == "" && item.CoverURL != "" {
				view.CoverURL = item.CoverURL
			}
			if t := doc.CreatedAt.UnixMilli(); t > view.PublishAtMS {
				view.PublishAtMS = t
			}
		}
		// 配置里标记下架的项目不出现在 C 端；后台列表用另一条路径读取。
		if !listed {
			continue
		}
		out = append(out, view)
	}
	return out
}

// projectPreview 列表里只带少量靓号预览，控制响应体积。
func projectPreview(p storeProjectView, limit int) storeProjectView {
	if len(p.Items) > limit {
		p.Items = p.Items[:limit]
	}
	return p
}

func sortProjectsByHot(projects []storeProjectView) []storeProjectView {
	sorted := make([]storeProjectView, len(projects))
	copy(sorted, projects)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].TotalUsed != sorted[j].TotalUsed {
			return sorted[i].TotalUsed > sorted[j].TotalUsed
		}
		return sorted[i].PublishAtMS > sorted[j].PublishAtMS
	})
	return sorted
}

func sortProjectsByLatest(projects []storeProjectView) []storeProjectView {
	sorted := make([]storeProjectView, len(projects))
	copy(sorted, projects)
	sort.SliceStable(sorted, func(i, j int) bool {
		return sorted[i].PublishAtMS > sorted[j].PublishAtMS
	})
	return sorted
}

// buildProjectShelves 三个分类货架，固定顺序：官方 → 社区 → 主播；空货架不返回。
func buildProjectShelves(projects []storeProjectView) []inviteStoreShelfView {
	order := []string{inviteCategoryOfficial, inviteCategoryCommunity, inviteCategoryAnchor}
	grouped := make(map[string][]storeProjectView, len(order))
	for _, p := range projects {
		grouped[p.Category] = append(grouped[p.Category], p)
	}
	shelves := make([]inviteStoreShelfView, 0, len(order))
	for _, key := range order {
		items := grouped[key]
		if len(items) == 0 {
			continue
		}
		sort.SliceStable(items, func(i, j int) bool {
			if items[i].SortWeight != items[j].SortWeight {
				return items[i].SortWeight > items[j].SortWeight
			}
			return items[i].PublishAtMS > items[j].PublishAtMS
		})
		if len(items) > storeShelfLimit {
			items = items[:storeShelfLimit]
		}
		for i := range items {
			items[i] = projectPreview(items[i], 3)
		}
		shelves = append(shelves, inviteStoreShelfView{
			Key: key, Name: inviteCategoryNames[key], Items: items,
		})
	}
	return shelves
}

type inviteStoreShelfView struct {
	Key   string             `json:"key"`
	Name  string             `json:"name"`
	Items []storeProjectView `json:"items"`
}

// loadStoreProjects 读取全部项目配置。
func (d Deps) loadStoreProjects(ctx context.Context) (map[string]storeProjectDoc, error) {
	cur, err := d.AdminCol("store_projects").Find(ctx, bson.M{})
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)
	out := map[string]storeProjectDoc{}
	for cur.Next(ctx) {
		var p storeProjectDoc
		if err := cur.Decode(&p); err != nil {
			return nil, err
		}
		out[p.ServerID] = p
	}
	return out, cur.Err()
}

// ListInviteStore GET /api/v1/public/invite-codes/store
// 商店首页：以「空间靓号项目」为陈列单位，返回热门 / 最新 / 三个分类货架。
func (d Deps) ListInviteStore(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()
	viewerUID := d.viewerUID(c)
	cur, err := d.AdminCol("invite_codes").Find(ctx,
		bson.M{"status": "active"},
		options.Find().SetSort(bson.D{{Key: "created_at", Value: 1}}))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "查询商店失败"})
		return
	}
	defer cur.Close(ctx)
	var docs []inviteCodeDoc
	if err := cur.All(ctx, &docs); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "解析商店数据失败"})
		return
	}
	projects, err := d.loadStoreProjects(ctx)
	if err != nil {
		d.Log.Error("load store projects failed", "error", err)
		projects = map[string]storeProjectDoc{}
	}
	all := buildStoreProjects(docs, projects, viewerUID)

	hot := sortProjectsByHot(all)
	if len(hot) > storeHotLimit {
		hot = hot[:storeHotLimit]
	}
	for i := range hot {
		hot[i] = projectPreview(hot[i], 3)
	}
	latest := sortProjectsByLatest(all)
	if len(latest) > storeLatestLimit {
		latest = latest[:storeLatestLimit]
	}
	for i := range latest {
		latest[i] = projectPreview(latest[i], 3)
	}

	c.JSON(http.StatusOK, gin.H{
		"hot":      hot,
		"latest":   latest,
		"shelves":  buildProjectShelves(all),
		"projects": len(all),
	})
}

// StoreProjectDetail GET /api/v1/public/store/projects/:pid
// 项目详情：返回该项目下全部靓号（含空投 / 在售 / 已售出）。
func (d Deps) StoreProjectDetail(c *gin.Context) {
	pid := strings.TrimSpace(c.Param("pid"))
	if pid == "" {
		c.JSON(http.StatusBadRequest, gin.H{"message": "项目不存在"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()
	viewerUID := d.viewerUID(c)
	projects, err := d.loadStoreProjects(ctx)
	if err != nil {
		d.Log.Error("load store projects failed", "error", err)
		projects = map[string]storeProjectDoc{}
	}
	serverID := ""
	for id := range projects {
		if publicProjectID(id) == pid {
			serverID = id
			break
		}
	}
	var docs []inviteCodeDoc
	if serverID != "" {
		cur, err := d.AdminCol("invite_codes").Find(ctx,
			bson.M{"server_id": serverID, "status": "active"},
			options.Find().SetSort(bson.D{{Key: "created_at", Value: 1}}))
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"message": "查询项目失败"})
			return
		}
		defer cur.Close(ctx)
		if err := cur.All(ctx, &docs); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"message": "解析项目数据失败"})
			return
		}
	} else {
		// 未配置项目：按 pid 反查空间（空间数量有限，逐个比对哈希）
		cur, err := d.AdminCol("invite_codes").Find(ctx,
			bson.M{"status": "active"},
			options.Find().SetSort(bson.D{{Key: "created_at", Value: 1}}))
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"message": "查询项目失败"})
			return
		}
		defer cur.Close(ctx)
		var all []inviteCodeDoc
		if err := cur.All(ctx, &all); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"message": "解析项目数据失败"})
			return
		}
		for _, doc := range all {
			if publicProjectID(doc.ServerID) == pid {
				serverID = doc.ServerID
				break
			}
		}
		if serverID == "" {
			c.JSON(http.StatusNotFound, gin.H{"message": "项目不存在"})
			return
		}
		for _, doc := range all {
			if doc.ServerID == serverID {
				docs = append(docs, doc)
			}
		}
	}
	views := buildStoreProjects(docs, projects, viewerUID)
	for _, v := range views {
		if v.ID == pid {
			c.JSON(http.StatusOK, gin.H{"project": v})
			return
		}
	}
	c.JSON(http.StatusNotFound, gin.H{"message": "项目不存在"})
}

// viewerUID 尽力解析当前登录用户；匿名访问返回空。
func (d Deps) viewerUID(c *gin.Context) string {
	token := strings.TrimSpace(c.GetHeader(d.Cfg.DeltaTokenHeader))
	if token == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	resp, err := d.Delta.ForwardWithToken(ctx, http.MethodGet, "/users/@me", "", nil, "", token)
	if err != nil || resp.StatusCode >= 400 {
		return ""
	}
	var me struct {
		ID string `json:"_id"`
	}
	if json.Unmarshal(resp.Body, &me) != nil {
		return ""
	}
	return me.ID
}

// ---------- 后台：项目配置 ----------

type storeProjectReq struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	CoverURL    string `json:"cover_url"`
	Category    string `json:"category"`
	Listed      *bool  `json:"listed"`
	Sort        int64  `json:"sort"`
}

// ListStoreProjects GET /api/v1/store-projects
// 后台项目列表：已配置项目 + 有靓号但未配置的空间（configured=false）。
func (d Deps) ListStoreProjects(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()
	projects, err := d.loadStoreProjects(ctx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "查询项目失败"})
		return
	}
	cur, err := d.AdminCol("invite_codes").Find(ctx, bson.M{},
		options.Find().SetProjection(bson.M{"server_id": 1, "server_name": 1, "category": 1, "allocation": 1, "sale": 1, "partner": 1, "status": 1}),
		options.Find().SetSort(bson.D{{Key: "created_at", Value: 1}}))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "查询靓号失败"})
		return
	}
	defer cur.Close(ctx)
	var docs []inviteCodeDoc
	if err := cur.All(ctx, &docs); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "解析靓号失败"})
		return
	}
	views := buildStoreProjects(docs, projects, "")
	// 后台需要看到下架项目与零靓号配置，这里自行组装
	out := make([]gin.H, 0, len(views)+len(projects))
	seen := map[string]bool{}
	for _, v := range views {
		serverID := ""
		for id := range projects {
			if publicProjectID(id) == v.ID {
				serverID = id
				break
			}
		}
		seen[serverID] = true
		cfg, configured := projects[serverID]
		listed, sortOrder := true, int64(0)
		if configured {
			listed, sortOrder = cfg.Listed, cfg.Sort
		}
		out = append(out, gin.H{
			"server_id": serverID, "server_name": v.Name, "name": v.Name,
			"description": v.Description, "cover_url": v.CoverURL,
			"category": v.Category, "category_name": v.CategoryName,
			"listed": listed, "sort": sortOrder,
			"item_count": v.ItemCount, "available_count": v.AvailableCount,
			"sale_count": v.SaleCount, "airdrop_count": v.AirdropCount,
			"total_used": v.TotalUsed, "configured": v.Configured,
		})
	}
	// 下架项目
	for id, p := range projects {
		if seen[id] {
			continue
		}
		out = append(out, gin.H{
			"server_id": id, "server_name": p.Name, "name": p.Name,
			"description": p.Description, "cover_url": p.CoverURL,
			"category": normalizeInviteCategory(p.Category), "category_name": inviteCategoryNames[normalizeInviteCategory(p.Category)],
			"listed": p.Listed, "sort": p.Sort,
			"item_count": 0, "available_count": 0, "sale_count": 0, "airdrop_count": 0,
			"total_used": 0, "configured": true,
		})
	}
	c.JSON(http.StatusOK, gin.H{"items": out})
}

// UpsertStoreProject PUT /api/v1/store-projects/:serverID
func (d Deps) UpsertStoreProject(c *gin.Context) {
	if role, _ := c.Get(middleware.CtxRole); role != "super_admin" {
		c.JSON(http.StatusForbidden, gin.H{"message": "配置商店项目仅超级管理员可执行"})
		return
	}
	serverID := strings.TrimSpace(c.Param("serverID"))
	if serverID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"message": "缺少空间 ID"})
		return
	}
	var req storeProjectReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": "参数不完整"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()
	now := time.Now().UTC()
	name := strings.TrimSpace(req.Name)
	if name == "" {
		var server struct {
			Name string `bson:"name"`
		}
		if err := d.RevoltCol("servers").FindOne(ctx, bson.M{"_id": serverID},
			options.FindOne().SetProjection(bson.M{"name": 1})).Decode(&server); err != nil {
			c.JSON(http.StatusNotFound, gin.H{"message": "空间不存在"})
			return
		}
		name = server.Name
	}
	listed := true
	if req.Listed != nil {
		listed = *req.Listed
	}
	_, err := d.AdminCol("store_projects").UpdateOne(ctx,
		bson.M{"_id": serverID},
		bson.M{
			"$set": bson.M{
				"server_id": serverID, "pid": publicProjectID(serverID),
				"name": name, "description": strings.TrimSpace(req.Description),
				"cover_url": strings.TrimSpace(req.CoverURL),
				"category":  normalizeInviteCategory(req.Category),
				"listed":    listed, "sort": req.Sort, "updated_at": now,
			},
			"$setOnInsert": bson.M{"created_at": now},
		},
		options.Update().SetUpsert(true))
	if err != nil {
		d.Log.Error("upsert store project failed", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"message": "保存项目失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"server_id": serverID, "pid": publicProjectID(serverID)})
}

// DeleteStoreProject DELETE /api/v1/store-projects/:serverID
// 只删配置，靓号与空间不受影响，项目回落到按空间自动推断。
func (d Deps) DeleteStoreProject(c *gin.Context) {
	if role, _ := c.Get(middleware.CtxRole); role != "super_admin" {
		c.JSON(http.StatusForbidden, gin.H{"message": "配置商店项目仅超级管理员可执行"})
		return
	}
	serverID := strings.TrimSpace(c.Param("serverID"))
	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()
	if _, err := d.AdminCol("store_projects").DeleteOne(ctx, bson.M{"_id": serverID}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "删除项目失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// ---------- 购买（空空币） ----------

// storePurchaseResult 购买成功的返回。
type storePurchaseResult struct {
	Code       string `json:"code"`
	Project    string `json:"project"`
	CoinsSpent int64  `json:"coins_spent"`
	AlreadyOwn bool   `json:"already_owned"`
}

// PurchaseStoreItem POST /api/v1/public/store/items/:code/purchase
// 售卖型靓号用空空币购买：认领 → 扣币 → 铸造到买家 → 落库。
// 任一步失败都会退回空空币并释放认领，避免扣了钱没凭证。
func (d Deps) PurchaseStoreItem(c *gin.Context) {
	code := strings.TrimSpace(c.Param("code"))
	if !inviteCodePattern.MatchString(code) {
		c.JSON(http.StatusBadRequest, gin.H{"message": "靓号格式不正确"})
		return
	}
	token := strings.TrimSpace(c.GetHeader(d.Cfg.DeltaTokenHeader))
	if token == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"message": "请先登录"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 90*time.Second)
	defer cancel()

	uid := ""
	if resp, err := d.Delta.ForwardWithToken(ctx, http.MethodGet, "/users/@me", "", nil, "", token); err == nil && resp.StatusCode < 400 {
		var me struct {
			ID string `json:"_id"`
		}
		if json.Unmarshal(resp.Body, &me) == nil {
			uid = me.ID
		}
	}
	if uid == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"message": "登录状态已失效，请重新登录"})
		return
	}

	col := d.AdminCol("invite_codes")
	doc, err := d.loadInviteByCode(ctx, code)
	if errors.Is(err, mongo.ErrNoDocuments) {
		c.JSON(http.StatusNotFound, gin.H{"message": "靓号不存在"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "查询失败"})
		return
	}
	if doc.Allocation != inviteAllocationSale {
		c.JSON(http.StatusBadRequest, gin.H{"message": "该靓号不开放购买"})
		return
	}
	if doc.Status != "active" {
		c.JSON(http.StatusGone, gin.H{"message": "该靓号已下架"})
		return
	}
	if doc.Sale.BuyerUID != "" {
		if doc.Sale.BuyerUID == uid {
			c.JSON(http.StatusOK, storePurchaseResult{Code: code, Project: doc.ServerName, AlreadyOwn: true})
			return
		}
		c.JSON(http.StatusConflict, gin.H{"message": "该靓号已被他人购买"})
		return
	}
	price := doc.Sale.PriceCents
	if price <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"message": "该靓号尚未配置售价"})
		return
	}

	now := time.Now().UTC()
	nowMS := now.UnixMilli()

	// 1) 认领：防止两个用户同时下单后重复扣款；超时认领可被重新占用。
	claim, err := col.UpdateOne(ctx, bson.M{
		"_id": doc.ID,
		"$and": []bson.M{
			{"$or": []bson.M{{"sale.buyer_uid": bson.M{"$exists": false}}, {"sale.buyer_uid": ""}}},
			{"$or": []bson.M{
				{"sale.reserved_at_ms": bson.M{"$exists": false}},
				{"sale.reserved_at_ms": bson.M{"$lt": nowMS - storeClaimTTL.Milliseconds()}},
			}},
		},
	}, bson.M{"$set": bson.M{"sale.reserved_by": uid, "sale.reserved_at_ms": nowMS}})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "下单失败"})
		return
	}
	if claim.MatchedCount == 0 {
		c.JSON(http.StatusConflict, gin.H{"message": "该靓号正在被购买，请稍后再试"})
		return
	}
	release := func() {
		_, _ = col.UpdateOne(context.Background(), bson.M{"_id": doc.ID, "sale.buyer_uid": bson.M{"$exists": false}},
			bson.M{"$set": bson.M{"sale.reserved_by": "", "sale.reserved_at_ms": int64(0)}})
	}

	// 2) 买家链上地址（koko-auth 托管地址，缺省自动创建）
	addr, err := d.buyerChainAddress(ctx, uid, token)
	if err != nil || addr == "" {
		release()
		d.Log.Error("store purchase wallet address failed", "error", err, "uid", uid)
		c.JSON(http.StatusBadGateway, gin.H{"message": "获取账户地址失败，请稍后再试"})
		return
	}

	// 3) 扣空空币：余额校验 + 幂等标记，一次性原子完成。
	orderKey := storeOrderKey(uid, code)
	marker := "store_purchase_debits." + orderKey
	wallets := d.RevoltCol("wallets")
	debit, err := wallets.UpdateOne(ctx, bson.M{
		"_id":   uid,
		"kcoin": bson.M{"$gte": price},
		"$or": []bson.M{
			{"apple_refund_debt": bson.M{"$exists": false}},
			{"apple_refund_debt": 0},
		},
		marker: bson.M{"$exists": false},
	}, bson.M{
		"$inc": bson.M{"kcoin": -price},
		"$set": bson.M{marker: now.Unix(), "updated_at": now.Unix()},
	})
	if err != nil {
		release()
		c.JSON(http.StatusInternalServerError, gin.H{"message": "扣款失败，请稍后再试"})
		return
	}
	if debit.MatchedCount == 0 {
		release()
		c.JSON(http.StatusPaymentRequired, gin.H{"message": "空空币不足，请先充值"})
		return
	}
	refund := func(reason string) {
		_, _ = wallets.UpdateOne(context.Background(), bson.M{"_id": uid},
			bson.M{"$inc": bson.M{"kcoin": price}, "$unset": bson.M{marker: ""},
				"$set": bson.M{"updated_at": time.Now().Unix()}})
		d.Log.Error("store purchase refunded", "reason", reason, "code", code, "uid", uid)
	}

	// 4) 铸造到买家（售卖型靓号在下单时才真正生成凭证，不占用主播地址）
	tokenIDStr := strings.TrimSpace(doc.Chain.TokenID)
	if tokenIDStr == "" {
		codeNum, _ := strconv.ParseInt(code, 10, 64)
		tokenIDStr = strconv.FormatInt(inviteTokenIDBase+codeNum, 10)
	}
	tokenURI := d.inviteTokenURI(c, code)
	authID := strings.TrimSpace(doc.Partner.AuthID)
	workHash := storeWorkHash(code, doc.ServerID, addr)
	mintBody, _ := json.Marshal(gin.H{
		"to": addr, "tokenId": tokenIDStr, "tokenURI": tokenURI,
		"authId": authID, "ipfsHash": "", "workHash": workHash,
	})
	mintTx, err := d.chainTxCall(ctx, http.MethodPost, "/nft/mint/b2b", "", mintBody)
	if err != nil {
		refund("mint failed: " + err.Error())
		release()
		c.JSON(http.StatusBadGateway, gin.H{"message": "生成凭证失败，空空币已退回，请稍后重试"})
		return
	}
	// 与空投凭证保持一致：默认冻结流转。
	paused := true
	if _, pauseErr := d.chainTxCall(ctx, http.MethodPost, "/nft/pause/"+tokenIDStr, "paused=true", nil); pauseErr != nil {
		d.Log.Error("pause purchased invite failed", "error", pauseErr, "tokenId", tokenIDStr)
		paused = false
	}

	// 5) 落库：标记已售、记录买家与凭证
	update, err := col.UpdateOne(ctx, bson.M{"_id": doc.ID, "sale.buyer_uid": bson.M{"$exists": false}}, bson.M{
		"$set": bson.M{
			"sale.buyer_uid": uid, "sale.buyer_address": addr,
			"sale.sold_at_ms": nowMS, "sale.reserved_by": "", "sale.reserved_at_ms": int64(0),
			"chain.token_id": tokenIDStr, "chain.tx_hash": mintTx.TxHash,
			"chain.owner_address": addr, "chain.paused": paused,
			"pause_pending": !paused, "updated_at": now,
		},
	})
	if err != nil || update.MatchedCount == 0 {
		// 凭证已经铸造到买家，钱也扣了；这里不能退款，保留记录并提示联系客服核对。
		d.Log.Error("store purchase finalize failed", "error", err, "code", code, "uid", uid)
		c.JSON(http.StatusAccepted, gin.H{
			"message": "购买已扣款但订单确认延迟，请稍后在「我的邀请函」查看，或联系客服",
			"code":    code, "coins_spent": price,
		})
		return
	}

	// 6) 账单流水（与 koko-auth 钱包同一集合，C 端账单立即可见）
	_, _ = d.RevoltCol("wallet_transactions").InsertOne(ctx, bson.M{
		"_id":          orderKey + ":store_purchase",
		"user_id":      uid,
		"type":         "store_purchase",
		"title":        "购买空间靓号",
		"subtitle":     "项目「" + doc.ServerName + "」· 靓号 " + code,
		"amount_cents": 0,
		"coin_delta":   -price,
		"status":       "success",
		"created_at":   float64(now.UnixMilli()) / 1000,
	})

	c.JSON(http.StatusOK, storePurchaseResult{Code: code, Project: doc.ServerName, CoinsSpent: price})
}

func storeOrderKey(uid, code string) string {
	sum := sha256.Sum256([]byte(uid + ":" + code))
	return hex.EncodeToString(sum[:])
}

func storeWorkHash(code, serverID, addr string) string {
	sum := sha256.Sum256([]byte(code + serverID + addr))
	return "0x" + hex.EncodeToString(sum[:])
}

// buyerChainAddress 通过 koko-auth 取（或创建）用户托管地址。
func (d Deps) buyerChainAddress(ctx context.Context, uid, token string) (string, error) {
	if d.Withdrawals == nil {
		return "", errors.New("钱包服务未配置")
	}
	resp, err := d.Withdrawals.ForwardWithToken(ctx, http.MethodGet, "/wallet/"+uid, "", nil, "", token)
	if err != nil {
		return "", err
	}
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("钱包服务返回 HTTP %d", resp.StatusCode)
	}
	var body struct {
		Address string `json:"address"`
	}
	if err := json.Unmarshal(resp.Body, &body); err != nil {
		return "", err
	}
	return strings.TrimSpace(body.Address), nil
}

// inviteTokenURI 内部元数据地址（文案不含 NFT 字样）。
func (d Deps) inviteTokenURI(c *gin.Context, code string) string {
	base := d.Cfg.InviteMetadataBaseURL
	if base == "" {
		scheme := "https"
		if strings.HasPrefix(c.Request.Host, "localhost") || strings.HasPrefix(c.Request.Host, "127.0.0.1") {
			scheme = "http"
		}
		base = scheme + "://" + c.Request.Host + "/api/v1/public/invite-codes"
	}
	return base + "/" + code + "/metadata"
}
