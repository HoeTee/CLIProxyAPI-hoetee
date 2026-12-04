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
type ArkPAYGSettings = arkplan.EmbeddingPAYGSettings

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

func (o ModelOperation) IsArkAudio() bool {
	return o == OperationSpeech || o == OperationTranscription || o == OperationRealtimeAudio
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

func (m OpenAICompatibilityModel) AllowsOperation(operation ModelOperation) bool {
	return !m.Disabled && m.SupportsOperation(operation)
}

func (m OpenAICompatibilityModel) SupportsImages() bool {
	return m.SupportsOperation(OperationImageGeneration) || m.SupportsOperation(OperationImageEdit)
}

func (cfg *Config) ValidateCompatibilityOperations() error {
	accounts := map[string]bool{}
	keyProtocol := map[string]string{}
	paygKeyAccount := map[string]string{}
	for _, entry := range cfg.OpenAICompatibility {
		if err := entry.validateOperations(); err != nil {
			return fmt.Errorf("provider %q: %w", entry.Name, err)
		}
		if entry.ArkPAYG != nil && !entry.Disabled {
			id := arkplan.EmbeddingProtocol + ":" + entry.ArkPAYG.AccountID
			if accounts[id] {
				return fmt.Errorf("Ark PAYG account %q has more than one active provider binding", entry.ArkPAYG.AccountID)
			}
			accounts[id] = true
		}
		if entry.ArkPAYG != nil || entry.ArkPlan != nil {
			for _, credential := range entry.APIKeyEntries {
				key := strings.TrimSpace(credential.APIKey)
				if previous := keyProtocol[key]; key != "" && previous != "" && previous != entry.Protocol {
					return fmt.Errorf("provider %q shares a credential across Ark billing modes", entry.Name)
				}
				if key != "" {
					keyProtocol[key] = entry.Protocol
					if entry.ArkPAYG != nil {
						account := entry.ArkPAYG.AccountID
						if other := paygKeyAccount[key]; other != "" && other != account {
							return fmt.Errorf("provider %q shares an Ark PAYG credential across account bindings", entry.Name)
						}
						paygKeyAccount[key] = account
					}
				}
			}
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
	if p.Protocol == arkplan.EmbeddingProtocol {
		if p.ArkPAYG == nil || p.ArkPlan != nil || !arkplan.ValidEmbeddingBaseURL(p.BaseURL) {
			return fmt.Errorf("Ark PAYG requires an ark-payg binding and its dedicated /api/v3 base URL")
		}
		if err := p.ArkPAYG.Validate(); err != nil {
			return err
		}
		for _, model := range p.Models {
			if model.Name != arkplan.EmbeddingModel || model.Image || len(model.Operations) != 1 ||
				!arkplan.IsEmbeddingOperation(string(model.Operations[0])) {
				return fmt.Errorf("Ark PAYG requires %s with one embedding operation per row", arkplan.EmbeddingModel)
			}
		}
		return nil
	}
	if p.ArkPAYG != nil {
		return fmt.Errorf("ark-payg settings require the ark-payg protocol")
	}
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
		if p.Protocol == arkplan.Protocol && len(model.Operations) == 1 &&
			arkplan.SupportsAudioModel(model.Name, string(model.Operations[0])) {
			continue
		}
		for _, op := range model.Operations {
			switch op {
			case OperationChat, OperationImageGeneration, OperationImageEdit:
			case OperationVideoGeneration:
				if p.Protocol != arkplan.Protocol {
					return fmt.Errorf("video-generation requires the Ark protocol")
				}
			default:
				return fmt.Errorf("model %q has unsupported operation %q", model.Name, op)
			}
		}
		if p.Protocol == arkplan.Protocol {
			if len(model.Operations) == 1 && model.Operations[0] == OperationVideoGeneration && arkplan.SupportsVideoModel(model.Name) {
				continue
			}
			if model.Name != arkplan.Model || !model.SupportsOperation(OperationImageGeneration) ||
				model.SupportsOperation(OperationImageEdit) || model.SupportsOperation(OperationChat) ||
				model.SupportsOperation(OperationVideoGeneration) {
				return fmt.Errorf("Ark model %q requires a supported upstream model and operation", model.Name)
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
