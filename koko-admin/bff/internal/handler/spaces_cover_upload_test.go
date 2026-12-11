package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestGuardSpaceEditRejectsLegacyCoverChanges(t *testing.T) {
	router := gin.New()
	router.PATCH("/spaces/:id", (Deps{}).GuardSpaceEdit)
	for _, payload := range []string{
		`{"banner":"old-file"}`,
		`{"remove":["Banner"]}`,
		`{"name":"Updated","banner":null}`,
	} {
		req := httptest.NewRequest(http.MethodPatch, "/spaces/01M8NQQ444P9VVZSSANX8QCD72", strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		if res.Code != http.StatusForbidden {
			t.Errorf("legacy banner change returned %d, want 403", res.Code)
		}
	}
}
