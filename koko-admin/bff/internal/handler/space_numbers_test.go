package handler

import (
	"reflect"
	"testing"
	"time"
)

func TestFilterAndSortSpaceNumbers(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	nowMS := now.UnixMilli()

	docs := []inviteCodeDoc{
		{Code: "123456", Status: "active", Allocation: inviteAllocationSale, CreatedAt: now.Add(-3 * time.Hour)},
		{Code: "1566", Status: "active", Allocation: inviteAllocationAirdrop, CreatedAt: now.Add(-1 * time.Hour)},
		{Code: "1111", Status: "active", Allocation: inviteAllocationAirdrop, CreatedAt: now.Add(-2 * time.Hour)},
		{Code: "777", Status: "active", Allocation: inviteAllocationAirdrop, CreatedAt: now},
		{Code: "888", Status: "revoked", Allocation: inviteAllocationAirdrop, CreatedAt: now},
		{Code: "999", Status: "active", Allocation: inviteAllocationAirdrop, ExpiresAtMS: nowMS - 1000, CreatedAt: now},
		{Code: "666", Status: "active", Allocation: inviteAllocationAirdrop, MaxUses: 1, UsedCount: 1, CreatedAt: now},
		{Code: "1111", Status: "active", Allocation: inviteAllocationAirdrop, CreatedAt: now},
	}

	got := filterAndSortSpaceNumbers(docs, nowMS)
	want := []string{"777", "1111", "1566", "123456"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("filterAndSortSpaceNumbers() = %v, want %v", got, want)
	}

	empty := filterAndSortSpaceNumbers(nil, nowMS)
	if len(empty) != 0 || empty == nil {
		t.Fatalf("expected non-nil empty slice, got %#v", empty)
	}
}
