package handler

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// 后台配置的数字邀请码：3-10 位纯数字，首位非 0。
func TestInviteCodePattern(t *testing.T) {
	valid := []string{"798", "123", "100", "123456789", "9999999999"}
	for _, code := range valid {
		if !inviteCodePattern.MatchString(code) {
			t.Errorf("合法邀请码被拒绝: %q", code)
		}
	}

	invalid := []string{"", "12", "012", "798a", "798 ", " 798", "12345678901", "中文", "1-2-3"}
	for _, code := range invalid {
		if inviteCodePattern.MatchString(code) {
			t.Errorf("非法邀请码被接受: %q", code)
		}
	}
}

// 只有「使用中 + 已开转赠 + 未过期 + 未用尽」才允许流转，其余一律冻结。
func TestInviteShouldPause(t *testing.T) {
	now := time.Now().UnixMilli()

	cases := []struct {
		name string
		doc  inviteCodeDoc
		want bool
	}{
		{
			name: "转赠关闭-使用中",
			doc:  inviteCodeDoc{Status: "active", TransferEnabled: false},
			want: true,
		},
		{
			name: "转赠开启-使用中-未过期-未用尽",
			doc:  inviteCodeDoc{Status: "active", TransferEnabled: true, MaxUses: 10, UsedCount: 2, ExpiresAtMS: now + 60_000},
			want: false,
		},
		{
			name: "转赠开启-无使用上限",
			doc:  inviteCodeDoc{Status: "active", TransferEnabled: true, MaxUses: 0, UsedCount: 999},
			want: false,
		},
		{
			name: "状态非active-revoked",
			doc:  inviteCodeDoc{Status: "revoked", TransferEnabled: true},
			want: true,
		},
		{
			name: "状态非active-used",
			doc:  inviteCodeDoc{Status: "used", TransferEnabled: true},
			want: true,
		},
		{
			name: "已过期",
			doc:  inviteCodeDoc{Status: "active", TransferEnabled: true, ExpiresAtMS: now - 1000},
			want: true,
		},
		{
			name: "刚好用尽",
			doc:  inviteCodeDoc{Status: "active", TransferEnabled: true, MaxUses: 3, UsedCount: 3},
			want: true,
		},
		{
			name: "超额使用",
			doc:  inviteCodeDoc{Status: "active", TransferEnabled: true, MaxUses: 3, UsedCount: 5},
			want: true,
		},
		{
			name: "仅差一次未用尽",
			doc:  inviteCodeDoc{Status: "active", TransferEnabled: true, MaxUses: 3, UsedCount: 2},
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := inviteShouldPause(tc.doc); got != tc.want {
				t.Errorf("inviteShouldPause() = %v, 期望 %v", got, tc.want)
			}
		})
	}
}

// 保留段 tokenId 与自动分配隔离，且能唯一还原为数字码。
func TestInviteTokenIDReservedRange(t *testing.T) {
	cases := []struct {
		code int64
		want int64
	}{
		{code: 798, want: 1_000_000_000_798},
		{code: 123, want: 1_000_000_000_123},
		{code: 9_999_999_999, want: 1_009_999_999_999},
	}
	for _, tc := range cases {
		if got := inviteTokenIDBase + tc.code; got != tc.want {
			t.Errorf("tokenId(%d) = %d, 期望 %d", tc.code, got, tc.want)
		}
	}

	// 保留段起点必须大于任意普通自增 tokenId 的合理范围
	if inviteTokenIDBase <= 1_000_000_000 {
		t.Errorf("保留段起点过低: %d", inviteTokenIDBase)
	}
}

// 展示信息兜底：运营未填标题 / 主播名时按空间名生成默认邀请函文案。
func TestDefaultInviteTitle(t *testing.T) {
	cases := []struct {
		partner string
		server  string
		code    string
		want    string
	}{
		{partner: "小明", server: "小明的空间", code: "798", want: "小明专属空间邀请函"},
		{partner: "", server: "小明的空间", code: "798", want: "小明的空间专属空间邀请函"},
		{partner: "  ", server: "  ", code: "798", want: "空空邀请函 798"},
		{partner: "", server: "", code: "798", want: "空空邀请函 798"},
	}
	for _, tc := range cases {
		if got := defaultInviteTitle(tc.partner, tc.server, tc.code); got != tc.want {
			t.Errorf("defaultInviteTitle(%q, %q, %q) = %q, 期望 %q", tc.partner, tc.server, tc.code, got, tc.want)
		}
	}
}

// C 端预览对早期空展示信息的数据也能给出默认标题 / 主播名，且不覆盖已有值。
func TestCInviteViewFallback(t *testing.T) {
	doc := inviteCodeDoc{Code: "798", ServerName: "小明的空间", Status: "active", ExpiresAtMS: 0}
	v := cInviteView(doc)
	if v["title"] != "小明的空间专属空间邀请函" {
		t.Errorf("空标题未兜底: %v", v["title"])
	}
	if v["partner_name"] != "小明的空间" {
		t.Errorf("空主播名未兜底: %v", v["partner_name"])
	}
	if v["expires_at_ms"] != int64(0) {
		t.Errorf("永久有效标记丢失: %v", v["expires_at_ms"])
	}

	doc.Partner.Name = "小明"
	doc.Display.Title = "小明专属邀请函"
	v2 := cInviteView(doc)
	if v2["title"] != "小明专属邀请函" || v2["partner_name"] != "小明" {
		t.Errorf("已填展示信息被覆盖: title=%v partner=%v", v2["title"], v2["partner_name"])
	}
}

// 商店合集：按空间聚合、保持首个空间在前、空展示信息有默认值，且不泄漏内部 ID。
func TestBuildStoreProjects(t *testing.T) {
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	mk := func(code, serverID, serverName, allocation string, day int) inviteCodeDoc {
		doc := inviteCodeDoc{Code: code, ServerID: serverID, ServerName: serverName, Status: "active", Allocation: allocation}
		doc.CreatedAt = base.AddDate(0, 0, day)
		return doc
	}
	airdrop := mk("1103", "01M496ZTNS2RFG6787FVJ1M3BW", "空空 的公会空间", inviteAllocationAirdrop, 1)
	airdrop.Partner.Name = "陈泽"
	airdrop.Display.Title = "陈泽专属空间邀请函"
	airdrop.Chain.TokenID = "1000000001103"
	airdrop.UsedCount = 3

	sale := mk("8881200", "01M496ZTNS2RFG6787FVJ1M3BW", "空空 的公会空间", inviteAllocationSale, 4)
	sale.Sale.PriceCents = 9900
	sale.Display.Title = "" // 触发默认标题

	other := mk("9527", "01M4Q1QTA09NMFE5A4YJFRSQFW", "另一个空间", inviteAllocationAirdrop, 2)

	projects := buildStoreProjects([]inviteCodeDoc{airdrop, sale, other}, map[string]storeProjectDoc{}, "")
	if len(projects) != 2 {
		t.Fatalf("项目数量 = %d, 期望 2", len(projects))
	}
	p0 := projects[0]
	if p0.Name != "空空 的公会空间" || p0.ItemCount != 2 {
		t.Errorf("首个项目不正确: name=%q items=%d", p0.Name, p0.ItemCount)
	}
	if p0.AirdropCount != 1 || p0.SaleCount != 1 || p0.AvailableCount != 1 {
		t.Errorf("项目内靓号构成不正确: airdrop=%d sale=%d available=%d", p0.AirdropCount, p0.SaleCount, p0.AvailableCount)
	}
	if p0.TotalUsed != 3 || p0.Category != inviteCategoryAnchor {
		t.Errorf("项目统计/分类不正确: used=%d category=%s", p0.TotalUsed, p0.Category)
	}
	if len(p0.Items) != 2 || p0.Items[0].Code != "1103" || p0.Items[1].Code != "8881200" {
		t.Errorf("项目内靓号顺序不正确: %+v", p0.Items)
	}
	if p0.Items[1].Title != "空空 的公会空间专属空间邀请函" {
		t.Errorf("空标题未兜底: %q", p0.Items[1].Title)
	}
	if p0.Items[1].PriceCents != 9900 || p0.Items[1].AllocationName != "售卖" || !p0.Items[1].Available {
		t.Errorf("售卖靓号状态不正确: %+v", p0.Items[1])
	}
	if p0.Items[0].AllocationName != "空投" || p0.Items[0].Available {
		t.Errorf("空投靓号不应可购买: %+v", p0.Items[0])
	}

	// 对外响应不得出现内部空间 ID / 链上字段。
	body, err := json.Marshal(projects)
	if err != nil {
		t.Fatalf("序列化失败: %v", err)
	}
	if strings.Contains(string(body), "01M496ZTNS2RFG6787FVJ1M3BW") ||
		strings.Contains(string(body), "server_id") || strings.Contains(string(body), "token_id") {
		t.Errorf("商店项目泄漏内部字段: %s", body)
	}
	if publicProjectID("01M496ZTNS2RFG6787FVJ1M3BW") == publicProjectID("01M4Q1QTA09NMFE5A4YJFRSQFW") {
		t.Errorf("不同空间生成了相同的对外项目 ID")
	}
}

func TestStoreProjectConfigAndListed(t *testing.T) {
	doc := inviteCodeDoc{Code: "1103", ServerID: "S1", ServerName: "空间一", Status: "active"}
	doc.Partner.Name = "陈泽"
	projects := map[string]storeProjectDoc{
		"S1": {ServerID: "S1", Name: "官方首发企划", Description: "首批靓号", Category: inviteCategoryOfficial,
			Listed: true, Sort: 5},
		"S2": {ServerID: "S2", Name: "已下架空间", Category: inviteCategoryCommunity, Listed: false},
	}
	out := buildStoreProjects([]inviteCodeDoc{doc}, projects, "")
	if len(out) != 1 || out[0].Name != "官方首发企划" {
		t.Fatalf("项目配置未生效或下架项目未过滤: %+v", out)
	}
	if out[0].Category != inviteCategoryOfficial || out[0].Configured != true {
		t.Errorf("项目分类/配置标记错误: %s configured=%v", out[0].Category, out[0].Configured)
	}
}

func TestBuildProjectShelves(t *testing.T) {
	mk := func(serverID, name, category string, used int64, sortW int64, day int) storeProjectView {
		base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
		p := storeProjectView{ID: publicProjectID(serverID), Name: name, Category: category,
			TotalUsed: used, SortWeight: sortW, PublishAtMS: base.AddDate(0, 0, day).UnixMilli()}
		p.CategoryName = inviteCategoryNames[category]
		return p
	}
	all := []storeProjectView{
		mk("A", "社区一", inviteCategoryCommunity, 3, 0, 1),
		mk("B", "官方一", inviteCategoryOfficial, 10, 0, 2),
		mk("C", "主播一", inviteCategoryAnchor, 0, 0, 3),
		mk("D", "社区二", inviteCategoryCommunity, 9, 0, 4),
		mk("E", "主播二", inviteCategoryAnchor, 1, 0, 5),
	}
	hot := sortProjectsByHot(all)
	if hot[0].Name != "官方一" || hot[1].Name != "社区二" || hot[2].Name != "社区一" {
		t.Fatalf("热门排序错误: %+v", hot)
	}
	latest := sortProjectsByLatest(all)
	if latest[0].Name != "主播二" || latest[4].Name != "社区一" {
		t.Fatalf("最新排序错误: %+v", latest)
	}
	shelves := buildProjectShelves(all)
	if len(shelves) != 3 {
		t.Fatalf("货架数量 = %d, 期望 3", len(shelves))
	}
	wantOrder := []string{inviteCategoryOfficial, inviteCategoryCommunity, inviteCategoryAnchor}
	wantNames := []string{"官方产品", "社区产品", "主播产品"}
	for i, shelf := range shelves {
		if shelf.Key != wantOrder[i] || shelf.Name != wantNames[i] {
			t.Errorf("第 %d 个货架 = %s/%s, 期望 %s/%s", i, shelf.Key, shelf.Name, wantOrder[i], wantNames[i])
		}
	}
	if len(shelves[1].Items) != 2 || shelves[1].Items[0].Name != "社区二" {
		t.Errorf("社区货架应按发布时间倒序: %+v", shelves[1].Items)
	}
}

func TestStoreItemSaleState(t *testing.T) {
	sale := inviteCodeDoc{Code: "8881200", Status: "active", Allocation: inviteAllocationSale}
	sale.Sale.PriceCents = 100
	if got := storeItemOf(sale, ""); !got.Available || got.Sold {
		t.Errorf("未售出应可购买: %+v", got)
	}
	sold := sale
	sold.Sale.BuyerUID = "U1"
	got := storeItemOf(sold, "U1")
	if got.Available || !got.Sold || !got.Mine {
		t.Errorf("已售出状态不正确: %+v", got)
	}
	if other := storeItemOf(sold, "U2"); other.Mine {
		t.Errorf("非买家不应标记为已拥有: %+v", other)
	}
	noPrice := inviteCodeDoc{Code: "1201", Status: "active", Allocation: inviteAllocationSale}
	if got := storeItemOf(noPrice, ""); got.Available {
		t.Errorf("未配置售价不应可购买: %+v", got)
	}
	airdrop := inviteCodeDoc{Code: "1103", Status: "active"}
	airdrop.Sale.PriceCents = 100
	if got := storeItemOf(airdrop, ""); got.Available || got.Allocation != inviteAllocationAirdrop {
		t.Errorf("历史无 allocation 的应视为空投: %+v", got)
	}
}

func TestInviteCategory(t *testing.T) {
	if got := normalizeInviteCategory("official"); got != inviteCategoryOfficial {
		t.Errorf("official 归一化错误: %q", got)
	}
	if got := normalizeInviteCategory("ANCHOR"); got != inviteCategoryCommunity {
		t.Errorf("非法分类应落社区产品: %q", got)
	}
	if got := normalizeInviteCategory(""); got != inviteCategoryCommunity {
		t.Errorf("空分类应落社区产品: %q", got)
	}

	// 历史数据无 category：有主播名算主播产品，没有算社区产品
	withPartner := inviteCodeDoc{Code: "1103"}
	withPartner.Partner.Name = "陈泽"
	if got := inviteCategoryOf(withPartner); got != inviteCategoryAnchor {
		t.Errorf("有主播名应推断为主播产品: %q", got)
	}
	bare := inviteCodeDoc{Code: "798"}
	if got := inviteCategoryOf(bare); got != inviteCategoryCommunity {
		t.Errorf("无主播信息应推断为社区产品: %q", got)
	}
	// 显式配置优先于推断
	official := inviteCodeDoc{Code: "888"}
	official.Category = inviteCategoryOfficial
	official.Partner.Name = "陈泽"
	if got := inviteCategoryOf(official); got != inviteCategoryOfficial {
		t.Errorf("显式分类被推断覆盖: %q", got)
	}
}

func TestPremiumNumberCannotBeSold(t *testing.T) {
	for _, code := range []string{"888", "1111"} {
		doc := inviteCodeDoc{Code: code, Status: "active", Allocation: inviteAllocationSale}
		doc.Sale.PriceCents = 1980
		if storeItemOf(doc, "").Available {
			t.Errorf("premium code %s must never be available for purchase", code)
		}
	}
}
