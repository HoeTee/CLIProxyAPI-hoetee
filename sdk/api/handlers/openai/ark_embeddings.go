package openai

import (
	"errors"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/clienterror"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/api/handlers"
)

func (h *OpenAIAPIHandler) ArkTextEmbeddings(c *gin.Context) {
	h.arkEmbeddings(c, arkplan.EmbeddingText)
}

func (h *OpenAIAPIHandler) ArkMultimodalEmbeddings(c *gin.Context) {
	h.arkEmbeddings(c, arkplan.EmbeddingMultimodal)
}

func (h *OpenAIAPIHandler) arkEmbeddings(c *gin.Context, operation string) {
	fail := func(status int, code, message string) {
		h.WriteErrorResponse(c, handlers.ExecutionErrorMessage(&clienterror.GatewayError{
			Status: status, Code: code, Message: message,
		}))
	}
	if h.AuthManager.HomeEnabled() {
		fail(http.StatusServiceUnavailable, "ark_embeddings_unavailable", "Ark embeddings require standalone gateway configuration")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, arkplan.MaxEmbeddingBody))
	if err != nil {
		var oversized *http.MaxBytesError
		if errors.As(err, &oversized) {
			fail(http.StatusRequestEntityTooLarge, "ark_embedding_request_too_large", "Ark embedding requests are limited to 16 MiB")
		} else {
			fail(http.StatusBadRequest, "ark_embedding_request_invalid", "Could not read embedding request")
		}
		return
	}
	request, err := arkplan.ParseEmbeddingRequest(raw, operation)
	if err != nil {
		fail(http.StatusBadRequest, "ark_embedding_request_invalid", err.Error())
		return
	}
	ctx, cancel := h.GetContextWithCancel(h, c, c.Request.Context())
	body, _, errMsg := h.ExecuteWithAuthManager(ctx, operation, request.Model, raw, "")
	if errMsg != nil {
		h.WriteErrorResponse(c, errMsg)
		cancel(errMsg.Error)
		return
	}
	c.Data(http.StatusOK, "application/json", body)
	cancel(nil)
}
