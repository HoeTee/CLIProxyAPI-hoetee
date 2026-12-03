package config

import (
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
)

type ModelOperation string
type ArkPlanSettings = arkplan.Settings

const (
	OperationChat                 ModelOperation = "chat"
	OperationImageGeneration      ModelOperation = "image-generation"
	OperationImageEdit            ModelOperation = "image-edit"
	OperationEmbeddings           ModelOperation = "embeddings"
	OperationMultimodalEmbeddings ModelOperation = "multimodal-embeddings"
	OperationVideoGeneration      ModelOperation = "video-generation"
	OperationSpeech               ModelOperation = "speech"
	OperationTranscription        ModelOperation = "transcription"
	OperationRealtimeAudio        ModelOperation = "realtime-audio"
)

// CompatibilityRequestOperation maps gateway-owned source formats to model operations.
func CompatibilityRequestOperation(source, path string) ModelOperation {
	switch source {
	case "openai-image":
		if strings.HasSuffix(path, "/edits") {
			return OperationImageEdit
		}
		return OperationImageGeneration
	case string(OperationEmbeddings), string(OperationMultimodalEmbeddings), string(OperationVideoGeneration),
		string(OperationSpeech), string(OperationTranscription), string(OperationRealtimeAudio):
		return ModelOperation(source)
	default:
		return OperationChat
	}
}

func (m OpenAICompatibilityModel) SupportsOperation(operation ModelOperation) bool {
	if len(m.Operations) > 0 {
		return slices.Contains(m.Operations, operation)
	}
	if m.Image {
		return operation == OperationImageGeneration || operation == OperationImageEdit
	}
	return operation == OperationChat
}

func (m OpenAICompatibilityModel) SupportsImages() bool {
	return m.SupportsOperation(OperationImageGeneration) || m.SupportsOperation(OperationImageEdit)
}

func (cfg *Config) ValidateCompatibilityOperations() error {
	accounts := map[string]bool{}
	for _, entry := range cfg.OpenAICompatibility {
		if err := entry.validateOperations(); err != nil {
			return fmt.Errorf("provider %q: %w", entry.Name, err)
		}
		if entry.ArkPlan != nil && !entry.Disabled {
			if accounts[entry.ArkPlan.AccountID] {
				return fmt.Errorf("Ark account %q has more than one active provider binding", entry.ArkPlan.AccountID)
			}
			accounts[entry.ArkPlan.AccountID] = true
		}
	}
	return nil
}

func (p OpenAICompatibility) validateOperations() error {
	if p.Protocol != "" && p.Protocol != "openai-compatibility" && p.Protocol != arkplan.Protocol {
		return fmt.Errorf("unknown protocol %q", p.Protocol)
	}
	if p.Protocol == arkplan.Protocol {
		if p.ArkPlan == nil || !validArkURL(p.BaseURL) {
			return fmt.Errorf("Ark requires an ark-plan binding and its dedicated /api/plan/v3 base URL")
		}
		if err := p.ArkPlan.Validate(); err != nil {
			return err
		}
	} else if p.ArkPlan != nil {
		return fmt.Errorf("ark-plan requires the ark-agent-plan protocol")
	}
	for _, model := range p.Models {
		for _, op := range model.Operations {
			switch op {
			case OperationChat, OperationImageGeneration, OperationImageEdit:
			default:
				return fmt.Errorf("model %q has unsupported operation %q", model.Name, op)
			}
		}
		if p.Protocol == arkplan.Protocol {
			if model.Name != arkplan.Model || !model.SupportsOperation(OperationImageGeneration) ||
				model.SupportsOperation(OperationImageEdit) || model.SupportsOperation(OperationChat) {
				return fmt.Errorf("Ark requires %s with image-generation only", arkplan.Model)
			}
		}
	}
	return nil
}

func validArkURL(base string) bool {
	u, err := url.Parse(base)
	if err != nil || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.TrimRight(u.EscapedPath(), "/") != "/api/plan/v3" {
		return false
	}
	if u.Scheme == "https" && u.Host == "ark.cn-beijing.volces.com" {
		return true
	}
	ip := net.ParseIP(u.Hostname())
	return u.Scheme == "http" && ip != nil && ip.IsLoopback()
}
