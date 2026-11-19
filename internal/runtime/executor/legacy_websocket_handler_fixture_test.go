package executor_test

import "github.com/gin-gonic/gin"

func newAttributedLegacyProtocolRouter() *gin.Engine {
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("accessMetadata", map[string]string{"client_id": "legacy-websocket-protocol-fixture"})
		c.Next()
	})
	return router
}
