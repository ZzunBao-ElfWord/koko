package handler

import (
	"encoding/json"
	"net/http"
	"net/url"

	"github.com/gin-gonic/gin"

	"koko-admin-bff/internal/middleware"
)

func (d Deps) ListWithdrawals(c *gin.Context) {
	query := url.Values{"page": {c.DefaultQuery("page", "1")}}
	d.forwardWithdrawal(c, http.MethodGet, "/internal/withdrawals", query.Encode(), nil)
}

func (d Deps) ReviewWithdrawal(c *gin.Context) {
	var input struct {
		UserID    string `json:"user_id" binding:"required,max=64"`
		RequestID string `json:"request_id" binding:"required,len=32"`
		Action    string `json:"action" binding:"required,oneof=approve reject paid failed start_payout query_payout"`
		Reference string `json:"reference" binding:"omitempty,max=100"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request", "message": "提现审核参数无效"})
		return
	}
	payload := map[string]string{
		"user_id": input.UserID, "request_id": input.RequestID, "action": input.Action,
		"operator": c.GetString(middleware.CtxActorID),
	}
	if input.Reference != "" {
		payload["reference"] = input.Reference
	}
	body, _ := json.Marshal(payload)
	d.forwardWithdrawal(c, http.MethodPost, "/internal/withdrawals/review", "", body)
}

func (d Deps) forwardWithdrawal(c *gin.Context, method, path, query string, body []byte) {
	if d.Withdrawals == nil || d.Cfg.WithdrawalAdminToken == "" || d.Cfg.WithdrawalBaseURL == "" {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "not_configured", "message": "提现审核尚未配置"})
		return
	}
	result, err := d.Withdrawals.Forward(c.Request.Context(), method, path, query, body, "application/json")
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "upstream_error", "message": "提现服务暂不可用"})
		return
	}
	if result.StatusCode >= 400 {
		var failure struct {
			Detail string `json:"detail"`
		}
		message := "提现审核请求失败"
		if json.Unmarshal(result.Body, &failure) == nil && failure.Detail != "" {
			message = failure.Detail
		}
		c.JSON(result.StatusCode, gin.H{"error": "withdrawal_error", "message": message})
		return
	}
	c.Data(result.StatusCode, result.ContentType, result.Body)
}
