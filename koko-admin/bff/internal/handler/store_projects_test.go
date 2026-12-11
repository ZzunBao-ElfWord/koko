package handler

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestBuildStoreProjectsWithOptions(t *testing.T) {
	now := time.Now().UTC()
	docs := []inviteCodeDoc{
		{
			Code:       "888",
			ServerID:   "srv_unconfigured",
			ServerName: "空空 的公会空间",
			Allocation: inviteAllocationAirdrop,
			Status:     "active",
			UsedCount:  5,
			CreatedAt:  now,
		},
		{
			Code:       "777",
			ServerID:   "srv_unlisted",
			ServerName: "下架测试空间",
			Allocation: inviteAllocationAirdrop,
			Status:     "active",
			UsedCount:  3,
			CreatedAt:  now.Add(time.Second),
		},
	}
	projects := map[string]storeProjectDoc{
		"srv_unlisted": {
			ID:       "srv_unlisted",
			ServerID: "srv_unlisted",
			Name:     "下架测试空间",
			Category: inviteCategoryOfficial,
			Listed:   false,
			Sort:     10,
		},
	}

	// C 端视图：下架项目被隐藏，且 JSON 不泄漏内部 ServerID
	publicViews := buildStoreProjects(docs, projects, "")
	if len(publicViews) != 1 {
		t.Fatalf("expected 1 public project, got %d", len(publicViews))
	}
	if publicViews[0].ServerID != "srv_unconfigured" {
		t.Fatalf("expected ServerID srv_unconfigured, got %q", publicViews[0].ServerID)
	}
	if publicViews[0].TotalUsed != 5 {
		t.Fatalf("expected TotalUsed=5, got %d", publicViews[0].TotalUsed)
	}
	rawJSON, err := json.Marshal(publicViews[0])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawJSON), "srv_unconfigured") {
		t.Fatalf("public JSON leaked internal ServerID: %s", string(rawJSON))
	}

	// 后台视图：保留未配置空间 ServerID、保留下架项目真实统计与领取次数
	adminViews := buildStoreProjectsWithOptions(docs, projects, "", true)
	if len(adminViews) != 2 {
		t.Fatalf("expected 2 admin projects, got %d", len(adminViews))
	}
	byServer := map[string]storeProjectView{}
	for _, v := range adminViews {
		byServer[v.ServerID] = v
	}
	unlisted, ok := byServer["srv_unlisted"]
	if !ok {
		t.Fatalf("expected srv_unlisted in admin views")
	}
	if unlisted.ItemCount != 1 || unlisted.AirdropCount != 1 || unlisted.TotalUsed != 3 {
		t.Fatalf("unexpected unlisted stats: %+v", unlisted)
	}
}
