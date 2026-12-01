// Package openai provides response translation functionality for Codex to OpenAI API compatibility.
// This package handles the conversion of Codex API responses into OpenAI Chat Completions-compatible
// JSON format, transforming streaming events and non-streaming responses into the format
// expected by OpenAI API clients. It supports both streaming and non-streaming modes,
// handling text content, tool calls, reasoning content, and usage metadata appropriately.
package chat_completions

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	translatorcommon "github.com/router-for-me/CLIProxyAPI/v7/internal/translator/common"
	log "github.com/sirupsen/logrus"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

var (
	dataTag = []byte("data:")
)

type toolCallStreamState struct {
	Index            int
	ArgumentsEmitted bool
	ArgumentBytes    int
	Done             bool
}

type managedChatMessagePart struct {
	itemID       string
	outputIndex  int64
	contentIndex int64
}

func managedChatPartKey(itemID string, outputIndex, contentIndex int64) managedChatMessagePart {
	if itemID != "" {
		return managedChatMessagePart{itemID: itemID, contentIndex: contentIndex}
	}
	return managedChatMessagePart{outputIndex: outputIndex, contentIndex: contentIndex}
}

type managedChatPartProgress struct {
	bytes    int
	logprobs int
}

type managedChatStream struct {
	includeUsage bool
	obfuscate    bool
	parts        map[managedChatMessagePart]managedChatPartProgress
}

// ConvertCliToOpenAIParams holds parameters for response conversion.
type ConvertCliToOpenAIParams struct {
	ServiceTier           string
	ResponseID            string
	CreatedAt             int64
	Model                 string
	FunctionCallIndex     int
	toolCallStates        map[string]*toolCallStreamState
	currentToolCall       *toolCallStreamState
	LastImageHashByItemID map[string][32]byte
	managed               *managedChatStream
}

// ConvertCodexResponseToOpenAI translates a single chunk of a streaming response from the
// Codex API format to the OpenAI Chat Completions streaming format.
// It processes various Codex event types and transforms them into OpenAI-compatible JSON responses.
// The function handles text content, tool calls, reasoning content, and usage metadata, outputting
// responses that match the OpenAI API format. It supports incremental updates for streaming responses.
//
// Parameters:
//   - ctx: The context for the request, used for cancellation and timeout handling
//   - modelName: The name of the model being used for the response
//   - rawJSON: The raw JSON response from the Codex API
//   - param: A pointer to a parameter object for maintaining state between calls
//
// Returns:
//   - [][]byte: A slice of OpenAI-compatible JSON responses
func ConvertCodexResponseToOpenAI(_ context.Context, modelName string, originalRequestRawJSON, _, rawJSON []byte, param *any) [][]byte {
	return convertCodexChatStream(modelName, originalRequestRawJSON, rawJSON, param, false)
}

// ConvertManagedCodexResponseToOpenAI translates events for the managed Chat Completions endpoint.
func ConvertManagedCodexResponseToOpenAI(_ context.Context, modelName string, originalRequestRawJSON, _, rawJSON []byte, param *any) [][]byte {
	chunks := convertCodexChatStream(modelName, originalRequestRawJSON, rawJSON, param, true)
	if (*param).(*ConvertCliToOpenAIParams).managed.obfuscate {
		for i, chunk := range chunks {
			chunks[i] = obfuscateManagedChatChunk(chunk)
		}
	}
	return chunks
}

func convertCodexChatStream(modelName string, originalRequestRawJSON, rawJSON []byte, param *any, managed bool) [][]byte {
	if *param == nil {
		*param = &ConvertCliToOpenAIParams{
			Model:                 modelName,
			CreatedAt:             0,
			ResponseID:            "",
			FunctionCallIndex:     -1,
			toolCallStates:        make(map[string]*toolCallStreamState),
			LastImageHashByItemID: make(map[string][32]byte),
		}
		if managed {
			options := gjson.GetBytes(originalRequestRawJSON, "stream_options")
			(*param).(*ConvertCliToOpenAIParams).managed = &managedChatStream{
				includeUsage: options.Get("include_usage").Type == gjson.True,
				obfuscate:    options.Get("include_obfuscation").Type != gjson.False,
				parts:        make(map[managedChatMessagePart]managedChatPartProgress),
			}
		}
	}

	if !bytes.HasPrefix(rawJSON, dataTag) {
		return [][]byte{}
	}
	rawJSON = bytes.TrimSpace(rawJSON[5:])

	// Initialize the OpenAI SSE template.
	template := []byte(`{"id":"","object":"chat.completion.chunk","created":12345,"model":"model","choices":[{"index":0,"delta":{},"finish_reason":null,"native_finish_reason":null}]}`)

	rootResult := gjson.ParseBytes(rawJSON)

	p := (*param).(*ConvertCliToOpenAIParams)
	if managed {
		template = []byte(`{"id":"","object":"chat.completion.chunk","created":0,"model":"","choices":[{"index":0,"delta":{},"finish_reason":null,"logprobs":null}]}`)
		// Terminal-only responses can supply the first response metadata we see.
		response := rootResult.Get("response")
		if p.ResponseID == "" {
			p.ResponseID = response.Get("id").String()
			if model := response.Get("model").String(); model != "" {
				p.Model = model
			}
		}
		if p.CreatedAt == 0 {
			p.CreatedAt = response.Get("created_at").Int()
		}
	}
	if tier := codexResponseServiceTier(rootResult.Get("response")); tier != "" {
		p.ServiceTier = tier
	} else if tier := codexResponseServiceTier(rootResult); tier != "" {
		p.ServiceTier = tier
	}
	if p.ServiceTier != "" {
		template, _ = sjson.SetBytes(template, "service_tier", p.ServiceTier)
	}

	typeResult := rootResult.Get("type")
	dataType := typeResult.String()
	if dataType == "response.created" {
		(*param).(*ConvertCliToOpenAIParams).ResponseID = rootResult.Get("response.id").String()
		(*param).(*ConvertCliToOpenAIParams).CreatedAt = rootResult.Get("response.created_at").Int()
		if model := rootResult.Get("response.model").String(); model != "" || !managed {
			p.Model = model
		}
		if (*param).(*ConvertCliToOpenAIParams).LastImageHashByItemID == nil {
			(*param).(*ConvertCliToOpenAIParams).LastImageHashByItemID = make(map[string][32]byte)
		}
		return [][]byte{}
	}

	// Extract and set the model version.
	cachedModel := (*param).(*ConvertCliToOpenAIParams).Model
	if modelResult := rootResult.Get("model"); !managed && modelResult.Exists() {
		template, _ = sjson.SetBytes(template, "model", modelResult.String())
	} else if cachedModel != "" {
		template, _ = sjson.SetBytes(template, "model", cachedModel)
	} else if modelName != "" {
		template, _ = sjson.SetBytes(template, "model", modelName)
	}

	template, _ = sjson.SetBytes(template, "created", (*param).(*ConvertCliToOpenAIParams).CreatedAt)

	// Extract and set the response ID.
	template, _ = sjson.SetBytes(template, "id", (*param).(*ConvertCliToOpenAIParams).ResponseID)

	// Extract and set usage metadata (token counts).
	if usageResult := rootResult.Get("response.usage"); !managed && usageResult.Exists() {
		template = mapCodexChatUsage(template, usageResult)
	}
	if managed && p.managed.includeUsage {
		template, _ = sjson.SetRawBytes(template, "usage", []byte("null"))
	}

	if managed && (dataType == "response.output_text.delta" || dataType == "response.output_text.done" ||
		dataType == "response.refusal.delta" || dataType == "response.refusal.done") {
		key := managedChatPartKey(rootResult.Get("item_id").String(), rootResult.Get("output_index").Int(), rootResult.Get("content_index").Int())
		field, value := "content", rootResult.Get("text").String()
		if strings.HasPrefix(dataType, "response.refusal.") {
			field, value = "refusal", rootResult.Get("refusal").String()
		}
		incremental := strings.HasSuffix(dataType, ".delta")
		if incremental {
			value = rootResult.Get("delta").String()
		}
		return appendManagedChatPart(nil, template, p.managed, key, field, value, rootResult.Get("logprobs").Array(), incremental)
	} else if dataType == "response.reasoning_summary_text.delta" || dataType == "response.reasoning_text.delta" {
		if deltaResult := rootResult.Get("delta"); deltaResult.Exists() {
			template, _ = sjson.SetBytes(template, "choices.0.delta.role", "assistant")
			template, _ = sjson.SetBytes(template, "choices.0.delta.reasoning_content", deltaResult.String())
		}
	} else if dataType == "response.reasoning_summary_text.done" || dataType == "response.reasoning_text.done" {
		template, _ = sjson.SetBytes(template, "choices.0.delta.role", "assistant")
		template, _ = sjson.SetBytes(template, "choices.0.delta.reasoning_content", "\n\n")
	} else if dataType == "response.output_text.delta" {
		if deltaResult := rootResult.Get("delta"); deltaResult.Exists() {
			template, _ = sjson.SetBytes(template, "choices.0.delta.role", "assistant")
			template, _ = sjson.SetBytes(template, "choices.0.delta.content", deltaResult.String())
		}
	} else if dataType == "response.image_generation_call.partial_image" {
		itemID := rootResult.Get("item_id").String()
		b64 := rootResult.Get("partial_image_b64").String()
		if b64 == "" {
			return [][]byte{}
		}
		if itemID != "" {
			p := (*param).(*ConvertCliToOpenAIParams)
			if p.LastImageHashByItemID == nil {
				p.LastImageHashByItemID = make(map[string][32]byte)
			}
			hash := sha256.Sum256([]byte(b64))
			if last, ok := p.LastImageHashByItemID[itemID]; ok && last == hash {
				return [][]byte{}
			}
			p.LastImageHashByItemID[itemID] = hash
		}

		outputFormat := rootResult.Get("output_format").String()
		mimeType := mimeTypeFromCodexOutputFormat(outputFormat)
		imageURL := "data:" + mimeType + ";base64," + b64

		imagesResult := gjson.GetBytes(template, "choices.0.delta.images")
		if !imagesResult.Exists() || !imagesResult.IsArray() {
			template, _ = sjson.SetRawBytes(template, "choices.0.delta.images", []byte(`[]`))
		}
		imageIndex := len(gjson.GetBytes(template, "choices.0.delta.images").Array())
		imagePayload := []byte(`{"type":"image_url","image_url":{"url":""}}`)
		imagePayload, _ = sjson.SetBytes(imagePayload, "index", imageIndex)
		imagePayload, _ = sjson.SetBytes(imagePayload, "image_url.url", imageURL)

		template, _ = sjson.SetBytes(template, "choices.0.delta.role", "assistant")
		template, _ = sjson.SetRawBytes(template, "choices.0.delta.images.-1", imagePayload)
	} else if dataType == "response.completed" || dataType == "response.incomplete" {
		var chunks [][]byte
		if managed {
			for index, item := range rootResult.Get("response.output").Array() {
				switch item.Get("type").String() {
				case "message":
					chunks = appendManagedChatMessage(chunks, template, p.managed, int64(index), item)
				case "function_call", "custom_tool_call":
					event, _ := sjson.SetBytes([]byte(`{"type":"response.output_item.done"}`), "output_index", index)
					event, _ = sjson.SetRawBytes(event, "item", []byte(item.Raw))
					chunks = append(chunks, convertCodexChatStream(modelName, originalRequestRawJSON, append([]byte("data: "), event...), param, true)...)
				}
			}
		}
		finishReason := "stop"
		nativeFinishReason := finishReason
		if dataType == "response.incomplete" {
			nativeFinishReason = rootResult.Get("response.incomplete_details.reason").String()
			switch nativeFinishReason {
			case "max_tokens", "max_output_tokens":
				finishReason = "length"
			case "content_filter":
				finishReason = "content_filter"
			}
		} else if (*param).(*ConvertCliToOpenAIParams).FunctionCallIndex != -1 {
			finishReason = "tool_calls"
			nativeFinishReason = finishReason
		}
		template, _ = sjson.SetBytes(template, "choices.0.finish_reason", finishReason)
		if !managed {
			template, _ = sjson.SetBytes(template, "choices.0.native_finish_reason", nativeFinishReason)
		}
		chunks = append(chunks, template)
		if usage := rootResult.Get("response.usage"); managed && p.managed.includeUsage && usage.IsObject() {
			usageChunk, _ := sjson.SetRawBytes(template, "choices", []byte("[]"))
			chunks = append(chunks, mapCodexChatUsage(usageChunk, usage))
		}
		return chunks
	} else if dataType == "response.output_item.added" {
		itemResult := rootResult.Get("item")
		if !itemResult.Exists() || !isCodexToolCallType(itemResult.Get("type").String()) {
			return [][]byte{}
		}

		// Increment index for this new tool call item.
		p := (*param).(*ConvertCliToOpenAIParams)
		p.FunctionCallIndex++
		state := &toolCallStreamState{Index: p.FunctionCallIndex}
		registerToolCallState(p, rootResult, itemResult, state)

		functionCallItemTemplate := []byte(`{"index":0,"id":"","type":"function","function":{"name":"","arguments":""}}`)
		functionCallItemTemplate, _ = sjson.SetBytes(functionCallItemTemplate, "index", state.Index)
		functionCallItemTemplate, _ = sjson.SetBytes(functionCallItemTemplate, "id", itemResult.Get("call_id").String())

		// Restore original tool name if it was shortened.
		name := itemResult.Get("name").String()
		rev := buildReverseMapFromOriginalOpenAI(originalRequestRawJSON)
		if orig, ok := rev[name]; ok {
			name = orig
		}
		functionCallItemTemplate, _ = sjson.SetBytes(functionCallItemTemplate, "function.name", name)
		functionCallItemTemplate, _ = sjson.SetBytes(functionCallItemTemplate, "function.arguments", "")

		template, _ = sjson.SetBytes(template, "choices.0.delta.role", "assistant")
		template, _ = sjson.SetRawBytes(template, "choices.0.delta.tool_calls", []byte(`[]`))
		template, _ = sjson.SetRawBytes(template, "choices.0.delta.tool_calls.-1", functionCallItemTemplate)

	} else if dataType == "response.function_call_arguments.delta" || dataType == "response.custom_tool_call_input.delta" {
		p := (*param).(*ConvertCliToOpenAIParams)
		state := findToolCallState(p, rootResult, gjson.Result{})
		deltaValue := rootResult.Get("delta").String()
		if state == nil || state.Done || deltaValue == "" {
			return [][]byte{}
		}
		state.ArgumentsEmitted = true
		if managed {
			state.ArgumentBytes += len(deltaValue)
		}

		functionCallItemTemplate := []byte(`{"index":0,"function":{"arguments":""}}`)
		functionCallItemTemplate, _ = sjson.SetBytes(functionCallItemTemplate, "index", state.Index)
		functionCallItemTemplate, _ = sjson.SetBytes(functionCallItemTemplate, "function.arguments", deltaValue)

		template, _ = sjson.SetRawBytes(template, "choices.0.delta.tool_calls", []byte(`[]`))
		template, _ = sjson.SetRawBytes(template, "choices.0.delta.tool_calls.-1", functionCallItemTemplate)

	} else if dataType == "response.function_call_arguments.done" || dataType == "response.custom_tool_call_input.done" {
		p := (*param).(*ConvertCliToOpenAIParams)
		state := findToolCallState(p, rootResult, gjson.Result{})
		if state == nil || state.Done || (!managed && state.ArgumentsEmitted) {
			// Arguments were already streamed via delta events; nothing to emit.
			return [][]byte{}
		}

		// Fallback: no delta events were received, emit the full arguments as a single chunk.
		fullArgsField := "arguments"
		if dataType == "response.custom_tool_call_input.done" {
			fullArgsField = "input"
		}
		state.ArgumentsEmitted = true
		fullArgs := rootResult.Get(fullArgsField).String()
		if managed {
			fullArgs = unseenManagedChatText(fullArgs, state.ArgumentBytes)
			state.ArgumentBytes += len(fullArgs)
		}
		if fullArgs == "" {
			return [][]byte{}
		}
		functionCallItemTemplate := []byte(`{"index":0,"function":{"arguments":""}}`)
		functionCallItemTemplate, _ = sjson.SetBytes(functionCallItemTemplate, "index", state.Index)
		functionCallItemTemplate, _ = sjson.SetBytes(functionCallItemTemplate, "function.arguments", fullArgs)

		template, _ = sjson.SetRawBytes(template, "choices.0.delta.tool_calls", []byte(`[]`))
		template, _ = sjson.SetRawBytes(template, "choices.0.delta.tool_calls.-1", functionCallItemTemplate)

	} else if dataType == "response.output_item.done" {
		itemResult := rootResult.Get("item")
		if !itemResult.Exists() {
			return [][]byte{}
		}
		itemType := itemResult.Get("type").String()
		if managed && itemType == "message" {
			return appendManagedChatMessage(nil, template, p.managed, rootResult.Get("output_index").Int(), itemResult)
		}
		if itemType == "image_generation_call" {
			itemID := itemResult.Get("id").String()
			b64 := itemResult.Get("result").String()
			if b64 == "" {
				return [][]byte{}
			}
			if itemID != "" {
				p := (*param).(*ConvertCliToOpenAIParams)
				if p.LastImageHashByItemID == nil {
					p.LastImageHashByItemID = make(map[string][32]byte)
				}
				hash := sha256.Sum256([]byte(b64))
				if last, ok := p.LastImageHashByItemID[itemID]; ok && last == hash {
					return [][]byte{}
				}
				p.LastImageHashByItemID[itemID] = hash
			}

			outputFormat := itemResult.Get("output_format").String()
			mimeType := mimeTypeFromCodexOutputFormat(outputFormat)
			imageURL := "data:" + mimeType + ";base64," + b64

			imagesResult := gjson.GetBytes(template, "choices.0.delta.images")
			if !imagesResult.Exists() || !imagesResult.IsArray() {
				template, _ = sjson.SetRawBytes(template, "choices.0.delta.images", []byte(`[]`))
			}
			imageIndex := len(gjson.GetBytes(template, "choices.0.delta.images").Array())
			imagePayload := []byte(`{"type":"image_url","image_url":{"url":""}}`)
			imagePayload, _ = sjson.SetBytes(imagePayload, "index", imageIndex)
			imagePayload, _ = sjson.SetBytes(imagePayload, "image_url.url", imageURL)

			template, _ = sjson.SetBytes(template, "choices.0.delta.role", "assistant")
			template, _ = sjson.SetRawBytes(template, "choices.0.delta.images.-1", imagePayload)
			return [][]byte{template}
		}
		if !isCodexToolCallType(itemType) {
			return [][]byte{}
		}

		p := (*param).(*ConvertCliToOpenAIParams)
		state := findToolCallState(p, rootResult, itemResult)
		if state != nil {
			if state.Done {
				return [][]byte{}
			}
			state.Done = true
			if !managed && state.ArgumentsEmitted {
				return [][]byte{}
			}

			// The tool was announced, but no argument event arrived. Emit only the
			// completed arguments so the id and name are not duplicated.
			state.ArgumentsEmitted = true
			fullArgs := codexToolCallArguments(itemResult)
			if managed {
				fullArgs = unseenManagedChatText(fullArgs, state.ArgumentBytes)
			}
			if fullArgs == "" {
				return [][]byte{}
			}
			functionCallItemTemplate := []byte(`{"index":0,"function":{"arguments":""}}`)
			functionCallItemTemplate, _ = sjson.SetBytes(functionCallItemTemplate, "index", state.Index)
			functionCallItemTemplate, _ = sjson.SetBytes(functionCallItemTemplate, "function.arguments", fullArgs)
			template, _ = sjson.SetRawBytes(template, "choices.0.delta.tool_calls", []byte(`[]`))
			template, _ = sjson.SetRawBytes(template, "choices.0.delta.tool_calls.-1", functionCallItemTemplate)
			return [][]byte{template}
		}

		// Fallback path: model skipped output_item.added, so emit the complete tool call now.
		p.FunctionCallIndex++
		state = &toolCallStreamState{Index: p.FunctionCallIndex, ArgumentsEmitted: true, Done: true}
		registerToolCallState(p, rootResult, itemResult, state)

		functionCallItemTemplate := []byte(`{"index":0,"id":"","type":"function","function":{"name":"","arguments":""}}`)
		functionCallItemTemplate, _ = sjson.SetBytes(functionCallItemTemplate, "index", state.Index)

		template, _ = sjson.SetRawBytes(template, "choices.0.delta.tool_calls", []byte(`[]`))
		functionCallItemTemplate, _ = sjson.SetBytes(functionCallItemTemplate, "id", itemResult.Get("call_id").String())

		// Restore original tool name if it was shortened.
		name := itemResult.Get("name").String()
		rev := buildReverseMapFromOriginalOpenAI(originalRequestRawJSON)
		if orig, ok := rev[name]; ok {
			name = orig
		}
		functionCallItemTemplate, _ = sjson.SetBytes(functionCallItemTemplate, "function.name", name)

		functionCallItemTemplate, _ = sjson.SetBytes(functionCallItemTemplate, "function.arguments", codexToolCallArguments(itemResult))
		template, _ = sjson.SetBytes(template, "choices.0.delta.role", "assistant")
		template, _ = sjson.SetRawBytes(template, "choices.0.delta.tool_calls.-1", functionCallItemTemplate)

	} else {
		return [][]byte{}
	}

	return [][]byte{template}
}

func obfuscateManagedChatChunk(chunk []byte) []byte {
	const bucketSize = 256
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	sizeWithField := len(chunk) + len(`,"obfuscation":""`)
	padding := make([]byte, bucketSize-sizeWithField%bucketSize)
	_, _ = rand.Read(padding)
	for i := range padding {
		padding[i] = alphabet[padding[i]&63]
	}
	chunk, _ = sjson.SetBytes(chunk, "obfuscation", string(padding))
	return chunk
}

func appendManagedChatMessage(chunks [][]byte, template []byte, stream *managedChatStream, outputIndex int64, item gjson.Result) [][]byte {
	for contentIndex, part := range item.Get("content").Array() {
		key := managedChatPartKey(item.Get("id").String(), outputIndex, int64(contentIndex))
		switch part.Get("type").String() {
		case "output_text":
			chunks = appendManagedChatPart(chunks, template, stream, key, "content", part.Get("text").String(), part.Get("logprobs").Array(), false)
		case "refusal":
			chunks = appendManagedChatPart(chunks, template, stream, key, "refusal", part.Get("refusal").String(), nil, false)
		}
	}
	return chunks
}

// Finalized Responses parts contain full text and logprobs, including any deltas already sent.
func appendManagedChatPart(chunks [][]byte, template []byte, stream *managedChatStream, key managedChatMessagePart, field, text string, logprobs []gjson.Result, incremental bool) [][]byte {
	progress := stream.parts[key]
	if !incremental {
		text = unseenManagedChatText(text, progress.bytes)
		logprobs = logprobs[min(progress.logprobs, len(logprobs)):]
	}
	if text == "" && len(logprobs) == 0 {
		return chunks
	}
	progress.bytes += len(text)
	progress.logprobs += len(logprobs)
	stream.parts[key] = progress

	if text != "" {
		template, _ = sjson.SetBytes(template, "choices.0.delta.role", "assistant")
		template, _ = sjson.SetBytes(template, "choices.0.delta."+field, text)
	}
	return append(chunks, setManagedChatLogprobs(template, field, logprobs))
}

func unseenManagedChatText(text string, sentBytes int) string {
	if len(text) <= sentBytes || !utf8.RuneStart(text[sentBytes]) {
		return ""
	}
	return text[sentBytes:]
}

func setManagedChatLogprobs(template []byte, field string, logprobs []gjson.Result) []byte {
	if len(logprobs) == 0 {
		return template
	}
	converted := make([][]byte, 0, len(logprobs))
	for _, sample := range logprobs {
		alternatives := sample.Get("top_logprobs").Array()
		top := make([][]byte, 0, len(alternatives))
		for _, alternative := range alternatives {
			top = append(top, managedChatLogprobToken(alternative))
		}
		token, _ := sjson.SetRawBytes(managedChatLogprobToken(sample), "top_logprobs", translatorcommon.JoinRawArray(top))
		converted = append(converted, token)
	}
	template, _ = sjson.SetRawBytes(template, "choices.0.logprobs", []byte(`{"content":null,"refusal":null}`))
	template, _ = sjson.SetRawBytes(template, "choices.0.logprobs."+field, translatorcommon.JoinRawArray(converted))
	return template
}

func managedChatLogprobToken(value gjson.Result) []byte {
	token := []byte(value.Raw)
	if !value.Get("bytes").Exists() {
		token, _ = sjson.SetRawBytes(token, "bytes", []byte("null"))
	}
	return token
}

// ConvertCodexResponseToOpenAINonStream converts a non-streaming Codex response to a non-streaming OpenAI response.
// This function processes the complete Codex response and transforms it into a single OpenAI-compatible
// JSON response. It handles message content, tool calls, reasoning content, and usage metadata, combining all
// the information into a single response that matches the OpenAI API format.
//
// Parameters:
//   - ctx: The context for the request, used for cancellation and timeout handling
//   - modelName: The name of the model being used for the response (unused in current implementation)
//   - rawJSON: The raw JSON response from the Codex API
//   - param: A pointer to a parameter object for the conversion (unused in current implementation)
//
// Returns:
//   - []byte: An OpenAI-compatible JSON response containing all message content and metadata
func ConvertCodexResponseToOpenAINonStream(_ context.Context, _ string, originalRequestRawJSON, _, rawJSON []byte, _ *any) []byte {
	return convertCodexChatCompletion(originalRequestRawJSON, rawJSON, false)
}

// ConvertManagedCodexResponseToOpenAINonStream translates the completed response for the managed Chat Completions endpoint.
func ConvertManagedCodexResponseToOpenAINonStream(_ context.Context, _ string, originalRequestRawJSON, _, rawJSON []byte, _ *any) []byte {
	return convertCodexChatCompletion(originalRequestRawJSON, rawJSON, true)
}

func convertCodexChatCompletion(originalRequestRawJSON, rawJSON []byte, managed bool) []byte {
	rootResult := gjson.ParseBytes(rawJSON)
	// Verify this is a terminal response event.
	responseType := rootResult.Get("type").String()
	if responseType != "response.completed" && responseType != "response.incomplete" {
		return []byte{}
	}

	unixTimestamp := time.Now().Unix()

	responseResult := rootResult.Get("response")

	template := []byte(`{"id":"","object":"chat.completion","created":123456,"model":"model","choices":[{"index":0,"message":{"role":"assistant","content":null,"reasoning_content":null,"tool_calls":null},"finish_reason":null,"native_finish_reason":null}]}`)
	if managed {
		template = []byte(`{"id":"","object":"chat.completion","created":0,"model":"","choices":[{"index":0,"message":{"role":"assistant","content":null,"refusal":null},"finish_reason":null,"logprobs":null}]}`)
	}

	if tier := codexResponseServiceTier(responseResult); tier != "" {
		template, _ = sjson.SetBytes(template, "service_tier", tier)
	} else if tier := codexResponseServiceTier(rootResult); tier != "" {
		template, _ = sjson.SetBytes(template, "service_tier", tier)
	}

	// Extract and set the model version.
	if modelResult := responseResult.Get("model"); modelResult.Exists() {
		template, _ = sjson.SetBytes(template, "model", modelResult.String())
	}

	// Extract and set the creation timestamp.
	if createdAtResult := responseResult.Get("created_at"); createdAtResult.Exists() {
		template, _ = sjson.SetBytes(template, "created", createdAtResult.Int())
	} else {
		template, _ = sjson.SetBytes(template, "created", unixTimestamp)
	}

	// Extract and set the response ID.
	if idResult := responseResult.Get("id"); idResult.Exists() {
		template, _ = sjson.SetBytes(template, "id", idResult.String())
	}

	// Extract and set usage metadata (token counts).
	if usageResult := responseResult.Get("usage"); usageResult.Exists() {
		template = mapCodexChatUsage(template, usageResult)
	}

	// Process the output array for content and function calls
	var toolCalls [][]byte
	var images [][]byte
	outputResult := responseResult.Get("output")
	if outputResult.IsArray() {
		outputArray := outputResult.Array()
		var contentText, refusalText strings.Builder
		var logprobs []gjson.Result
		var annotations [][]byte
		var textCharacters int
		var reasoningText string

		for _, outputItem := range outputArray {
			outputType := outputItem.Get("type").String()

			switch outputType {
			case "reasoning":
				// Extract reasoning content from summary
				if summaryResult := outputItem.Get("summary"); summaryResult.IsArray() {
					summaryArray := summaryResult.Array()
					for _, summaryItem := range summaryArray {
						if summaryItem.Get("type").String() == "summary_text" {
							if text := summaryItem.Get("text").String(); text != "" {
								reasoningText += text
							}
							break
						}
					}
				}
				// Extract reasoning content from content
				if contentResult := outputItem.Get("content"); contentResult.IsArray() {
					contentArray := contentResult.Array()
					for _, contentItem := range contentArray {
						if contentItem.Get("type").String() == "reasoning_text" {
							if text := contentItem.Get("text").String(); text != "" {
								reasoningText += text
							}
						}
					}
				}
			case "message":
				for _, part := range outputItem.Get("content").Array() {
					if managed && part.Get("type").String() == "refusal" {
						refusalText.WriteString(part.Get("refusal").String())
					}
					if part.Get("type").String() != "output_text" {
						continue
					}
					text := part.Get("text").String()
					contentText.WriteString(text)
					if !managed {
						break
					}
					logprobs = append(logprobs, part.Get("logprobs").Array()...)
					for _, source := range part.Get("annotations").Array() {
						if source.Get("type").String() == "url_citation" {
							annotations = append(annotations, managedChatURLCitation(source, textCharacters))
						}
					}
					textCharacters += utf8.RuneCountInString(text)
				}
			case "function_call", "custom_tool_call":
				// Handle function and custom tool call content.
				functionCallTemplate := []byte(`{"id":"","type":"function","function":{"name":"","arguments":""}}`)
				namePath, inputPath := "function.name", "function.arguments"
				if managed && outputType == "custom_tool_call" {
					functionCallTemplate = []byte(`{"id":"","type":"custom","custom":{"name":"","input":""}}`)
					namePath, inputPath = "custom.name", "custom.input"
				}

				if callIdResult := outputItem.Get("call_id"); callIdResult.Exists() {
					functionCallTemplate, _ = sjson.SetBytes(functionCallTemplate, "id", callIdResult.String())
				}

				if nameResult := outputItem.Get("name"); nameResult.Exists() {
					n := nameResult.String()
					rev := buildReverseMapFromOriginalOpenAI(originalRequestRawJSON)
					if orig, ok := rev[n]; ok {
						n = orig
					}
					functionCallTemplate, _ = sjson.SetBytes(functionCallTemplate, namePath, n)
				}

				functionCallTemplate, _ = sjson.SetBytes(functionCallTemplate, inputPath, codexToolCallArguments(outputItem))

				toolCalls = append(toolCalls, functionCallTemplate)
			case "image_generation_call":
				b64 := outputItem.Get("result").String()
				if b64 == "" {
					break
				}
				outputFormat := outputItem.Get("output_format").String()
				mimeType := mimeTypeFromCodexOutputFormat(outputFormat)
				imageURL := "data:" + mimeType + ";base64," + b64

				imagePayload := []byte(`{"type":"image_url","image_url":{"url":""}}`)
				imagePayload, _ = sjson.SetBytes(imagePayload, "index", len(images))
				imagePayload, _ = sjson.SetBytes(imagePayload, "image_url.url", imageURL)
				images = append(images, imagePayload)
			}
		}

		// Set content and reasoning content if found
		if contentText.Len() > 0 {
			template, _ = sjson.SetBytes(template, "choices.0.message.content", contentText.String())
		}
		if refusalText.Len() > 0 {
			template, _ = sjson.SetBytes(template, "choices.0.message.refusal", refusalText.String())
		}
		if len(annotations) > 0 {
			template, _ = sjson.SetRawBytes(template, "choices.0.message.annotations", translatorcommon.JoinRawArray(annotations))
		}
		template = setManagedChatLogprobs(template, "content", logprobs)

		if reasoningText != "" {
			template, _ = sjson.SetBytes(template, "choices.0.message.reasoning_content", reasoningText)
		}

		// Add tool calls if any
		if len(toolCalls) > 0 {
			template, _ = sjson.SetRawBytes(template, "choices.0.message.tool_calls", translatorcommon.JoinRawArray(toolCalls))
		}

		// Add images if any
		if len(images) > 0 {
			template, _ = sjson.SetRawBytes(template, "choices.0.message.images", translatorcommon.JoinRawArray(images))
		}
	}

	// Extract and set the finish reason based on status.
	if statusResult := responseResult.Get("status"); statusResult.Exists() {
		status := statusResult.String()
		finishReason := ""
		nativeFinishReason := ""
		switch status {
		case "completed":
			finishReason = "stop"
			nativeFinishReason = finishReason
			if len(toolCalls) > 0 {
				finishReason = "tool_calls"
				nativeFinishReason = finishReason
			}
		case "incomplete":
			nativeFinishReason = responseResult.Get("incomplete_details.reason").String()
			switch nativeFinishReason {
			case "max_tokens", "max_output_tokens":
				finishReason = "length"
			case "content_filter":
				finishReason = "content_filter"
			default:
				finishReason = "stop"
			}
		}
		if finishReason != "" {
			template, _ = sjson.SetBytes(template, "choices.0.finish_reason", finishReason)
			if !managed {
				template, _ = sjson.SetBytes(template, "choices.0.native_finish_reason", nativeFinishReason)
			}
		}
	}

	return template
}

func managedChatURLCitation(source gjson.Result, textOffset int) []byte {
	citation := []byte(`{"type":"url_citation","url_citation":{}}`)
	citation, _ = sjson.SetBytes(citation, "url_citation.start_index", source.Get("start_index").Int()+int64(textOffset))
	citation, _ = sjson.SetBytes(citation, "url_citation.end_index", source.Get("end_index").Int()+int64(textOffset))
	citation, _ = sjson.SetBytes(citation, "url_citation.title", source.Get("title").String())
	citation, _ = sjson.SetBytes(citation, "url_citation.url", source.Get("url").String())
	return citation
}

func registerToolCallState(p *ConvertCliToOpenAIParams, eventResult, itemResult gjson.Result, state *toolCallStreamState) {
	if p.toolCallStates == nil {
		p.toolCallStates = make(map[string]*toolCallStreamState)
	}
	if itemID := eventResult.Get("item_id").String(); itemID != "" {
		p.toolCallStates["item:"+itemID] = state
	}
	if itemID := itemResult.Get("id").String(); itemID != "" {
		p.toolCallStates["item:"+itemID] = state
	}
	if outputIndex := eventResult.Get("output_index"); outputIndex.Exists() {
		p.toolCallStates["output:"+outputIndex.Raw] = state
	}
	if p.managed != nil {
		if callID := itemResult.Get("call_id").String(); callID != "" {
			p.toolCallStates["call:"+callID] = state
		}
	}
	p.currentToolCall = state
}

func findToolCallState(p *ConvertCliToOpenAIParams, eventResult, itemResult gjson.Result) *toolCallStreamState {
	if itemID := eventResult.Get("item_id").String(); itemID != "" {
		if state := p.toolCallStates["item:"+itemID]; state != nil {
			return state
		}
	}
	if itemID := itemResult.Get("id").String(); itemID != "" {
		if state := p.toolCallStates["item:"+itemID]; state != nil {
			return state
		}
	}
	if p.managed != nil {
		if callID := itemResult.Get("call_id").String(); callID != "" {
			return p.toolCallStates["call:"+callID]
		}
	}
	if outputIndex := eventResult.Get("output_index"); outputIndex.Exists() {
		if state := p.toolCallStates["output:"+outputIndex.Raw]; state != nil {
			return state
		}
	}
	if p.managed != nil && (eventResult.Get("output_index").Exists() || eventResult.Get("item_id").String() != "") {
		return nil
	}
	return p.currentToolCall
}

func isCodexToolCallType(itemType string) bool {
	return itemType == "function_call" || itemType == "custom_tool_call"
}

func codexToolCallArguments(itemResult gjson.Result) string {
	if itemResult.Get("type").String() == "custom_tool_call" {
		return itemResult.Get("input").String()
	}
	return itemResult.Get("arguments").String()
}

// buildReverseMapFromOriginalOpenAI builds a map of shortened tool name -> original tool name
// from the original OpenAI-style request JSON using the same shortening logic.
func buildReverseMapFromOriginalOpenAI(original []byte) map[string]string {
	rev := map[string]string{}
	names := collectRequestToolNames(original)
	if len(names) > 0 {
		m := buildShortNameMap(names)
		for orig, short := range m {
			rev[short] = orig
		}
	}
	return rev
}

func mimeTypeFromCodexOutputFormat(outputFormat string) string {
	if outputFormat == "" {
		return "image/png"
	}
	if strings.Contains(outputFormat, "/") {
		return outputFormat
	}
	switch strings.ToLower(outputFormat) {
	case "png":
		return "image/png"
	case "jpg", "jpeg":
		return "image/jpeg"
	case "webp":
		return "image/webp"
	case "gif":
		return "image/gif"
	default:
		return "image/png"
	}
}

// codexResponseServiceTier returns only an actual nonempty upstream tier.
func codexResponseServiceTier(response gjson.Result) string {
	tier := response.Get("service_tier")
	if tier.Type != gjson.String || strings.TrimSpace(tier.Str) == "" {
		return ""
	}
	return strings.TrimSpace(tier.Str)
}

// setCodexCacheWriteTokens preserves the upstream integer without float conversion.
func mapCodexChatUsage(template []byte, usage gjson.Result) []byte {
	input, output, total := usage.Get("input_tokens"), usage.Get("output_tokens"), usage.Get("total_tokens")
	if input.Exists() {
		template, _ = sjson.SetBytes(template, "usage.prompt_tokens", input.Int())
	}
	if output.Exists() {
		template, _ = sjson.SetBytes(template, "usage.completion_tokens", output.Int())
	}
	if total.Exists() {
		template, _ = sjson.SetBytes(template, "usage.total_tokens", total.Int())
	} else if input.Type == gjson.Number && output.Type == gjson.Number {
		in, out := input.Int(), output.Int()
		if in >= 0 && out >= 0 && in <= math.MaxInt64-out {
			template, _ = sjson.SetBytes(template, "usage.total_tokens", in+out)
		}
	}
	if cached := usage.Get("input_tokens_details.cached_tokens"); cached.Exists() {
		template, _ = sjson.SetBytes(template, "usage.prompt_tokens_details.cached_tokens", cached.Int())
	}
	if reasoning := usage.Get("output_tokens_details.reasoning_tokens"); reasoning.Exists() {
		template, _ = sjson.SetBytes(template, "usage.completion_tokens_details.reasoning_tokens", reasoning.Int())
	}
	return setCodexCacheWriteTokens(template, usage)
}

func setCodexCacheWriteTokens(template []byte, usage gjson.Result) []byte {
	value := usage.Get("input_tokens_details.cache_write_tokens")
	if !value.Exists() || value.Type == gjson.Null {
		return template
	}
	valid := value.Type == gjson.Number && value.Raw != ""
	for _, digit := range value.Raw {
		if digit < '0' || digit > '9' {
			valid = false
			break
		}
	}
	if !valid {
		log.WithField("field", "usage.input_tokens_details.cache_write_tokens").Warn("Ignoring invalid Codex cache write token count")
		return template
	}
	template, _ = sjson.SetRawBytes(template, "usage.prompt_tokens_details.cache_write_tokens", []byte(value.Raw))
	template, _ = sjson.SetRawBytes(template, "usage.prompt_tokens_details.cached_creation_tokens", []byte(value.Raw))
	return template
}
