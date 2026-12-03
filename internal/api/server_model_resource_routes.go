package api

import (
	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/api/handlers/openai"
)

func registerModelResourceRoutes(v1 *gin.RouterGroup, handlers *openai.OpenAIAPIHandler) {
	v1.POST("/images/generations", handlers.ImagesGenerations)
	v1.POST("/images/edits", handlers.ImagesEdits)
	registerArkEmbeddingsRoutes(v1, handlers)
}
