package handler

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"yingce/backend/internal/service"
)

// RegisterOpcpayRoutes 注册一人付（opcpay）的权益与购买接口。
// 所有 user_id 都取自服务端登录态，客户端不能指定他人账号。
func RegisterOpcpayRoutes(r *gin.RouterGroup, svc *service.Service) {
	r.GET("/opcpay/overview", func(c *gin.Context) {
		user, err := currentUser(c, svc)
		if err != nil {
			failService(c, err)
			return
		}
		if !enforceRateLimit(c, "opcpay-overview:"+user.ID, 30, time.Minute) {
			return
		}
		overview, err := svc.OpcpayOverview(c.Request.Context(), user)
		if err != nil {
			failService(c, err)
			return
		}
		ok(c, overview)
	})

	r.POST("/opcpay/purchases", func(c *gin.Context) {
		user, err := currentUser(c, svc)
		if err != nil {
			failService(c, err)
			return
		}
		if !enforceRateLimit(c, "opcpay-purchase:"+user.ID, 10, 10*time.Minute) {
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
		var req service.OpcpayPurchaseRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			fail(c, http.StatusBadRequest, err)
			return
		}
		view, err := svc.OpcpayCreatePurchase(c.Request.Context(), user, req)
		if err != nil {
			failService(c, err)
			return
		}
		ok(c, view)
	})

	queryPurchase := func(c *gin.Context) {
		user, err := currentUser(c, svc)
		if err != nil {
			failService(c, err)
			return
		}
		if !enforceRateLimit(c, "opcpay-purchase-query:"+user.ID, 120, time.Minute) {
			return
		}
		view, err := svc.OpcpayPurchaseStatus(c.Request.Context(), user, c.Param("businessNo"))
		if err != nil {
			failService(c, err)
			return
		}
		ok(c, view)
	}
	r.GET("/opcpay/purchases/:businessNo", queryPurchase)
	r.POST("/opcpay/purchases/:businessNo/query", queryPurchase)

	r.POST("/opcpay/consumptions", func(c *gin.Context) {
		user, err := currentUser(c, svc)
		if err != nil {
			failService(c, err)
			return
		}
		if !enforceRateLimit(c, "opcpay-consume:"+user.ID, 120, time.Minute) {
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
		var req service.OpcpayConsumeRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			fail(c, http.StatusBadRequest, err)
			return
		}
		view, err := svc.OpcpayConsume(c.Request.Context(), user, req)
		if err != nil {
			failService(c, err)
			return
		}
		ok(c, view)
	})

	r.GET("/opcpay/consumptions/:businessNo", func(c *gin.Context) {
		user, err := currentUser(c, svc)
		if err != nil {
			failService(c, err)
			return
		}
		if !enforceRateLimit(c, "opcpay-consume-query:"+user.ID, 120, time.Minute) {
			return
		}
		view, err := svc.OpcpayConsumptionStatus(c.Request.Context(), user, c.Param("businessNo"))
		if err != nil {
			failService(c, err)
			return
		}
		ok(c, view)
	})
}
