package openai

import "github.com/gin-gonic/gin"

// These trusted fixtures exercise handler routing and payload preparation. The
// native managed executor and its financial gates have separate integration tests.
func (*homeResponsesWebsocketExecutor) ManagedQuotaContractVersion() int { return 2 }
func (*websocketDirectCaptureExecutor) ManagedQuotaContractVersion() int { return 2 }
func (*websocketCaptureExecutor) ManagedQuotaContractVersion() int       { return 2 }

func newAttributedCaptureRouter() *gin.Engine {
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("accessMetadata", map[string]string{"client_id": "trusted-handler-capture-fixture"})
		c.Next()
	})
	return router
}
