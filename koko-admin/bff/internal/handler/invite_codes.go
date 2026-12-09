package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"

	"koko-admin-bff/internal/middleware"
	"koko-admin-bff/internal/model"
)

// 邀请码（后台配置型数字邀请码）。
// 对外只暴露纯数字 code；NFT / 链上细节仅 super_admin 在后台可见，C 端一律不返回。
// 存储于后台自有库 koko_admin.invite_codes（readWrite）。
type inviteCodeDoc struct {
	ID        string `bson:"_id" json:"id"`
	Code      string `bson:"code" json:"code"` // 全局唯一，3-10 位纯数字，无前导 0
	ServerID  string `bson:"server_id" json:"server_id"`
	ChannelID string `bson:"channel_id" json:"channel_id"`

	Partner struct {
		KokoUserID string `bson:"koko_user_id" json:"koko_user_id"`
		Name       string `bson:"name" json:"name"`
		ChainAddr  string `bson:"chain_address" json:"chain_address"`
		AuthID     string `bson:"auth_id" json:"auth_id"`
	} `bson:"partner" json:"partner"`

	StoatCode string `bson:"stoat_code" json:"stoat_code"` // Stoat 原生邀请码，服务端可见

	Chain struct {
		TokenID      string `bson:"token_id" json:"token_id"`
		TxHash       string `bson:"tx_hash" json:"tx_hash"`
		Contract     string `bson:"contract" json:"contract"`
		OwnerAddress string `bson:"owner_address" json:"owner_address"`
		Paused       bool   `bson:"paused" json:"paused"`
	} `bson:"chain" json:"chain"`

	// Category 商店分类：official 官方产品 / community 社区产品 / anchor 主播产品。
	// 分类以「项目（空间）」配置为准；这里保留单码分类仅作历史数据推断依据。
	Category string `bson:"category" json:"category"`

	// Allocation 获取方式：airdrop 空投给主播 / sale 商店售卖（空空币购买）。
	// 历史数据为空按空投处理（创建时即铸造给主播）。
	Allocation string `bson:"allocation" json:"allocation"`
	Sale       struct {
		PriceCents   int64  `bson:"price_cents" json:"price_cents"`
		BuyerUID     string `bson:"buyer_uid" json:"buyer_uid"`
		BuyerAddress string `bson:"buyer_address" json:"buyer_address"`
		SoldAtMS     int64  `bson:"sold_at_ms" json:"sold_at_ms"`
		ReservedBy   string `bson:"reserved_by" json:"reserved_by"`
		ReservedAtMS int64  `bson:"reserved_at_ms" json:"reserved_at_ms"`
	} `bson:"sale" json:"sale"`

	Status      string `bson:"status" json:"status"` // active|used|revoked|expired
	MaxUses     int64  `bson:"max_uses" json:"max_uses"`
	UsedCount   int64  `bson:"used_count" json:"used_count"`
	ExpiresAtMS int64  `bson:"expires_at_ms" json:"expires_at_ms"` // 0 = 永不过期

	TransferEnabled bool `bson:"transfer_enabled" json:"transfer_enabled"`
	// PausePending 表示链上冻结状态与业务状态不一致，需后台重试同步（创建/撤销时上游失败会置位）。
	PausePending bool `bson:"pause_pending" json:"pause_pending"`

	Display struct {
		Title    string `bson:"title" json:"title"`
		CoverURL string `bson:"cover_url" json:"cover_url"`
	} `bson:"display" json:"display"`

	ServerName string    `bson:"server_name" json:"server_name"`
	CreatedBy  string    `bson:"created_by" json:"created_by"`
	CreatedAt  time.Time `bson:"created_at" json:"created_at"`
	UpdatedAt  time.Time `bson:"updated_at" json:"updated_at"`
}

var inviteCodePattern = regexp.MustCompile(`^[1-9][0-9]{2,9}$`)

const inviteTokenIDBase int64 = 1_000_000_000_000

// ---------- 链服务调用辅助 ----------

// chainEnvelope linksprite-backend 统一返回 Result<T>。
type chainEnvelope struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

type chainTx struct {
	TxHash  string `json:"txHash"`
	Status  *int   `json:"status"`
	Message string `json:"message"`
	Output  string `json:"output"`
}

// chainCall 转发到 linksprite-backend 并解包 Result<T>；业务码非 200 视为失败。
func (d Deps) chainCall(ctx context.Context, method, path, rawQuery string, body []byte) (json.RawMessage, error) {
	resp, err := d.LinkSprite.Forward(ctx, method, path, rawQuery, body, "application/json")
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("上游返回 HTTP %d", resp.StatusCode)
	}
	var env chainEnvelope
	if err := json.Unmarshal(resp.Body, &env); err != nil {
		return nil, fmt.Errorf("解析链服务响应失败: %w", err)
	}
	if env.Code != 200 {
		return nil, fmt.Errorf("链服务错误 %d: %s", env.Code, env.Message)
	}
	return env.Data, nil
}

// chainTxCall 调用链上写操作并校验交易状态（status == 0 为成功）。
func (d Deps) chainTxCall(ctx context.Context, method, path, rawQuery string, body []byte) (chainTx, error) {
	data, err := d.chainCall(ctx, method, path, rawQuery, body)
	if err != nil {
		return chainTx{}, err
	}
	var tx chainTx
	if err := json.Unmarshal(data, &tx); err != nil {
		return chainTx{}, fmt.Errorf("解析交易结果失败: %w", err)
	}
	if tx.Status == nil || *tx.Status != 0 {
		return tx, fmt.Errorf("链上交易失败: %s", tx.Message)
	}
	return tx, nil
}

// inviteShouldPause 依据业务状态判断链上凭证是否应冻结。
// 只有「使用中 + 已开启转赠 + 未过期 + 未用完」才允许流转，其余一律冻结。
func inviteShouldPause(doc inviteCodeDoc) bool {
	if !doc.TransferEnabled || doc.Status != "active" {
		return true
	}
	if doc.ExpiresAtMS > 0 && time.Now().UnixMilli() > doc.ExpiresAtMS {
		return true
	}
	return doc.MaxUses > 0 && doc.UsedCount >= doc.MaxUses
}

// syncInvitePause 把链上冻结状态同步到业务期望值，返回期望的 paused 值。
func (d Deps) syncInvitePause(ctx context.Context, doc inviteCodeDoc) (bool, error) {
	if doc.Chain.TokenID == "" {
		return true, errors.New("尚未生成链上凭证")
	}
	paused := inviteShouldPause(doc)
	query := "paused=" + strconv.FormatBool(paused)
	if _, err := d.chainTxCall(ctx, http.MethodPost, "/nft/pause/"+doc.Chain.TokenID, query, nil); err != nil {
		return paused, err
	}
	return paused, nil
}

// readInviteOwner 读取链上当前持有人。
func (d Deps) readInviteOwner(ctx context.Context, tokenID string) (string, error) {
	data, err := d.chainCall(ctx, http.MethodGet, "/nft/owner/"+tokenID, "", nil)
	if err != nil {
		return "", err
	}
	var owner string
	if err := json.Unmarshal(data, &owner); err != nil || owner == "" {
		return "", errors.New("解析链上持有人失败")
	}
	return owner, nil
}

// syncInviteOwner 从链上拉取当前持有人并写回业务库，返回最新持有人。
// 转赠只能经 KOKO 后端发起，成功后调用本方法保持 owner 映射一致。
func (d Deps) syncInviteOwner(ctx context.Context, doc inviteCodeDoc) (string, error) {
	if doc.Chain.TokenID == "" {
		return "", errors.New("尚未生成链上凭证")
	}
	owner, err := d.readInviteOwner(ctx, doc.Chain.TokenID)
	if err != nil {
		return "", err
	}
	if strings.EqualFold(owner, doc.Chain.OwnerAddress) {
		return owner, nil
	}
	if _, err := d.AdminCol("invite_codes").UpdateOne(ctx, bson.M{"code": doc.Code}, bson.M{"$set": bson.M{
		"chain.owner_address": owner, "updated_at": time.Now().UTC(),
	}}); err != nil {
		return "", err
	}
	return owner, nil
}

// ---------- 后台：列表 / 详情 ----------

// ListInviteCodes GET /api/v1/invite-codes
func (d Deps) ListInviteCodes(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()

	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	if page < 1 {
		page = 1
	}
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}
	filter := bson.M{}
	if q := strings.TrimSpace(c.Query("q")); q != "" {
		filter["code"] = bson.M{"$regex": regexp.QuoteMeta(q)}
	}
	if s := c.Query("status"); s != "" {
		filter["status"] = s
	}

	col := d.AdminCol("invite_codes")
	total, err := col.CountDocuments(ctx, filter)
	if err != nil {
		d.Log.Error("count invite codes failed", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"message": "查询邀请码失败"})
		return
	}
	cur, err := col.Find(ctx, filter, options.Find().
		SetSort(bson.D{{Key: "created_at", Value: -1}}).
		SetSkip(int64((page-1)*pageSize)).SetLimit(int64(pageSize)))
	if err != nil {
		d.Log.Error("find invite codes failed", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"message": "查询邀请码失败"})
		return
	}
	defer cur.Close(ctx)
	items := make([]inviteCodeDoc, 0)
	if err := cur.All(ctx, &items); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "解析邀请码失败"})
		return
	}
	role, _ := c.Get(middleware.CtxRole)
	isSuper := role == model.RoleSuperAdmin
	out := make([]gin.H, 0, len(items))
	for _, it := range items {
		out = append(out, inviteCodeView(it, isSuper))
	}
	c.JSON(http.StatusOK, gin.H{"items": out, "total": total, "page": page, "page_size": pageSize})
}

// inviteCodeView 按角色裁剪字段：链上细节仅 super_admin 可见；对外永不出现 NFT 字样。
func inviteCodeView(it inviteCodeDoc, isSuper bool) gin.H {
	view := gin.H{
		"id": it.ID, "code": it.Code, "server_id": it.ServerID, "server_name": it.ServerName,
		"partner_name": it.Partner.Name, "status": it.Status,
		"max_uses": it.MaxUses, "used_count": it.UsedCount,
		"expires_at_ms": it.ExpiresAtMS, "transfer_enabled": it.TransferEnabled,
		// 售卖型靓号在下单前只预留了 tokenId，尚未真正生成凭证，这里以 tx/owner 判定是否已上链
		"chain_ready":   it.Chain.TxHash != "" || it.Chain.OwnerAddress != "",
		"pause_pending": it.PausePending,
		"title":         it.Display.Title, "cover_url": it.Display.CoverURL,
		"category":   inviteCategoryOf(it),
		"allocation": inviteAllocationOf(it), "allocation_name": inviteAllocationNames[inviteAllocationOf(it)],
		"price_cents": it.Sale.PriceCents,
		"sold":        strings.TrimSpace(it.Sale.BuyerUID) != "",
		"sold_at_ms":  it.Sale.SoldAtMS,
		"created_at":  it.CreatedAt, "updated_at": it.UpdatedAt,
	}
	if isSuper {
		view["stoat_code"] = it.StoatCode
		view["auth_id"] = it.Partner.AuthID
		view["chain_address"] = it.Partner.ChainAddr
		view["owner_address"] = it.Chain.OwnerAddress
		view["token_id"] = it.Chain.TokenID
		view["tx_hash"] = it.Chain.TxHash
		view["paused"] = it.Chain.Paused
		view["sale_buyer_uid"] = it.Sale.BuyerUID
		view["sale_buyer_address"] = it.Sale.BuyerAddress
	}
	return view
}

// ---------- 后台：创建（含链上编排） ----------

type createInviteCodeReq struct {
	Code        string `json:"code" binding:"required"`
	ServerID    string `json:"server_id" binding:"required"`
	ChannelID   string `json:"channel_id"`
	AuthID      string `json:"auth_id" binding:"required"`
	ChainAddr   string `json:"chain_address"`
	KokoUserID  string `json:"koko_user_id"`
	PartnerName string `json:"partner_name"`
	Title       string `json:"title"`
	CoverURL    string `json:"cover_url"`
	MaxUses     int64  `json:"max_uses"`
	ExpiresAtMS int64  `json:"expires_at_ms"`
	Category    string `json:"category"` // official|community|anchor，留空默认社区产品
	// Allocation 获取方式：airdrop（默认，创建即铸造给主播）/ sale（商店售卖，下单时才铸造给买家）
	Allocation string `json:"allocation"`
	PriceCents int64  `json:"price_cents"` // 仅售卖型有效，单位分
}

// CreateInviteCode POST /api/v1/invite-codes
// 编排：校验码/空间/授权 → 保留段 tokenId → 复用 B2B 授权铸造 → 铸造后立即暂停流转。
// 创建时为目标空间申请原生邀请，加入时使用终端用户自己的会话。
func isPremiumInviteNumber(code string) bool {
	return (len(code) == 3 || len(code) == 4) && inviteCodePattern.MatchString(code)
}

func (d Deps) CreateInviteCode(c *gin.Context) {
	role, _ := c.Get(middleware.CtxRole)
	if role != model.RoleSuperAdmin {
		c.JSON(http.StatusForbidden, gin.H{"message": "配置邀请码仅超级管理员可执行"})
		return
	}
	var req createInviteCodeReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": "参数不完整"})
		return
	}
	if !inviteCodePattern.MatchString(req.Code) {
		c.JSON(http.StatusBadRequest, gin.H{"message": "邀请码须为 3-10 位纯数字，且不以 0 开头"})
		return
	}
	if public888Pattern.MatchString(req.Code) {
		c.JSON(http.StatusBadRequest, gin.H{"message": "该号码属于 888 系列商店号池"})
		return
	}
	if req.MaxUses < 0 || req.ExpiresAtMS < 0 {
		c.JSON(http.StatusBadRequest, gin.H{"message": "使用次数或有效期不合法"})
		return
	}
	allocation := normalizeInviteAllocation(req.Allocation)
	if allocation == inviteAllocationSale && isPremiumInviteNumber(req.Code) {
		c.JSON(http.StatusBadRequest, gin.H{"message": "超级靓号仅支持发放给主播"})
		return
	}
	priceCents := req.PriceCents
	if allocation == inviteAllocationSale && priceCents <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"message": "售卖靓号须设置正数售价"})
		return
	}
	if allocation == inviteAllocationAirdrop {
		priceCents = 0
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 60*time.Second)
	defer cancel()

	col := d.AdminCol("invite_codes")
	// 唯一性前置校验（唯一索引为最终兜底）
	if cnt, err := col.CountDocuments(ctx, bson.M{"code": req.Code}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "校验邀请码失败"})
		return
	} else if cnt > 0 {
		c.JSON(http.StatusConflict, gin.H{"message": "该邀请码已存在"})
		return
	}

	// 校验空间存在并取名称
	var server struct {
		Name string `bson:"name"`
	}
	err := d.RevoltCol("servers").FindOne(ctx, bson.M{"_id": req.ServerID},
		options.FindOne().SetProjection(bson.M{"name": 1})).Decode(&server)
	if errors.Is(err, mongo.ErrNoDocuments) {
		c.JSON(http.StatusNotFound, gin.H{"message": "空间不存在"})
		return
	}
	if err != nil {
		d.Log.Error("invite space lookup failed", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"message": "查询空间失败"})
		return
	}

	// 校验 B2B 授权有效（授权先在现有「B端授权」页登记）
	authID := strings.TrimSpace(req.AuthID)
	validData, err := d.chainCall(ctx, http.MethodGet, "/auth/valid/"+authID, "", nil)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": "合作授权无效或链服务不可用，请先在 B端授权页登记"})
		return
	}
	var isValid bool
	_ = json.Unmarshal(validData, &isValid)
	if !isValid {
		c.JSON(http.StatusBadRequest, gin.H{"message": "合作授权已失效"})
		return
	}

	// 保留段 tokenId：1_000_000_000_000 + 数字码，与自动分配隔离
	codeNum, _ := strconv.ParseInt(req.Code, 10, 64)
	tokenID := inviteTokenIDBase + codeNum
	tokenIDStr := strconv.FormatInt(tokenID, 10)

	// 创建前探查：若 tokenId 已铸造则拒绝（ownerOf 失败视为未铸造）
	ownerData, ownerErr := d.chainCall(ctx, http.MethodGet, "/nft/owner/"+tokenIDStr, "", nil)
	if ownerErr == nil {
		var owner string
		if json.Unmarshal(ownerData, &owner) == nil && owner != "" && owner != "0x0000000000000000000000000000000000000000" {
			c.JSON(http.StatusConflict, gin.H{"message": "邀请码对应的链上凭证已存在"})
			return
		}
	}

	// 使用有效的文字频道创建加入凭证，私人空间无需开放按 ID 加入。
	channelFilter := bson.M{"server": req.ServerID, "channel_type": "TextChannel"}
	if id := strings.TrimSpace(req.ChannelID); id != "" {
		channelFilter["_id"] = id
	}
	var channel struct {
		ID string `bson:"_id"`
	}
	err = d.RevoltCol("channels").FindOne(ctx, channelFilter,
		options.FindOne().SetProjection(bson.M{"_id": 1}).SetSort(bson.D{{Key: "_id", Value: 1}})).Decode(&channel)
	if errors.Is(err, mongo.ErrNoDocuments) {
		c.JSON(http.StatusBadRequest, gin.H{"message": "该空间没有可用于邀请的文字频道"})
		return
	}
	if err != nil {
		d.Log.Error("invite channel lookup failed", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"message": "查询邀请频道失败"})
		return
	}

	resp, err := d.Delta.Forward(ctx, http.MethodPost, "/channels/"+channel.ID+"/invites", "", []byte("{}"), "application/json")
	if err != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		d.Log.Error("create native invite failed", "server", req.ServerID, "error", err)
		c.JSON(http.StatusBadGateway, gin.H{"message": "无法创建空间邀请，请检查后台服务账号的邀请权限"})
		return
	}
	var nativeInvite struct {
		Code string `json:"_id"`
	}
	if err := json.Unmarshal(resp.Body, &nativeInvite); err != nil || nativeInvite.Code == "" {
		c.JSON(http.StatusBadGateway, gin.H{"message": "空间服务未返回有效的邀请凭证"})
		return
	}

	tokenURI := d.inviteTokenURI(c, req.Code)
	txHash := ""
	paused := true
	pausePending := false
	if allocation == inviteAllocationAirdrop {
		// ipfsHash 必须显式传空字符串：链后端 Java wrapper 对 null 参数会因 FISCO ABI 编码失败报 500，
		// 而合约本身不要求 ipfsHash 非空（与现有 B2B 铸造页一致，传空即可）。
		mintBody, _ := json.Marshal(gin.H{
			"to": req.ChainAddr, "tokenId": tokenIDStr, "tokenURI": tokenURI,
			"authId": authID, "ipfsHash": "", "workHash": storeWorkHash(req.Code, req.ServerID, req.ChainAddr),
		})
		mintTx, err := d.chainTxCall(ctx, http.MethodPost, "/nft/mint/b2b", "", mintBody)
		if err != nil {
			d.Log.Error("mint invite nft failed", "error", err, "code", req.Code)
			c.JSON(http.StatusBadGateway, gin.H{"message": "生成邀请函凭证失败：" + err.Error()})
			return
		}
		txHash = mintTx.TxHash
		// 铸造后立即冻结流转（转赠默认关闭）。
		// 冻结失败不回滚铸造，但必须标记 pause_pending，避免链上处于"业务已关、链上可转"的隐形风险。
		if _, pauseErr := d.chainTxCall(ctx, http.MethodPost, "/nft/pause/"+tokenIDStr, "paused=true", nil); pauseErr != nil {
			d.Log.Error("pause invite nft failed", "error", pauseErr, "tokenId", tokenIDStr)
			paused, pausePending = false, true
		}
	}

	// 兜底默认值：运营未填展示信息时按空间名自动生成，保证 C 端预览不出现空标题 / 空主播名。
	// 前端已自动填充，这里同时兼容旧版页面与直接调接口的场景。
	partnerName := strings.TrimSpace(req.PartnerName)
	if partnerName == "" {
		partnerName = strings.TrimSpace(server.Name)
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = defaultInviteTitle(partnerName, server.Name, req.Code)
	}

	now := time.Now().UTC()
	doc := inviteCodeDoc{
		ID: model.NewID(), Code: req.Code, ServerID: req.ServerID, ChannelID: channel.ID,
		StoatCode: nativeInvite.Code, Status: "active",
		MaxUses: req.MaxUses, ExpiresAtMS: req.ExpiresAtMS,
		TransferEnabled: false, ServerName: server.Name,
		Category:   normalizeInviteCategory(req.Category),
		Allocation: allocation,
		CreatedBy:  actorName(c), CreatedAt: now, UpdatedAt: now,
	}
	doc.Partner.KokoUserID = req.KokoUserID
	doc.Partner.Name = partnerName
	doc.Partner.ChainAddr = strings.TrimSpace(req.ChainAddr)
	doc.Partner.AuthID = authID
	// 售卖型也先占用保留段 tokenId，购买时按同一 ID 铸造给买家。
	doc.Chain.TokenID = tokenIDStr
	doc.Chain.TxHash = txHash
	doc.Chain.OwnerAddress = strings.TrimSpace(req.ChainAddr)
	doc.Chain.Paused = paused
	doc.PausePending = pausePending
	doc.Sale.PriceCents = priceCents
	doc.Display.Title = title
	doc.Display.CoverURL = req.CoverURL

	if _, err := col.InsertOne(ctx, doc); err != nil {
		d.Log.Error("insert invite code failed", "error", err)
		c.JSON(http.StatusConflict, gin.H{"message": "保存邀请码失败（可能重复）"})
		return
	}
	c.JSON(http.StatusCreated, inviteCodeView(doc, true))
}

func actorName(c *gin.Context) string {
	if v, ok := c.Get(middleware.CtxActorName); ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

// ---------- 后台：编辑 / 撤销 / 转赠开关 ----------

type updateInviteCodeReq struct {
	Title           *string `json:"title"`
	CoverURL        *string `json:"cover_url"`
	PartnerName     *string `json:"partner_name"`
	MaxUses         *int64  `json:"max_uses"`
	ExpiresAtMS     *int64  `json:"expires_at_ms"`
	TransferEnabled *bool   `json:"transfer_enabled"`
	Category        *string `json:"category"`
	Allocation      *string `json:"allocation"`
	PriceCents      *int64  `json:"price_cents"`
}

// UpdateInviteCode PATCH /api/v1/invite-codes/:code
func (d Deps) UpdateInviteCode(c *gin.Context) {
	role, _ := c.Get(middleware.CtxRole)
	if role != model.RoleSuperAdmin {
		c.JSON(http.StatusForbidden, gin.H{"message": "修改邀请码仅超级管理员可执行"})
		return
	}
	var req updateInviteCodeReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": "参数错误"})
		return
	}
	set := bson.M{"updated_at": time.Now().UTC()}
	if req.Title != nil {
		set["display.title"] = *req.Title
	}
	if req.CoverURL != nil {
		set["display.cover_url"] = *req.CoverURL
	}
	if req.PartnerName != nil {
		set["partner.name"] = *req.PartnerName
	}
	if req.MaxUses != nil && *req.MaxUses >= 0 {
		set["max_uses"] = *req.MaxUses
	}
	if req.ExpiresAtMS != nil && *req.ExpiresAtMS >= 0 {
		set["expires_at_ms"] = *req.ExpiresAtMS
	}
	if req.Category != nil {
		set["category"] = normalizeInviteCategory(*req.Category)
	}
	if req.PriceCents != nil {
		if *req.PriceCents < 0 {
			c.JSON(http.StatusBadRequest, gin.H{"message": "售价不合法"})
			return
		}
		set["sale.price_cents"] = *req.PriceCents
	}
	if req.Allocation != nil {
		// 已售出的靓号不允许再改获取方式，避免凭证与业务状态脱节。
		target := normalizeInviteAllocation(*req.Allocation)
		if target == inviteAllocationSale && isPremiumInviteNumber(c.Param("code")) {
			c.JSON(http.StatusBadRequest, gin.H{"message": "超级靓号仅支持发放给主播"})
			return
		}
		var probe inviteCodeDoc
		if err := d.AdminCol("invite_codes").FindOne(c.Request.Context(), bson.M{"code": c.Param("code")}).Decode(&probe); err != nil {
			c.JSON(http.StatusNotFound, gin.H{"message": "邀请码不存在"})
			return
		}
		if strings.TrimSpace(probe.Sale.BuyerUID) != "" && target != inviteAllocationSale {
			c.JSON(http.StatusConflict, gin.H{"message": "该靓号已售出，不能改为空投"})
			return
		}
		if target == inviteAllocationSale {
			price := probe.Sale.PriceCents
			if req.PriceCents != nil {
				price = *req.PriceCents
			}
			if price <= 0 {
				c.JSON(http.StatusBadRequest, gin.H{"message": "改为售卖前请先配置售价"})
				return
			}
			if strings.TrimSpace(probe.Chain.TxHash) != "" {
				c.JSON(http.StatusConflict, gin.H{"message": "该靓号凭证已发送给主播，不能改为售卖"})
				return
			}
		}
		set["allocation"] = target
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()

	// 转赠开关：开启前校验业务状态与链上归属，成功后同步链上 pause。
	// 链上调用失败时不落库，避免"业务已开、链上仍冻结"或反向不一致。
	if req.TransferEnabled != nil {
		code := c.Param("code")
		var doc inviteCodeDoc
		if err := d.AdminCol("invite_codes").FindOne(ctx, bson.M{"code": code}).Decode(&doc); err != nil {
			c.JSON(http.StatusNotFound, gin.H{"message": "邀请码不存在"})
			return
		}
		target := *req.TransferEnabled

		// 状态未变且没有待同步项时直接返回，避免无意义的链上写操作
		if target != doc.TransferEnabled || doc.PausePending {
			if target {
				if doc.Status != "active" {
					c.JSON(http.StatusConflict, gin.H{"message": "仅使用中的邀请码可开启转赠"})
					return
				}
				if doc.ExpiresAtMS > 0 && time.Now().UnixMilli() > doc.ExpiresAtMS {
					c.JSON(http.StatusGone, gin.H{"message": "邀请函已过期，不能开启转赠"})
					return
				}
				if doc.MaxUses > 0 && doc.UsedCount >= doc.MaxUses {
					c.JSON(http.StatusGone, gin.H{"message": "邀请函次数已用完，不能开启转赠"})
					return
				}
				if doc.Chain.TokenID == "" || strings.TrimSpace(doc.Partner.ChainAddr) == "" {
					c.JSON(http.StatusConflict, gin.H{"message": "邀请凭证或主播地址缺失，不能开启转赠"})
					return
				}
				// 归属校验：对比业务库记录的当前持有人（不是主播登记地址，后者转赠后已不代表持有人）
				owner, err := d.readInviteOwner(ctx, doc.Chain.TokenID)
				if err != nil {
					c.JSON(http.StatusBadGateway, gin.H{"message": "校验凭证归属失败，请稍后重试"})
					return
				}
				if !strings.EqualFold(owner, doc.Chain.OwnerAddress) {
					c.JSON(http.StatusConflict, gin.H{"message": "凭证持有人已变更，请先同步持有人再操作"})
					return
				}
			}

			doc.TransferEnabled = target
			paused, err := d.syncInvitePause(ctx, doc)
			if err != nil {
				c.JSON(http.StatusBadGateway, gin.H{"message": "同步流转开关失败：" + err.Error()})
				return
			}
			set["chain.paused"] = paused
			set["pause_pending"] = false
			set["transfer_enabled"] = target
		}
	}

	result, err := d.AdminCol("invite_codes").UpdateOne(ctx, bson.M{"code": c.Param("code")}, bson.M{"$set": set})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "更新失败"})
		return
	}
	if result.MatchedCount == 0 {
		c.JSON(http.StatusNotFound, gin.H{"message": "邀请码不存在"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// RevokeInviteCode POST /api/v1/invite-codes/:code/revoke
func (d Deps) RevokeInviteCode(c *gin.Context) {
	role, _ := c.Get(middleware.CtxRole)
	if role != model.RoleSuperAdmin {
		c.JSON(http.StatusForbidden, gin.H{"message": "撤销邀请码仅超级管理员可执行"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()
	code := c.Param("code")
	var doc inviteCodeDoc
	if err := d.AdminCol("invite_codes").FindOne(ctx, bson.M{"code": code}).Decode(&doc); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"message": "邀请码不存在"})
		return
	}
	// 撤销后链上必须冻结；同步失败时不能谎报"已冻结"，标记待同步供后台重试。
	// 加入凭证为空间 ID（非独立邀请），无需调用 Stoat 删除邀请；业务状态置 revoked 后 resolve/join 立即拒绝。
	updateSet := bson.M{
		"status": "revoked", "transfer_enabled": false, "updated_at": time.Now().UTC(),
	}
	// 未铸造的售卖型靓号（仅预留 tokenId）没有链上对象可冻结，直接置业务状态即可
	if doc.Chain.TokenID != "" && (doc.Chain.TxHash != "" || doc.Chain.OwnerAddress != "") {
		toFreeze := doc
		toFreeze.TransferEnabled = false
		toFreeze.Status = "revoked"
		if _, err := d.syncInvitePause(ctx, toFreeze); err != nil {
			d.Log.Error("pause invite nft on revoke failed", "error", err, "code", code)
			updateSet["pause_pending"] = true
		} else {
			updateSet["chain.paused"] = true
			updateSet["pause_pending"] = false
		}
	}
	_, err := d.AdminCol("invite_codes").UpdateOne(ctx, bson.M{"code": code}, bson.M{"$set": updateSet})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "撤销失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// SyncInviteCodePause POST /api/v1/invite-codes/:code/sync-pause
// 手动重试链上冻结状态同步（创建/撤销时上游失败后使用）。仅 super_admin。
func (d Deps) SyncInviteCodePause(c *gin.Context) {
	role, _ := c.Get(middleware.CtxRole)
	if role != model.RoleSuperAdmin {
		c.JSON(http.StatusForbidden, gin.H{"message": "同步凭证状态仅超级管理员可执行"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()

	code := c.Param("code")
	doc, err := d.loadInviteByCode(ctx, code)
	if errors.Is(err, mongo.ErrNoDocuments) {
		c.JSON(http.StatusNotFound, gin.H{"message": "邀请码不存在"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "查询失败"})
		return
	}
	paused, err := d.syncInvitePause(ctx, doc)
	if err != nil {
		d.Log.Error("sync invite pause failed", "error", err, "code", code)
		c.JSON(http.StatusBadGateway, gin.H{"message": "同步失败：" + err.Error()})
		return
	}
	if _, err := d.AdminCol("invite_codes").UpdateOne(ctx, bson.M{"code": code}, bson.M{"$set": bson.M{
		"chain.paused": paused, "pause_pending": false, "updated_at": time.Now().UTC(),
	}}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "保存同步结果失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "paused": paused})
}

// SyncInviteCodeOwner POST /api/v1/invite-codes/:code/sync-owner
// 从链上拉取当前持有人写回业务库（仅 super_admin）。
func (d Deps) SyncInviteCodeOwner(c *gin.Context) {
	role, _ := c.Get(middleware.CtxRole)
	if role != model.RoleSuperAdmin {
		c.JSON(http.StatusForbidden, gin.H{"message": "同步持有人仅超级管理员可执行"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()

	code := c.Param("code")
	doc, err := d.loadInviteByCode(ctx, code)
	if errors.Is(err, mongo.ErrNoDocuments) {
		c.JSON(http.StatusNotFound, gin.H{"message": "邀请码不存在"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "查询失败"})
		return
	}
	owner, err := d.syncInviteOwner(ctx, doc)
	if err != nil {
		d.Log.Error("sync invite owner failed", "error", err, "code", code)
		c.JSON(http.StatusBadGateway, gin.H{"message": "同步持有人失败：" + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "owner_address": owner})
}

// ---------- C 端：预览 / 元数据 / 加入 ----------

// defaultInviteTitle 对外展示兜底：优先「主播名 + 专属空间邀请函」，其次空间名，最后通用名。
func defaultInviteTitle(partnerName, serverName, code string) string {
	name := strings.TrimSpace(partnerName)
	if name == "" {
		name = strings.TrimSpace(serverName)
	}
	if name == "" {
		return "空空邀请函 " + code
	}
	return name + "专属空间邀请函"
}

// cInviteView C 端预览：仅展示数字码与展示信息，不含空间 ID / 主播 ID / 链信息。
// 展示信息为空时按默认值兜底，兼容早期落库的数据。
func cInviteView(it inviteCodeDoc) gin.H {
	title := strings.TrimSpace(it.Display.Title)
	if title == "" {
		title = defaultInviteTitle(it.Partner.Name, it.ServerName, it.Code)
	}
	partnerName := strings.TrimSpace(it.Partner.Name)
	if partnerName == "" {
		partnerName = it.ServerName
	}
	return gin.H{
		"code": it.Code, "title": title, "cover_url": it.Display.CoverURL,
		"partner_name": partnerName, "server_name": it.ServerName,
		"expires_at_ms": it.ExpiresAtMS, "status": it.Status,
		"allocation": inviteAllocationOf(it), "allocation_name": inviteAllocationNames[inviteAllocationOf(it)],
		"price_cents": it.Sale.PriceCents,
		"sold":        strings.TrimSpace(it.Sale.BuyerUID) != "",
	}
}

func (d Deps) loadInviteByCode(ctx context.Context, code string) (inviteCodeDoc, error) {
	var doc inviteCodeDoc
	err := d.AdminCol("invite_codes").FindOne(ctx, bson.M{"code": code}).Decode(&doc)
	return doc, err
}

// ListInvitePassesByHolder GET /api/v1/public/invite-codes/holder?address=0x...
// App「我的邀请函」：按链上地址查询持有的邀请函，并顺带把链上真实持有人同步回业务库。
func (d Deps) ListInvitePassesByHolder(c *gin.Context) {
	address := strings.TrimSpace(c.Query("address"))
	if !strings.HasPrefix(address, "0x") || len(address) < 10 {
		c.JSON(http.StatusBadRequest, gin.H{"message": "链上地址不正确"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 45*time.Second)
	defer cancel()

	cur, err := d.AdminCol("invite_codes").Find(ctx, bson.M{
		"status":         bson.M{"$in": []string{"active", "used"}},
		"chain.token_id": bson.M{"$ne": ""},
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "查询失败"})
		return
	}
	defer cur.Close(ctx)
	var docs []inviteCodeDoc
	if err := cur.All(ctx, &docs); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "解析邀请函失败"})
		return
	}

	items := make([]gin.H, 0)
	for _, doc := range docs {
		owner, err := d.readInviteOwner(ctx, doc.Chain.TokenID)
		if err != nil {
			continue // 单条链查询失败不影响其它邀请函展示
		}
		if !strings.EqualFold(owner, address) {
			continue
		}
		// 拉取式同步：把链上真实持有人写回业务库，保证后台与转赠开关校验看到最新归属
		if !strings.EqualFold(owner, doc.Chain.OwnerAddress) {
			_, _ = d.AdminCol("invite_codes").UpdateOne(ctx, bson.M{"code": doc.Code}, bson.M{"$set": bson.M{
				"chain.owner_address": owner, "updated_at": time.Now().UTC(),
			}})
		}
		view := cInviteView(doc)
		view["holder_address"] = owner
		items = append(items, view)
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

// ---------- 商店分类 ----------

const (
	inviteCategoryOfficial  = "official"  // 官方产品
	inviteCategoryCommunity = "community" // 社区产品
	inviteCategoryAnchor    = "anchor"    // 主播产品
)

var inviteCategoryNames = map[string]string{
	inviteCategoryOfficial:  "官方产品",
	inviteCategoryCommunity: "社区产品",
	inviteCategoryAnchor:    "主播产品",
}

// normalizeInviteCategory 收敛后台传入的分类，非法值一律落到社区产品。
func normalizeInviteCategory(raw string) string {
	switch strings.TrimSpace(raw) {
	case inviteCategoryOfficial:
		return inviteCategoryOfficial
	case inviteCategoryAnchor:
		return inviteCategoryAnchor
	default:
		return inviteCategoryCommunity
	}
}

// inviteCategoryOf 读取分类；历史数据没有 category 字段时按主播信息推断，
// 有主播登记信息的算主播产品，否则算社区产品。
func inviteCategoryOf(doc inviteCodeDoc) string {
	if c := strings.TrimSpace(doc.Category); c != "" {
		return normalizeInviteCategory(c)
	}
	if strings.TrimSpace(doc.Partner.KokoUserID) != "" ||
		strings.TrimSpace(doc.Partner.Name) != "" {
		return inviteCategoryAnchor
	}
	return inviteCategoryCommunity
}

// ResolveInviteCode GET /api/v1/public/invite-codes/resolve?code=798
func (d Deps) ResolveInviteCode(c *gin.Context) {
	code := strings.TrimSpace(c.Query("code"))
	if !inviteCodePattern.MatchString(code) {
		c.JSON(http.StatusBadRequest, gin.H{"message": "邀请码格式不正确"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()

	doc, err := d.loadInviteByCode(ctx, code)
	if errors.Is(err, mongo.ErrNoDocuments) {
		if public888Pattern.MatchString(code) {
			d.useChannelNumberInvite(c, ctx, code, "")
			return
		}
		c.JSON(http.StatusNotFound, gin.H{"message": "邀请码不存在"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "查询失败"})
		return
	}
	if doc.Status != "active" {
		c.JSON(http.StatusGone, gin.H{"message": "邀请函已失效"})
		return
	}
	if doc.ExpiresAtMS > 0 && time.Now().UnixMilli() > doc.ExpiresAtMS {
		c.JSON(http.StatusGone, gin.H{"message": "邀请函已过期"})
		return
	}
	if doc.MaxUses > 0 && doc.UsedCount >= doc.MaxUses {
		c.JSON(http.StatusGone, gin.H{"message": "邀请函使用次数已用完"})
		return
	}
	// Stoat 原生邀请的有效性由 join 时 Stoat 自行校验；resolve 只做业务态预览。
	c.JSON(http.StatusOK, cInviteView(doc))
}

// InviteCodeMetadata GET /api/v1/public/invite-codes/:code/metadata
// 供链上 tokenURI 指向；对外文案无 NFT / 区块链字样。
func (d Deps) InviteCodeMetadata(c *gin.Context) {
	code := c.Param("code")
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()
	doc, err := d.loadInviteByCode(ctx, code)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"name": "邀请函", "description": "邀请函不可用"})
		return
	}
	attrs := make([]gin.H, 0, 2)
	if doc.Partner.Name != "" {
		attrs = append(attrs, gin.H{"trait_type": "专属主播", "value": doc.Partner.Name})
	}
	if doc.ServerName != "" {
		attrs = append(attrs, gin.H{"trait_type": "空间", "value": doc.ServerName})
	}
	title := strings.TrimSpace(doc.Display.Title)
	if title == "" {
		title = defaultInviteTitle(doc.Partner.Name, doc.ServerName, code)
	}
	c.JSON(http.StatusOK, gin.H{
		"name": title, "description": "专属空间邀请凭证",
		"image": doc.Display.CoverURL, "attributes": attrs,
	})
}

// JoinInviteCode POST /api/v1/public/invite-codes/:code/join
// 用户须携带自己的 X-Session-Token；服务端校验后以用户身份代理调用 Stoat 加入。
func (d Deps) JoinInviteCode(c *gin.Context) {
	code := c.Param("code")
	if !inviteCodePattern.MatchString(code) {
		c.JSON(http.StatusBadRequest, gin.H{"message": "邀请码格式不正确"})
		return
	}
	userToken := c.GetHeader(d.Cfg.DeltaTokenHeader)
	if strings.TrimSpace(userToken) == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"message": "请先登录"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()

	col := d.AdminCol("invite_codes")
	doc, err := d.loadInviteByCode(ctx, code)
	if errors.Is(err, mongo.ErrNoDocuments) {
		if public888Pattern.MatchString(code) {
			d.useChannelNumberInvite(c, ctx, code, userToken)
			return
		}
		c.JSON(http.StatusNotFound, gin.H{"message": "邀请码不存在"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "查询失败"})
		return
	}
	if doc.Status != "active" {
		c.JSON(http.StatusGone, gin.H{"message": "邀请函已失效"})
		return
	}
	if doc.ExpiresAtMS > 0 && time.Now().UnixMilli() > doc.ExpiresAtMS {
		c.JSON(http.StatusGone, gin.H{"message": "邀请函已过期"})
		return
	}
	if doc.MaxUses > 0 && doc.UsedCount >= doc.MaxUses {
		c.JSON(http.StatusGone, gin.H{"message": "邀请函使用次数已用完"})
		return
	}
	// 售卖型靓号只有购买者本人可以使用，未售出的不能直接加入。
	if doc.Allocation == inviteAllocationSale {
		uid := d.viewerUID(c)
		if strings.TrimSpace(doc.Sale.BuyerUID) == "" {
			c.JSON(http.StatusPaymentRequired, gin.H{"message": "该靓号尚未拥有，请先在商店获取"})
			return
		}
		if uid == "" || uid != doc.Sale.BuyerUID {
			c.JSON(http.StatusForbidden, gin.H{"message": "该靓号已归属其他用户"})
			return
		}
	}

	// 以终端用户身份调用 Stoat POST /invites/{stoat_code}
	resp, err := d.Delta.ForwardWithToken(ctx, http.MethodPost, "/invites/"+doc.StoatCode, "", []byte("{}"), "application/json", userToken)
	if err != nil {
		d.Log.Error("join by invite code failed", "error", err, "code", code)
		c.JSON(http.StatusBadGateway, gin.H{"message": "加入空间失败，请确认邀请函有效或已登录"})
		return
	}
	if resp.StatusCode >= 400 {
		d.Log.Error("join by invite code rejected", "status", resp.StatusCode, "code", code)
		c.JSON(http.StatusBadGateway, gin.H{"message": "加入空间失败，请确认邀请函有效或已登录"})
		return
	}

	// 计数 +1，达到上限置 used（原子条件更新，防并发超用）
	set := bson.M{"$inc": bson.M{"used_count": 1}, "$set": bson.M{"updated_at": time.Now().UTC()}}
	if doc.MaxUses > 0 && doc.UsedCount+1 >= doc.MaxUses {
		set["$set"].(bson.M)["status"] = "used"
		// 用尽后若转赠已开启，需要把链上凭证冻结回去
		if doc.TransferEnabled && doc.Chain.TokenID != "" {
			toFreeze := doc
			toFreeze.UsedCount++
			toFreeze.Status = "used"
			if _, err := d.syncInvitePause(ctx, toFreeze); err != nil {
				d.Log.Error("pause invite nft on exhausted failed", "error", err, "code", code)
				set["$set"].(bson.M)["pause_pending"] = true
			} else {
				set["$set"].(bson.M)["chain.paused"] = true
			}
		}
	}
	_, _ = col.UpdateOne(ctx, bson.M{"code": code}, set)
	c.JSON(http.StatusOK, gin.H{"ok": true, "server_id": doc.ServerID})
}
