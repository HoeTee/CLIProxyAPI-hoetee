package api

import (
	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/api/handlers/openai"
)

func registerArkEmbeddingsRoutes(v1 *gin.RouterGroup, handlers *openai.OpenAIAPIHandler) {
	v1.POST("/embeddings", handlers.ArkTextEmbeddings)
	v1.POST("/embeddings/multimodal", handlers.ArkMultimodalEmbeddings)
}
